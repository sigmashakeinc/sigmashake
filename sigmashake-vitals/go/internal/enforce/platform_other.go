//go:build !linux

package enforce

import (
	"errors"
	"syscall"
)

var errNoSignalOnThisOS = errors.New("enforce: signals by PID are not used on this OS")

func defaultKill(pid int, sig syscall.Signal) error {
	return errNoSignalOnThisOS
}

func forkBreakerUnsupportedReason() string {
	return "The fork-storm breaker needs the Linux cgroup v2 freezer. It is not available on this OS."
}

func vmShedUnsupportedReason() string {
	return "The VM shed uses libvirt (virsh). It is not available on this OS."
}
