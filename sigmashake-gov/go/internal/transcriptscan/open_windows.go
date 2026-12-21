//go:build windows

package transcriptscan

import "os"

func openNoBlock(path string) (*os.File, error) {
	return os.Open(path)
}

func openReadWrite(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR, 0)
}

func linkCount(os.FileInfo) uint64 { return 1 }
