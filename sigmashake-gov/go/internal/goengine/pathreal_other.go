//go:build !unix

package goengine

import "os"

const pathRealOS = false

func linkCount(os.FileInfo) uint64 { return 2 }
