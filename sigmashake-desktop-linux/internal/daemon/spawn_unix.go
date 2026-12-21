//go:build !windows

package daemon

import (
	"os/exec"
	"syscall"
)

func setSysProcAttr(cmd *exec.Cmd) {
	attr := &syscall.SysProcAttr{
		Setpgid: true,
	}
	bindToParentLife(attr)
	cmd.SysProcAttr = attr
}

func setSysProcAttrKept(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func terminateChild(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
}

func killChild(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

func superviseChild(pid int) bool {
	_ = pid
	return true
}
