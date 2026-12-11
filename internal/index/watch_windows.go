package index

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"unicode/utf16"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

// ReadDirectoryChangesW can monitor a whole subtree with a single handle.
// With a separate handle for each child Windows can deny renaming its parent.
func watchSubtree(ctx context.Context, root string, events chan<- treeEvent) (<-chan struct{}, error) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("watch directory %s: %w", root, err)
	}
	const mask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	buffer := make([]byte, 64<<10)
	var op windows.Overlapped
	// The kernel owns these addresses past ReadDirectoryChanges's return,
	// until GetOverlappedResult reports completion (including cancellation).
	var pinned runtime.Pinner
	pinned.Pin(&buffer[0])
	pinned.Pin(&op)
	var ioMu sync.Mutex
	arm := func() error {
		// Serialize submitting a new read with cancellation of the pending one.
		ioMu.Lock()
		defer ioMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		op = windows.Overlapped{}
		err := windows.ReadDirectoryChanges(h, &buffer[0], uint32(len(buffer)), true, mask, nil, &op, 0)
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil
		}
		return err
	}
	if err := arm(); err != nil {
		pinned.Unpin()
		windows.CloseHandle(h)
		return nil, fmt.Errorf("watch directory %s: %w", root, err)
	}
	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		ioMu.Lock()
		windows.CancelIoEx(h, nil)
		ioMu.Unlock()
		close(canceled)
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer pinned.Unpin()
		defer func() {
			if !stop() {
				<-canceled
			}
			windows.CloseHandle(h)
		}()
		send := func(e treeEvent) bool {
			select {
			case <-ctx.Done():
				return false
			case events <- e:
				return true
			}
		}
		for {
			var n uint32
			if err := windows.GetOverlappedResult(h, &op, &n, true); err != nil {
				send(treeEvent{err: fmt.Errorf("read directory changes %s: %w", root, err)})
				return
			}
			if n == 0 || n > uint32(len(buffer)) {
				send(treeEvent{err: fsnotify.ErrEventOverflow})
				return
			}
			if !sendChanges(buffer[:n], root, send) {
				return
			}
			if err := arm(); err != nil {
				send(treeEvent{err: fmt.Errorf("watch directory %s: %w", root, err)})
				return
			}
		}
	}()
	return done, nil
}

// Each FILE_NOTIFY_INFORMATION entry has a 12-byte header followed by a
// UTF-16 file name. NextEntryOffset includes padding, and zero ends the list.
func sendChanges(data []byte, root string, send func(treeEvent) bool) bool {
	for len(data) >= 12 {
		next := binary.LittleEndian.Uint32(data)
		action := binary.LittleEndian.Uint32(data[4:])
		size := binary.LittleEndian.Uint32(data[8:])
		if size%2 != 0 || size > uint32(len(data)-12) {
			break
		}
		var op fsnotify.Op
		switch action {
		case windows.FILE_ACTION_ADDED, windows.FILE_ACTION_RENAMED_NEW_NAME:
			op = fsnotify.Create
		case windows.FILE_ACTION_REMOVED:
			op = fsnotify.Remove
		case windows.FILE_ACTION_RENAMED_OLD_NAME:
			op = fsnotify.Rename
		case windows.FILE_ACTION_MODIFIED:
			op = fsnotify.Write
		}
		if op != 0 {
			name := make([]uint16, size/2)
			for i := range name {
				name[i] = binary.LittleEndian.Uint16(data[12+i*2:])
			}
			event := fsnotify.Event{Name: filepath.Join(root, string(utf16.Decode(name))), Op: op}
			if !send(treeEvent{event: event}) {
				return false
			}
		}
		if next == 0 {
			return true
		}
		if next < 12+size || next > uint32(len(data)) {
			break
		}
		data = data[next:]
	}
	send(treeEvent{err: fsnotify.ErrEventOverflow})
	return false
}
