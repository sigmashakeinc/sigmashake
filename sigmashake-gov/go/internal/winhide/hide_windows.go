//go:build windows

package winhide

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func Hide(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	if shouldAddNoWindow(uint32(cmd.SysProcAttr.CreationFlags)) {
		cmd.SysProcAttr.CreationFlags |= createNoWindow
	}
}
