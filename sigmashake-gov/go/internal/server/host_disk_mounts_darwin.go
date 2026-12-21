//go:build darwin

package server

import "golang.org/x/sys/unix"

func hostDiskMountPaths() []string {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return nil
	}
	buf := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for i := 0; i < n && i < len(buf); i++ {
		fs := unix.ByteSliceToString(buf[i].Fstypename[:])
		mp := unix.ByteSliceToString(buf[i].Mntonname[:])
		if !hostDiskKeepMount(fs, mp, buf[i].Flags, unix.MNT_LOCAL) || seen[mp] {
			continue
		}
		seen[mp] = true
		out = append(out, mp)
	}
	return out
}
