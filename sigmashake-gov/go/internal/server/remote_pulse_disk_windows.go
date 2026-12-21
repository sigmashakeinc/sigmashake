package server

import (
	"strings"

	"golang.org/x/sys/windows"
)

func pulseStatVolume(path string) (pulseVolStat, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return pulseVolStat{}, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return pulseVolStat{}, err
	}
	root := make([]uint16, windows.MAX_PATH+1)
	id := path
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) == nil {
		id = windows.UTF16ToString(root)
	}
	return pulseVolStat{Total: total, Free: free, Avail: avail, ID: strings.ToUpper(id)}, nil
}
