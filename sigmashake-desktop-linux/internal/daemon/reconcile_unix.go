//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

func sendSigterm(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}
