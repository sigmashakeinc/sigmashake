//go:build !windows

package procreap

import "syscall"

func Reap(pid int) {
	for {
		var ws syscall.WaitStatus
		if _, err := syscall.Wait4(pid, &ws, 0, nil); err == syscall.EINTR {
			continue
		}
		return
	}
}
