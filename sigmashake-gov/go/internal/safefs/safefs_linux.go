package safefs

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

func safeSetTimes(fd int, ts []unix.Timespec) error {
	if len(ts) != 2 {
		return unix.EINVAL
	}
	_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(fd), 0, uintptr(unsafe.Pointer(&ts[0])), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
