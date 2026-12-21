//go:build linux

package termcheck

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func ReaderIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
