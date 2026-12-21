//go:build !windows

package cli

import "syscall"

func codexProcessLive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
