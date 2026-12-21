//go:build !windows

package terminal

func claudePtyChildPid(s *Session) int { return s.ptyPid() }
