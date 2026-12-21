//go:build darwin

package terminal

import "strings"

func platformPurgeClaudeProcs(string) ([]purgeProc, bool) {
	table, err := darwinProcTable()
	if err != nil {
		return nil, false
	}
	var procs []purgeProc
	for pid, p := range table {
		if p.zombie {
			continue
		}
		cl := darwinCmdline(pid)
		if claudeCmdlineIsClaude(cl) || claudeCommMatches(p.comm) {
			procs = append(procs, purgeProc{pid: pid, argv: strings.Split(strings.TrimRight(cl, "\x00"), "\x00")})
		}
	}
	return procs, true
}
