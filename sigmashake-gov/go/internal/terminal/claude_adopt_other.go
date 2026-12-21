//go:build !linux && !darwin && !windows

package terminal

func probeClaudeSession(_ *Session, _, _ string) claudeProbe { return claudeProbe{} }
