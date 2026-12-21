//go:build windows

package server

import (
	"fmt"
	"net"
	"os"
)

func adoptOrListen(addr string) (net.Listener, error) {
	_ = os.Unsetenv(envListenFD)
	return net.Listen("tcp", addr)
}

func (s *Server) prepareListenFDDup() (int, func(), error) {
	return -1, func() {}, fmt.Errorf("server: listen FD inherit unsupported on windows")
}
