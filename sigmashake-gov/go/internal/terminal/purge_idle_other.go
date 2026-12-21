//go:build !linux

package terminal

func platformPurgeShellKids(*Session) ([]string, bool) { return nil, false }

func platformPurgeOnlyShell(*Session) bool { return false }

func platformPurgeShellCPU(*Session) (uint64, bool) { return 0, false }
