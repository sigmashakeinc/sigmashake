//go:build windows

package terminal

func platformClaudeSigtermSupported() bool { return false }

func platformPidAlive(int) bool { return false }

func platformClaudeSigtermOps(s *Session) (claudeSigtermOps, error) {
	return unsupportedClaudeSigtermOps(s)
}
