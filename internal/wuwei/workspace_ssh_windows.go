package wuwei

import (
	"os/exec"
	"syscall"
)

func hideWorkspaceSSH(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
