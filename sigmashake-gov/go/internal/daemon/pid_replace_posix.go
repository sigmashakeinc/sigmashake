//go:build !windows

package daemon

import "os"

func daemonAtomicReplacePIDFile(tempPath, targetPath string) error {
	return os.Rename(tempPath, targetPath)
}
