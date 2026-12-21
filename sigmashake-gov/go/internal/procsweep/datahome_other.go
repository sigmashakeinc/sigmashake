//go:build !darwin

package procsweep

import "runtime"

func environOf(pid int) []byte {
	if runtime.GOOS == "linux" {
		return readLinuxEnviron(pid)
	}
	return nil
}
