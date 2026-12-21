//go:build !windows

package terminal

import (
	"os"
	"syscall"
)

func rootOwnedFile(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
