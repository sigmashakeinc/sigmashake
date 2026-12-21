//go:build darwin

package server

import (
	"encoding/binary"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func pulseReadLoad() pulseLoad {
	raw, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return pulseLoad{pulseEnv: pulseState(pulseStatusDown, "vm.loadavg read failed", "sysctl"), Cores: runtime.NumCPU()}
	}
	l, ok := parseDarwinLoadavg(raw)
	if !ok {
		return pulseLoad{pulseEnv: pulseState(pulseStatusDown, "vm.loadavg has an unknown layout", "bad_layout"), Cores: runtime.NumCPU()}
	}
	return pulseLoad{pulseEnv: pulseOK(), One: fp(l[0]), Five: fp(l[1]), Fifteen: fp(l[2]), Cores: runtime.NumCPU()}
}

func pulseReadMemory() (pulseNativeMem, bool) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil || total == 0 {
		return pulseNativeMem{}, false
	}
	page := uint64(os.Getpagesize())
	var pages uint64
	for _, name := range []string{"vm.page_free_count", "vm.page_speculative_count", "vm.page_purgeable_count", "vm.page_pageable_external_count"} {
		n, ok := sysctlCount(name)
		if !ok {
			return pulseNativeMem{}, false
		}
		pages += n
	}
	avail := pages * page
	if avail > total {
		avail = total
	}
	return pulseNativeMem{Avail: avail, Total: total}, true
}

func sysctlCount(name string) (uint64, bool) {
	raw, err := unix.SysctlRaw(name)
	if err != nil {
		return 0, false
	}
	switch len(raw) {
	case 4:
		return uint64(binary.LittleEndian.Uint32(raw)), true
	case 8:
		return binary.LittleEndian.Uint64(raw), true
	}
	return 0, false
}
