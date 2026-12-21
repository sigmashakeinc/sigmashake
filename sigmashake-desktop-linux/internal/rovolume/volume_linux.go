//go:build linux

package rovolume

import "golang.org/x/sys/unix"

func volumeIsReadOnly(path string) (bool, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false, err
	}
	return uint64(st.Flags)&unix.ST_RDONLY != 0, nil
}
