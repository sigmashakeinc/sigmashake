//go:build !windows

package config

import (
	"os"
	"syscall"
)

func ownedSocketDir(dir string) (exists, safe bool) {
	fi, err := os.Lstat(dir)
	if err != nil {
		return false, false
	}
	if !fi.IsDir() {
		return true, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return true, false
	}
	return true, int(st.Uid) == os.Getuid() && fi.Mode().Perm()&0o022 == 0
}
