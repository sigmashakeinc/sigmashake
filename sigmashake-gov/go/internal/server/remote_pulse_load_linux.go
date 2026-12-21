//go:build linux

package server

import "runtime"

func pulseReadLoad() pulseLoad {
	raw := readSmallRegularFile("/proc/loadavg", 256)
	l, ok := parseProcLoadavg(raw)
	if !ok {
		return pulseLoad{pulseEnv: pulseState(pulseStatusDown, "/proc/loadavg read failed", "proc"), Cores: runtime.NumCPU()}
	}
	return pulseLoad{pulseEnv: pulseOK(), One: fp(l[0]), Five: fp(l[1]), Fifteen: fp(l[2]), Cores: runtime.NumCPU()}
}

func pulseReadMemory() (pulseNativeMem, bool) {
	avail, total, ok := parseProcMeminfo(readSmallRegularFile("/proc/meminfo", 64<<10))
	if !ok {
		return pulseNativeMem{}, false
	}
	return pulseNativeMem{Avail: avail, Total: total}, true
}
