//go:build !windows

package daemon

import "syscall"

func wave5SendSelfTerm(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
