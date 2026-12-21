//go:build !windows

package server

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func init() {
	if fd, ok := parseListenFD(os.Getenv(envListenFD)); ok {
		unix.CloseOnExec(fd)
	}
}

func parseListenFD(raw string) (int, bool) {
	fd, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || fd < 3 {
		return -1, false
	}
	return fd, true
}
