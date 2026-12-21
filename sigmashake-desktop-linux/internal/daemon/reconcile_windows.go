//go:build windows

package daemon

import "os"

func sendSigterm(p *os.Process) error {
	return p.Kill()
}
