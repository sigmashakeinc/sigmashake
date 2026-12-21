//go:build !unix

package safefs

import (
	"io/fs"
	"os"
)

type rootOwner struct{}

func (rootOwner) foreign(fs.FileInfo) bool { return false }

func (rootOwner) chown(*os.File) error { return nil }

func safePortableRootOwner(string, string, *os.Root) (rootOwner, error) {
	return rootOwner{}, nil
}
