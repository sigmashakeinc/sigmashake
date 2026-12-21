//go:build unix

package ruleinbox

import (
	"os"
	"syscall"
)

func openReadNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

func openAppendNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_APPEND|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0o644)
}

func linkCount(f *os.File) (n uint64, ok bool) {
	fi, err := f.Stat()
	if err != nil {
		return 0, false
	}
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, false
	}
	return uint64(st.Nlink), true //nolint:unconvert // the type differs by OS
}
