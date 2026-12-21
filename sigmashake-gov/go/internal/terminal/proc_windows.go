//go:build windows

package terminal

func procCwd(_ *Session) string { return "" }

func captureRestoreCommand(_ *Session) string { return "" }

func shellInForeground(_ *Session) (bool, bool) { return false, false }

func (s *Session) ptyPid() int { return 0 }

func (s *Session) inferenceShellPid() int { return 0 }
