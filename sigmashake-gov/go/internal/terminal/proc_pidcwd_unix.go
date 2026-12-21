//go:build !windows

package terminal

func ProcessCwd(pid int) string {
	if pid <= 0 {
		return ""
	}
	return pidCwd(pid)
}
