//go:build linux

package server

import "golang.org/x/sys/unix"

func adviseWillNeed(fd uintptr) {
	_ = unix.Fadvise(int(fd), 0, 0, unix.FADV_WILLNEED)
}
