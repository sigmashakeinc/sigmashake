//go:build !windows

package terminal

import "golang.org/x/sys/unix"

func newPty(shell string, args []string, env []string, cols, rows uint16) (Pty, error) {
	return newUnixPty(shell, args, env, cols, rows)
}

func newPtyInDir(shell string, args []string, env []string, cols, rows uint16, dir string) (Pty, error) {
	return newUnixPtyInDir(shell, args, env, cols, rows, dir)
}

func dirSearchable(dir string) bool {
	return unix.Access(dir, unix.X_OK) == nil
}
