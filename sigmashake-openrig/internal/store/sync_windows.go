//go:build windows

package store

import "os"

func syncDirOS(*os.File) error { return nil }
