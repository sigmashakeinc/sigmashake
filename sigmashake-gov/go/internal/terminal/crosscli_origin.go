package terminal

var shellPaneLiveCLI = defaultShellPaneLiveCLI

func defaultShellPaneLiveCLI(s *Session) string {
	if id := s.LiveAgent(); id != "" {
		return id
	}
	return detectWinLiveAgent(s)
}

func (s *Session) quotaFromAgent(paneAgent string) string {
	if paneAgent != "" {
		return paneAgent
	}
	return shellPaneLiveCLI(s)
}

var liveCLIComms = buildLiveCLIComms()

func buildLiveCLIComms() map[string]string {
	out := make(map[string]string, len(liveAgentComm))
	for id, bin := range liveAgentComm {
		if id != claudeAgentID {
			out[id] = bin
		}
	}
	return out
}

var winLiveCLINames = buildWinLiveCLINames()

func buildWinLiveCLINames() map[string]bool {
	out := make(map[string]bool, len(liveCLIComms))
	for _, bin := range liveCLIComms {
		out[bin] = true
	}
	return out
}

func winLiveAgentUnder(shell int, table map[int]winProc, readErr error) string {
	if shell <= 0 || readErr != nil || len(table) == 0 {
		return ""
	}
	children, comm := winTreeAccessors(table)
	pids, truncated := winSubtreePids(shell, children, comm, winLiveCLINames)
	if truncated {
		return ""
	}
	for _, pid := range pids {
		if id, ok := liveAgentMatchComm(comm(pid), liveCLIComms); ok {
			return id
		}
	}
	return ""
}
