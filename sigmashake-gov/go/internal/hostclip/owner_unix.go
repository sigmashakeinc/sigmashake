//go:build unix

package hostclip

import (
	"os"
	"syscall"
)

func fileOwner(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Uid), true
}
