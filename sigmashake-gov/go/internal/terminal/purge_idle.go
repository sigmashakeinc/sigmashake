package terminal

import "time"

const purgeSampleGap = 250 * time.Millisecond

var (
	purgeNow        = time.Now
	purgeAgentRuns  = func(s *Session) bool { return s.liveAgentFresh() != "" }
	purgeShellFg    = shellInForeground
	purgeShellKids  = platformPurgeShellKids
	purgeOnlyShell  = platformPurgeOnlyShell
	purgeShellCPU   = platformPurgeShellCPU
	purgeBeforeKill = func(string) {}
	purgeAfterCheck = func(string) {}
)

func purgeHandTypedClaude(s *Session) bool {
	return purgeHandWhy(s) == ""
}

const (
	keptClient       = "a client is attached"
	keptRestore      = "the pane restores"
	keptShown        = "a window shows the pane"
	keptShownUnknown = "the layout is unknown"
	keptBootRestore  = "the boot restore runs"
	keptAgentLive    = "the agent of the pane has not ended"
	keptNoHook       = "a live shell has no Claude record"
	keptRecent       = "the pane printed in the last 10 minutes"
	keptPrompt       = "the shell is not at its prompt"
	keptAgentRuns    = "an agent runs in the pane"
	keptFgUnknown    = "the foreground job is not known"
	keptFgJob        = "a job runs in the foreground"
	keptKidsUnread   = "the children of the shell cannot be read"
	keptChild        = "the shell has a child process"
	keptScope        = "another process may run in the pane scope"
	keptCPUUnread    = "the CPU time of the shell cannot be read"
	keptCPUUsed      = "the shell used CPU between the two samples"
	keptChanged      = "the pane changed before the end"
	keptWoke         = "woke before the end"
)

func purgeHandWhy(s *Session) string {
	hook, ok := claudeHookLookup(s.ID)
	switch {
	case !ok || !ValidAgentSessionID(hook.sessionID):
		return keptNoHook
	case !purgeQuiet(s):
		return keptRecent
	case !purgePromptOK(s):
		return keptPrompt
	case purgeAgentRuns(s):
		return keptAgentRuns
	}
	return purgeIdleWhy(s)
}

func purgeQuiet(s *Session) bool {
	last := s.LastOutput()
	return !last.IsZero() && purgeNow().Sub(last) >= purgeSweepQuiet
}

func purgePromptOK(s *Session) bool {
	tail, _ := s.Peek(claudeShellTailBytes)
	if idle, marked := shellMarksIdle(tail); marked {
		return idle
	}
	return !s.shellOnMark.Load()
}

func purgeIdleShell(s *Session) bool {
	return purgeIdleWhy(s) == ""
}

func purgeIdleWhy(s *Session) string {
	fg, known := purgeShellFg(s)
	switch {
	case !known:
		return keptFgUnknown
	case !fg:
		return keptFgJob
	}
	kids, ok := purgeShellKids(s)
	switch {
	case !ok:
		return keptKidsUnread
	case len(kids) != 0:
		return keptChild
	case !purgeOnlyShell(s):
		return keptScope
	}
	return ""
}
