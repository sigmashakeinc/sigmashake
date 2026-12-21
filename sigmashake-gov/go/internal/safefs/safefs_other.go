//go:build !(linux || darwin)

package safefs

import (
	"io/fs"
	"time"
)

func ReadUnderRoot(root, rel string, max int64) ([]byte, error) {
	return ReadPortable(root, rel, max)
}

func StatUnderRoot(root, rel string) (fs.FileInfo, error) {
	return StatPortable(root, rel)
}

func WriteUnderRoot(root, rel string, data []byte, mode fs.FileMode) error {
	return WritePortable(root, rel, data, mode)
}

func ChtimesUnderRoot(root, rel string, atime, mtime time.Time) error {
	return ChtimesPortable(root, rel, atime, mtime)
}

func DirUnderRoot(root, rel string) (string, error) {
	return DirPortable(root, rel)
}

func RemoveUnderRoot(root, rel string) error {
	return RemovePortable(root, rel)
}
