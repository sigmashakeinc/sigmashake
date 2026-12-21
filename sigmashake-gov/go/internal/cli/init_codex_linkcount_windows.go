//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

func codexSupportedModeBits(mode os.FileMode) os.FileMode {
	if mode.Perm()&0o200 != 0 {
		return 0o666
	}
	return 0o444
}

var codexWindowsFileLinkCount = func(file *os.File) (uint64, error) {
	var metadata windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &metadata); err != nil {
		return 0, err
	}
	return uint64(metadata.NumberOfLinks), nil
}

func codexFileLinkCount(file *os.File, _ os.FileInfo) (uint64, bool) {
	links, err := codexWindowsFileLinkCount(file)
	if err != nil || links == 0 {
		return 0, false
	}
	return links, true
}
