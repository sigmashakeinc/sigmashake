//go:build windows

package terminal

func platformPurgeClaudePids(*Session) []int { return nil }

func purgeSignalPids(*Hub, *purgeSnapshot) {}

func platformPurgeClaudeProcs(string) ([]purgeProc, bool) {
	table, err := windowsProcTable()
	if err != nil {
		return nil, false
	}
	var procs []purgeProc
	for pid, p := range table {
		comm := winProcComm(p.exe)
		for _, bin := range claudeCommOnly {
			if commMatches(comm, bin) {
				argv, _ := windowsProcArgv(pid)
				procs = append(procs, purgeProc{pid: pid, argv: argv})
			}
		}
	}
	return procs, true
}
