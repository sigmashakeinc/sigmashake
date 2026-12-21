package server

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type pulseMemoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var pulseGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func pulseReadLoad() pulseLoad {
	return pulseLoad{pulseEnv: pulseState(pulseStatusNoSupp, "load average is not supported on "+runtime.GOOS, ""), Cores: runtime.NumCPU()}
}

func pulseReadMemory() (pulseNativeMem, bool) {
	st := pulseMemoryStatusEx{Length: uint32(unsafe.Sizeof(pulseMemoryStatusEx{}))}
	if r, _, _ := pulseGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st))); r == 0 || st.TotalPhys == 0 {
		return pulseNativeMem{}, false
	}
	avail := st.AvailPhys
	if avail > st.TotalPhys {
		avail = st.TotalPhys
	}
	return pulseNativeMem{Avail: avail, Total: st.TotalPhys}, true
}
