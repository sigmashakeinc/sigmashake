//go:build darwin

package terminal

import (
	"os"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

const devFDDir = "/dev/fd"

func listOpenFDs() []int {
	dir, err := os.Open(devFDDir)
	if err != nil {
		return nil
	}
	self := int(dir.Fd())
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		return nil
	}
	fds := make([]int, 0, len(names))
	for _, name := range names {
		if n, convErr := strconv.Atoi(name); convErr == nil && n > 2 && n != self {
			fds = append(fds, n)
		}
	}
	return fds
}

func ptyMasterName(fd int) (string, error) {
	var buf [128]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), tiocptygnameDar, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", errno
	}
	for i, c := range buf {
		if c == 0 {
			if i == 0 {
				return "", unix.ENOTTY
			}
			return string(buf[:i]), nil
		}
	}
	return "", unix.ENOTTY
}

func isPtyMasterFD(fd int) bool {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR {
		return false
	}
	_, err := ptyMasterName(fd)
	return err == nil
}

func isLeakedMaster(fd int, keep map[int]bool) bool {
	if fd <= 2 || keep[fd] {
		return false
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC != 0 {
		return false
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil {
		return false
	}
	return isPtyMasterFD(fd)
}

func sweepInheritedPtmx(candidates []int, keep map[int]bool) int {
	closed := 0
	for _, fd := range candidates {
		if isLeakedMaster(fd, keep) && unix.Close(fd) == nil {
			closed++
		}
	}
	return closed
}
