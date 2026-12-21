//go:build linux

package volume

import "syscall"

func blockSize(fsb *syscall.Statfs_t) uint64 {
	if fsb.Frsize != 0 {
		return uint64(fsb.Frsize)
	}
	return uint64(fsb.Bsize)
}
