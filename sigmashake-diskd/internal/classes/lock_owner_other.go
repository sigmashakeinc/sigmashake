//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package classes

import "os"

func ownedByMe(string, os.FileInfo) bool { return false }
