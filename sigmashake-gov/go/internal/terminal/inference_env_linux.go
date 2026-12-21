//go:build linux

package terminal

import (
	"errors"
	"os"
)

func readProcessParent(pid int) (int, error) {
	b, err := os.ReadFile(procPath(pid, "stat"))
	if err != nil {
		return 0, err
	}
	ppid, ok := parseStatPPID(string(b))
	if !ok {
		return 0, errors.New("stat line is malformed")
	}
	return ppid, nil
}
