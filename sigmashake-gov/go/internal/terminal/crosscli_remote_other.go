//go:build !linux && !darwin && !windows

package terminal

func detectRemoteLauncher(_ *Session) bool { return false }
