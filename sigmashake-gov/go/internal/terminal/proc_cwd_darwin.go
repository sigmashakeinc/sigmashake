//go:build darwin

package terminal

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	procInfoCallPidInfo  = 2
	procPidVnodePathInfo = 9
	vnodeInfoSize        = 152
	vnodePathMax         = 1024
	vnodePathInfoSize    = 2 * (vnodeInfoSize + vnodePathMax)
)

func pidCwd(pid int) string {
	var buf [vnodePathInfoSize]byte
	n, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, procInfoCallPidInfo, uintptr(pid),
		procPidVnodePathInfo, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 || n < vnodeInfoSize+1 {
		return ""
	}
	path := buf[vnodeInfoSize : vnodeInfoSize+vnodePathMax]
	for i, c := range path {
		if c == 0 {
			return string(path[:i])
		}
	}
	return ""
}
