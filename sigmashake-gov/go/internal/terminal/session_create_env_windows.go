//go:build windows

package terminal

import "os"

func dirWritableByOthers(os.FileInfo) bool { return false }

func dirOwnedByDaemonUser(os.FileInfo) bool { return true }
