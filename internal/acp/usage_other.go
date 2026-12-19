//go:build !windows

package acp

import "os/exec"

func hideUsageWindow(_ *exec.Cmd) {}
