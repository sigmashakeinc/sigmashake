package config

import (
	"os"
	"time"
)

var atomicRenameFn = atomicRename

var atomicRenameOnce = os.Rename

var atomicRenameRetryable = renameRetryablePlatform

var atomicRenameBackoff = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond}

func atomicRename(oldpath, newpath string) error {
	for i := 0; ; i++ {
		err := atomicRenameOnce(oldpath, newpath)
		if err == nil || !atomicRenameRetryable(err) || i >= len(atomicRenameBackoff) {
			return err
		}
		time.Sleep(atomicRenameBackoff[i])
	}
}
