//go:build !windows

package store

import "os"

func syncDirOS(d *os.File) error { return d.Sync() }
