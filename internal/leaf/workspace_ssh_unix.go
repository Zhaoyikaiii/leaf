//go:build !windows

package leaf

import "os/exec"

func hideWorkspaceSSH(*exec.Cmd) {}
