//go:build unix

package server

import (
	"os"
	"syscall"
)

var dictSecretEuid = os.Geteuid

func dictOpenSecretFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func dictSecretOwnerOK(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int64(st.Uid) == int64(dictSecretEuid())
}
