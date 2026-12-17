//go:build !windows

package index

import (
	"os"
	"syscall"
)

func tryVaultLock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK || err == syscall.EINTR {
		return false, nil
	}
	return err == nil, err
}

func unlockVaultFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func workflowProcessAlive(pid int) bool {
	return syscall.Kill(pid, 0) != syscall.ESRCH
}
