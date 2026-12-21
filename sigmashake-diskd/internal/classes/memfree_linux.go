//go:build linux

package classes

import "os"

func memFreeOS() (uint64, bool) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	return parseMeminfo(data)
}
