//go:build unix

package goengine

import (
	"os"
	"syscall"
)

const pathRealOS = true

func linkCount(fi os.FileInfo) uint64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 2
	}
	return uint64(st.Nlink) //nolint:unconvert // the type differs by platform
}
