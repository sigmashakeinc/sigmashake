//go:build !unix

package hostclip

import "os"

func fileOwner(os.FileInfo) (uint64, bool) { return 0, false }
