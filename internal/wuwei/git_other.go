//go:build !windows

package wuwei

import "os/exec"

func hideGitWindow(_ *exec.Cmd) {}
