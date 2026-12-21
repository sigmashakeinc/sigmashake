//go:build windows

package terminal

import "os"

func rootOwnedFile(os.FileInfo) bool { return false }
