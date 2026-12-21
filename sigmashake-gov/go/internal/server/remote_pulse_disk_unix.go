//go:build darwin || linux

package server

import "golang.org/x/sys/unix"

func pulseStatVolume(path string) (pulseVolStat, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return pulseVolStat{}, err
	}
	bs := uint64(st.Bsize)
	return pulseVolStat{
		Total: uint64(st.Blocks) * bs,
		Free:  uint64(st.Bfree) * bs,
		Avail: uint64(st.Bavail) * bs,
		ID:    pulseFsidID(st.Fsid.Val),
	}, nil
}
