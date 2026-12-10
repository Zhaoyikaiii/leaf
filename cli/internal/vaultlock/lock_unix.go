//go:build unix

package vaultlock

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func tryFileLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return err == nil, err
}

func releaseFileLock(f *os.File) {
	f.Close() // Closing the descriptor releases flock.
}
