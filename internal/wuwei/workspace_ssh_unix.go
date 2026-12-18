//go:build !windows

package wuwei

import "os/exec"

func hideWorkspaceSSH(*exec.Cmd) {}
