//go:build !linux && !darwin

package terminal

func detectLiveAgent(_ *Session) string { return "" }

func detectClaudePid(_ *Session) int { return 0 }

func detectToolBusy(_ *Session) bool { return false }
