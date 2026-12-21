//go:build darwin

package volume

import "syscall"

func blockSize(fsb *syscall.Statfs_t) uint64 {
	return uint64(fsb.Bsize)
}
