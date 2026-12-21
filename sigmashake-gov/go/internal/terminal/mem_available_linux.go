//go:build linux

package terminal

func platformMemAvailable() (uint64, bool) { return readMemAvailable("/proc/meminfo") }
