//go:build !windows

package terminal

import (
	"os"
	"syscall"
)

func dirWritableByOthers(fi os.FileInfo) bool {
	return fi.Mode().Perm()&0o022 != 0
}

func dirOwnedByDaemonUser(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
