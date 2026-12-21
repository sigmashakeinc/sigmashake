//go:build unix

package safefs

import (
	"os"
	"syscall"
)

func handleLinkCount(f *os.File) (uint64, bool, error) {
	fi, err := f.Stat()
	if err != nil {
		return 0, false, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false, nil
	}
	return uint64(st.Nlink), true, nil
}
