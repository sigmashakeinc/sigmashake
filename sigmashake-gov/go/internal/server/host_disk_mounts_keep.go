package server

import "strings"

func hostDiskKeepMount(fstype, mount string, flags, localBit uint32) bool {
	if flags&localBit == 0 || mount == "" {
		return false
	}
	switch fstype {
	case "devfs", "autofs", "nullfs":
		return false
	}
	if strings.HasPrefix(mount, "/System/Volumes/") && mount != "/System/Volumes/Data" {
		return false
	}
	return true
}
