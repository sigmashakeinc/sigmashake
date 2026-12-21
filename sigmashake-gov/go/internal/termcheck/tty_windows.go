//go:build windows

package termcheck

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func ReaderIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	var mode uint32
	err := windows.GetConsoleMode(windows.Handle(f.Fd()), &mode)
	return err == nil
}
