//go:build unix

package engine

import (
	"os"
	"syscall"
)

func processAlive(p *os.Process) bool {
	if p == nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}
