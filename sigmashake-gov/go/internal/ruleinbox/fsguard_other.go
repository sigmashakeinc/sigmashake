//go:build !unix && !windows

package ruleinbox

import "os"

func openReadNoBlock(path string) (*os.File, error) { return os.Open(path) }

func openAppendNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
}

func linkCount(*os.File) (n uint64, ok bool) { return 0, false }
