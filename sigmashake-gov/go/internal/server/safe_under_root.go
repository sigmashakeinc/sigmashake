package server

import (
	"io/fs"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/safefs"
)

var (
	errSafeSymlink     = safefs.ErrSymlink
	errSafePathChanged = safefs.ErrPathChanged
	errSafeNotRegular  = safefs.ErrNotRegular
	errSafeTooLarge    = safefs.ErrTooLarge
	errSafeBadPath     = safefs.ErrBadPath
)

const safeTempMarker = safefs.TempMarker

const safeDefaultMode = safefs.DefaultMode

func safePathErr(op, rel string, err error) error { return safefs.PathErr(op, rel, err) }

func safeIsLink(m fs.FileMode) bool { return safefs.IsLink(m) }

func safeReadUnderRoot(root, rel string, max int64) ([]byte, error) {
	return safefs.ReadUnderRoot(root, rel, max)
}

func safeStatUnderRoot(root, rel string) (fs.FileInfo, error) {
	return safefs.StatUnderRoot(root, rel)
}

func safeWriteUnderRoot(root, rel string, data []byte, mode fs.FileMode) error {
	return safefs.WriteUnderRoot(root, rel, data, mode)
}

func safeChtimesUnderRoot(root, rel string, atime, mtime time.Time) error {
	return safefs.ChtimesUnderRoot(root, rel, atime, mtime)
}

func safeDirUnderRoot(root, rel string) (string, error) {
	return safefs.DirUnderRoot(root, rel)
}

func safeRemoveUnderRoot(root, rel string) error {
	return safefs.RemoveUnderRoot(root, rel)
}

func safeReadPortable(root, rel string, max int64) ([]byte, error) {
	return safefs.ReadPortable(root, rel, max)
}

func safeStatPortable(root, rel string) (fs.FileInfo, error) {
	return safefs.StatPortable(root, rel)
}

func safeWritePortable(root, rel string, data []byte, mode fs.FileMode) error {
	return safefs.WritePortable(root, rel, data, mode)
}

func safeChtimesPortable(root, rel string, atime, mtime time.Time) error {
	return safefs.ChtimesPortable(root, rel, atime, mtime)
}

func safeDirPortable(root, rel string) (string, error) {
	return safefs.DirPortable(root, rel)
}
