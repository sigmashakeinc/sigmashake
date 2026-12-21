//go:build !linux && !darwin && !windows

package terminal

func platformPurgeClaudeProcs(string) ([]purgeProc, bool) { return nil, false }
