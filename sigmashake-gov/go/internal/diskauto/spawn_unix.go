//go:build !windows

package diskauto

import (
	"os/exec"
	"syscall"
)

const childNice = 19

func lowPriorityBeforeStart(_ *exec.Cmd) {}

func lowPriorityAfterStart(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, childNice)
	}
}
