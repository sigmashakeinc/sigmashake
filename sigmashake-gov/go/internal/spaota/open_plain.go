//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package spaota

import (
	"errors"
	"os"
)

func openSignedCopy(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	li, err := os.Lstat(path)
	if err != nil {
		f.Close()
		return nil, err
	}
	if !li.Mode().IsRegular() || !os.SameFile(fi, li) {
		f.Close()
		return nil, errors.New("not the regular file that was checked")
	}
	return f, nil
}
