package acp

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll            = windows.NewLazySystemDLL("ntdll.dll")
	ntSuspendProcess = ntdll.NewProc("NtSuspendProcess")
	ntResumeProcess  = ntdll.NewProc("NtResumeProcess")
)

type pausedProcess struct {
	pid     uint32
	handle  windows.Handle
	created int64
}

func processChildren() (map[uint32][]uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	children := make(map[uint32][]uint32)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return children, nil
}

func suspendProcess(pid uint32, parent *pausedProcess, dispatchedAt time.Time) (*pausedProcess, error) {
	if pid == windows.GetCurrentProcessId() {
		return nil, errors.New("cannot suspend the current process")
	}
	handle, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		if parent != nil && err == windows.ERROR_INVALID_PARAMETER {
			return nil, nil // Child exited between the snapshot and OpenProcess.
		}
		return nil, err
	}
	defer func() {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
	}()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return nil, err
	}
	if parent == nil {
		// Check the opened handle, not a second PID lookup. Allow a small
		// difference between the system and process creation clocks.
		if !dispatchedAt.IsZero() && created.Nanoseconds() > dispatchedAt.Add(100*time.Millisecond).UnixNano() {
			return nil, errWorkflowTerminalChanged
		}
	} else {
		// Parent IDs in a snapshot can be stale, and the child ID may have
		// been recycled before we opened it. Check the actual handle too.
		var info windows.PROCESS_BASIC_INFORMATION
		if err := windows.NtQueryInformationProcess(handle, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return nil, err
		}
		if created.Nanoseconds() < parent.created || info.InheritedFromUniqueProcessId != uintptr(parent.pid) {
			return nil, nil
		}
	}
	status, _, _ := ntSuspendProcess.Call(uintptr(handle))
	if code := windows.NTStatus(uint32(status)); code != windows.STATUS_SUCCESS {
		if parent != nil && code == windows.STATUS_PROCESS_IS_TERMINATING {
			return nil, nil
		}
		return nil, code
	}
	p := &pausedProcess{pid: pid, handle: handle, created: created.Nanoseconds()}
	handle = 0 // Transfer ownership to the release function.
	return p, nil
}

// Report the existing Windows error identity as part of a single root exit,
// so it is distinguishable from a join with an independent resume failure.
type windowsRootExit struct{}

func (windowsRootExit) Error() string {
	return fmt.Sprintf("%v: %v", errWorkflowAgentExited, windows.ERROR_PROCESS_ABORTED)
}

func (windowsRootExit) Is(target error) bool {
	return target == errWorkflowAgentExited || target == windows.ERROR_PROCESS_ABORTED
}

func (p *pausedProcess) close() {
	if p.handle != 0 {
		windows.CloseHandle(p.handle)
		p.handle = 0
	}
}

func (p *pausedProcess) release(root bool) error {
	if p.handle == 0 {
		return nil
	}
	state, err := windows.WaitForSingleObject(p.handle, 0)
	if err != nil {
		return err
	}
	if state != windows.WAIT_OBJECT_0 {
		status, _, _ := ntResumeProcess.Call(uintptr(p.handle))
		code := windows.NTStatus(uint32(status))
		if code == windows.STATUS_SUCCESS {
			p.close()
			return nil
		}
		if code != windows.STATUS_PROCESS_IS_TERMINATING {
			return code
		}
	}
	p.close()
	if root {
		return windowsRootExit{}
	}
	return nil
}

type pausedProcessTree struct {
	mu        sync.Mutex
	processes []*pausedProcess
	rootExit  error
}

func (tree *pausedProcessTree) resume() error {
	tree.mu.Lock()
	defer tree.mu.Unlock()
	var result error
	for i := len(tree.processes) - 1; i >= 0; i-- {
		p := tree.processes[i]
		if err := p.release(i == 0); err != nil {
			if i == 0 && isOnlyAgentExited(err) {
				tree.rootExit = err
			} else {
				result = errors.Join(result, fmt.Errorf("resume process %d: %w", p.pid, err))
			}
		}
	}
	// Remember a closed root across retries of any remaining descendants.
	return errors.Join(result, tree.rootExit)
}

func (tree *pausedProcessTree) close() {
	tree.mu.Lock()
	defer tree.mu.Unlock()
	for _, p := range tree.processes {
		p.close()
	}
}

// Suspend each generation before taking the snapshot for the next one. This
// includes tools started by a child while its parent was being suspended.
func pauseLocalWindowsAgent(pid int, dispatchedAt time.Time) (workflowPause, error) {
	if pid <= 1 || uint64(pid) > 1<<32-1 {
		return nil, windows.ERROR_INVALID_PARAMETER
	}
	if err := ntResumeProcess.Find(); err != nil {
		return nil, err
	}
	if err := ntSuspendProcess.Find(); err != nil {
		return nil, err
	}
	root, err := suspendProcess(uint32(pid), nil, dispatchedAt)
	if err != nil {
		return nil, err
	}
	tree := &pausedProcessTree{processes: []*pausedProcess{root}}
	seen := map[uint32]bool{root.pid: true}
	for start := 0; start < len(tree.processes); {
		children, err := processChildren()
		if err != nil {
			return rollbackWorkflowPause(tree, err)
		}
		parents := tree.processes[start:]
		start = len(tree.processes)
		for _, parent := range parents {
			for _, id := range children[parent.pid] {
				if seen[id] {
					continue
				}
				seen[id] = true
				child, err := suspendProcess(id, parent, time.Time{})
				if err != nil {
					return rollbackWorkflowPause(tree, fmt.Errorf("pause descendant %d: %w", id, err))
				}
				if child != nil {
					tree.processes = append(tree.processes, child)
				}
			}
		}
	}
	return tree, nil
}
