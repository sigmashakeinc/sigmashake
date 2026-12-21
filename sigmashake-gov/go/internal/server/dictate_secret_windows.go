//go:build windows

package server

import "os"

func dictOpenSecretFile(path string) (*os.File, error) {
	return os.Open(path)
}

func dictSecretOwnerOK(fi os.FileInfo) bool {
	return true
}
