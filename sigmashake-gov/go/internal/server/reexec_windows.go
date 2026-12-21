//go:build windows

package server

import "fmt"

const reexecSupportedOnPlatform = false

func (s *Server) performReexec(binaryPath string) error {
	return fmt.Errorf("server: reexec unsupported on windows")
}
