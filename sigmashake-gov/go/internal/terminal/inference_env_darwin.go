//go:build darwin

package terminal

import (
	"errors"

	"golang.org/x/sys/unix"
)

func readProcessEnv(pid int) ([]string, error) {
	blob, err := darwinProcArgs(pid)
	if err != nil {
		return nil, err
	}
	if len(blob) > maxShellEnvBytes {
		return nil, errors.New("procargs block is too large")
	}
	_, environ, ok := parseProcArgs2(blob)
	if !ok {
		return nil, errors.New("procargs block is malformed")
	}
	return splitEnvUntilEmpty(environ), nil
}

var darwinProcParent = func(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(kp.Eproc.Ppid), nil
}

func readProcessParent(pid int) (int, error) { return darwinProcParent(pid) }
