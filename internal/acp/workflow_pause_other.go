//go:build !windows

package acp

import (
	"errors"
	"time"
)

func pauseLocalWindowsAgent(pid int, dispatchedAt time.Time) (workflowPause, error) {
	return nil, errors.ErrUnsupported
}
