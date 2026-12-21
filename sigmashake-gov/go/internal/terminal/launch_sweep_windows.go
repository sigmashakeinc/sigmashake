//go:build windows

package terminal

import "os"

func ownedByCurrentUser(os.FileInfo) bool { return true }
