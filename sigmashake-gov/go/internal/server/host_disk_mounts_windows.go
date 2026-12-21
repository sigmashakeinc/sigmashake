//go:build windows

package server

import "golang.org/x/sys/windows"

func hostDiskMountPaths() []string {
	return hostDiskFixedRoots(hostDiskDriveStrings())
}

func hostDiskDriveStrings() []uint16 {
	buf := make([]uint16, 512)
	n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
	if err != nil || n == 0 {
		return nil
	}
	if int(n) > len(buf) {
		buf = make([]uint16, n)
		n, err = windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
		if err != nil || n == 0 || int(n) > len(buf) {
			return nil
		}
	}
	return buf[:n]
}

func hostDiskFixedRoots(list []uint16) []string {
	var out []string
	start := 0
	for i, c := range list {
		if c != 0 {
			continue
		}
		if i > start {
			root := windows.UTF16ToString(list[start:i])
			if hostDiskIsFixedDrive(root) {
				out = append(out, root)
			}
		}
		start = i + 1
	}
	return out
}

func hostDiskIsFixedDrive(root string) bool {
	p, err := windows.UTF16PtrFromString(root)
	return err == nil && windows.GetDriveType(p) == windows.DRIVE_FIXED
}
