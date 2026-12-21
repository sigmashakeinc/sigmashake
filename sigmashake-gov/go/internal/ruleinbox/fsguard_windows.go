//go:build windows

package ruleinbox

import (
	"os"
	"syscall"
)

func openReadNoBlock(path string) (*os.File, error) {
	return os.Open(path)
}

func openAppendNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
}

func linkCount(f *os.File) (n uint64, ok bool) {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return 0, false
	}
	return uint64(info.NumberOfLinks), true
}
