//go:build !windows

package terminal

func detectWinLiveAgent(*Session) string { return "" }

func detectCrossCLIAgent(s *Session) string {
	id := s.liveAgentFresh()
	if id == claudeAgentID {
		return id
	}
	if detectRemoteLauncher(s) {
		return claudeAgentID
	}
	return id
}
