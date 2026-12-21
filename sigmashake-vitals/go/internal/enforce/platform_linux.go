//go:build linux

package enforce

import "syscall"

func defaultKill(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

func forkBreakerUnsupportedReason() string { return "" }

func vmShedUnsupportedReason() string { return "" }
