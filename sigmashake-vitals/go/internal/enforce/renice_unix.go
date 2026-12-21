//go:build linux || darwin

package enforce

import "syscall"

const prioProcess = syscall.PRIO_PROCESS

func defaultSetpriority(which, who, prio int) error {
	return syscall.Setpriority(which, who, prio)
}
