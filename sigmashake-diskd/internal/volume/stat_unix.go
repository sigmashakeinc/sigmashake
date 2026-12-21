//go:build linux || darwin

package volume

import (
	"strconv"
	"syscall"
)

func statPlatform(path string) (total, free uint64, id string, err error) {
	var fsb syscall.Statfs_t
	if err = syscall.Statfs(path, &fsb); err != nil {
		return 0, 0, "", err
	}
	var st syscall.Stat_t
	if err = syscall.Stat(path, &st); err != nil {
		return 0, 0, "", err
	}
	bsize := blockSize(&fsb)
	total = uint64(fsb.Blocks) * bsize
	free = uint64(fsb.Bavail) * bsize
	id = strconv.FormatUint(uint64(st.Dev), 10)
	return total, free, id, nil
}
