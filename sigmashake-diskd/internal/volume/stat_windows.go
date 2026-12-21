//go:build windows

package volume

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumePathNameW  = kernel32.NewProc("GetVolumePathNameW")
)

func statPlatform(path string) (total, free uint64, id string, err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, 0, "", err
	}
	p, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return 0, 0, "", err
	}
	var avail, tot, totFree uint64
	r, _, e := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)),
		uintptr(unsafe.Pointer(&tot)),
		uintptr(unsafe.Pointer(&totFree)),
	)
	if r == 0 {
		return 0, 0, "", e
	}
	buf := make([]uint16, syscall.MAX_PATH+1)
	r, _, e = procGetVolumePathNameW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if r == 0 {
		return 0, 0, "", e
	}
	return tot, avail, syscall.UTF16ToString(buf), nil
}
