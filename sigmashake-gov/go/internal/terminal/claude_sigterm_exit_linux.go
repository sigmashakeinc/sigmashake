//go:build linux

package terminal

import (
	"errors"
	"os"
	"strings"
)

func init() {
	sigtermReader = func() sigtermProcReader { return procFSSigtermReader("/proc") }
}

func procFSSigtermReader(root string) sigtermProcReader {
	return sigtermProcReader{
		findClaudes: func(shell int) []int {
			children, comm := procTreeAccessorsAt(root)
			return claudePidsFromTree(shell, children, comm)
		},
		cmdline: func(pid int) (string, bool) {
			b, err := readCapped(procPathAt(root, pid, "cmdline"))
			return string(b), err == nil && len(b) > 0
		},
		environ: func(pid int) ([]byte, bool) {
			b, err := readCapped(procPathAt(root, pid, "environ"))
			return b, err == nil
		},
		parent: func(pid int) (int, bool) {
			b, err := os.ReadFile(procPathAt(root, pid, "stat"))
			if err != nil {
				return 0, false
			}
			return parseStatPPID(string(b))
		},
		alive: func(pid int) bool {
			b, err := os.ReadFile(procPathAt(root, pid, "stat"))
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return false
				}
				return killAlive(pid)
			}
			s := string(b)
			if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) && (s[i+2] == 'Z' || s[i+2] == 'X') {
				return false
			}
			return true
		},
	}
}
