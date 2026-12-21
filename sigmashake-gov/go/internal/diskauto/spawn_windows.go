//go:build windows

package diskauto

import (
	"os/exec"
	"syscall"
)

const belowNormalPriorityClass = 0x00004000

func lowPriorityBeforeStart(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= belowNormalPriorityClass
}

func lowPriorityAfterStart(_ *exec.Cmd) {}
