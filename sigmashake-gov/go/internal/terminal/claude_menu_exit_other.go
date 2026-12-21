//go:build !windows

package terminal

func platformClaudeMenuProcessExit(*Session) (bool, error) {
	return false, ErrClaudeSigtermUnsupported
}
