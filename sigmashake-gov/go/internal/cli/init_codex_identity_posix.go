//go:build !windows

package cli

import (
	"fmt"
	"os"
	"syscall"
)

func codexStableFileIdentity(_ *os.File, info os.FileInfo) (string, string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil {
		return "", "", fmt.Errorf("unsupported POSIX file identity %T", info.Sys())
	}
	return fmt.Sprint(stat.Dev), fmt.Sprint(stat.Ino), nil
}
