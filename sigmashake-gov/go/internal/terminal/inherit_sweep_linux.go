//go:build linux

package terminal

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

const procSelfFD = "/proc/self/fd"

const (
	ptmxMajor = 5
	ptmxMinor = 2
)

func listOpenFDs() []int {
	entries, err := os.ReadDir(procSelfFD)
	if err != nil {
		return nil
	}
	fds := make([]int, 0, len(entries))
	for _, e := range entries {
		if n, convErr := strconv.Atoi(e.Name()); convErr == nil && n > 2 {
			fds = append(fds, n)
		}
	}
	return fds
}

func isPtmxFD(fd int) bool {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return false
	}
	rdev := uint64(st.Rdev)
	return st.Mode&unix.S_IFMT == unix.S_IFCHR &&
		unix.Major(rdev) == ptmxMajor && unix.Minor(rdev) == ptmxMinor
}

func sweepInheritedPtmx(candidates []int, keep map[int]bool) int {
	closed := 0
	for _, fd := range candidates {
		if fd <= 2 || keep[fd] {
			continue
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		status, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil || status&unix.O_PATH != 0 {
			continue
		}
		if !isPtmxFD(fd) {
			continue
		}
		if unix.Close(fd) == nil {
			closed++
		}
	}
	return closed
}
