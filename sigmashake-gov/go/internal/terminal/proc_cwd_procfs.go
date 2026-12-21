//go:build !windows && !darwin

package terminal

import "os"

func pidCwd(pid int) string {
	target, err := os.Readlink(procPath(pid, "cwd"))
	if err != nil {
		return ""
	}
	return target
}
