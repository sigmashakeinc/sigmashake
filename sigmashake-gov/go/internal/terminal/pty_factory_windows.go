//go:build windows

package terminal

func newPty(shell string, args []string, env []string, cols, rows uint16) (Pty, error) {
	return newWindowsPty(shell, args, env, cols, rows)
}

func newPtyInDir(shell string, args []string, env []string, cols, rows uint16, dir string) (Pty, error) {
	return newWindowsPtyInDir(shell, args, env, cols, rows, dir)
}

func dirSearchable(string) bool { return true }
