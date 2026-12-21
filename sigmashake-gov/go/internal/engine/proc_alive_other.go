//go:build !unix

package engine

import "os"

func processAlive(p *os.Process) bool {
	return p != nil
}
