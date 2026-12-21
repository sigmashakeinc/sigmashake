//go:build windows

package terminal

func claudePtyChildPid(_ *Session) int { return 0 }
