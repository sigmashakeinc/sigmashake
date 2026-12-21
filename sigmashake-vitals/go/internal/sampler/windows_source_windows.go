//go:build windows

package sampler

import (
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes   = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStat = kernel32.NewProc("GlobalMemoryStatusEx")
)

type realWindowsSource struct{}

func (realWindowsSource) systemTimes() (sysTimes, bool) {
	var idle, kernel, user syscall.Filetime
	r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return sysTimes{}, false
	}
	return sysTimes{
		idle:   filetimeToUint64(idle.HighDateTime, idle.LowDateTime),
		kernel: filetimeToUint64(kernel.HighDateTime, kernel.LowDateTime),
		user:   filetimeToUint64(user.HighDateTime, user.LowDateTime),
	}, true
}

func (realWindowsSource) memoryStatus() (memoryStatusEx, bool) {
	ms := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	r, _, _ := procGlobalMemoryStat.Call(uintptr(unsafe.Pointer(&ms)))
	if r == 0 {
		return memoryStatusEx{}, false
	}
	return ms, true
}
