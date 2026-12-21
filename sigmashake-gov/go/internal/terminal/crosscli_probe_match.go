package terminal

func winCrossCLIDecision(shell int, table map[int]winProc, readErr error, argvOf func(int) ([]string, bool)) string {
	return winCrossCLIDecisionImg(shell, table, readErr, argvOf, nil)
}

func winCrossCLIDecisionImg(shell int, table map[int]winProc, readErr error, argvOf func(int) ([]string, bool), imageOf func(int) (string, bool)) string {
	if shell <= 0 {
		return ""
	}
	if readErr != nil {
		return claudeAgentID
	}
	return winClaudeUnderImg(shell, table, argvOf, imageOf)
}
