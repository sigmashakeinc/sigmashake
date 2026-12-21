package terminal

import "strings"

var claudeCrossCLIProbe = defaultClaudeCrossCLIProbe

func defaultClaudeCrossCLIProbe(s *Session) string {
	s.liveAgentMu.Lock()
	pinned, id := s.liveAgentPinned, s.liveAgentCache
	s.liveAgentMu.Unlock()
	if pinned {
		return id
	}
	return detectCrossCLIAgent(s)
}

func (s *Session) CrossCLIFailoverRefused() bool {
	s.snapshotMu.Lock()
	refused := IsClaudeSession(s.Agent, "") || s.quotaFromClaude
	s.snapshotMu.Unlock()
	if refused {
		return true
	}
	return claudeCrossCLIProbe(s) == claudeAgentID
}

func (s *Session) stampQuotaSourceFromProbe() {
	s.snapshotMu.Lock()
	skip := s.Agent != "" || s.quotaFromClaude || s.quotaKind == QuotaNone
	s.snapshotMu.Unlock()
	if skip || claudeCrossCLIProbe(s) != claudeAgentID {
		return
	}
	s.snapshotMu.Lock()
	if s.quotaKind != QuotaNone {
		s.quotaFromClaude = true
	}
	s.snapshotMu.Unlock()
}

func (s *Session) clearQuotaLatchLocked() {
	s.quotaKind = QuotaNone
	s.quotaFromClaude = false
}

var claudeOnlyQuotaPhrases = []string{
	"claude usage limit reached",
	"you've hit your session limit",
	"you've hit your opus limit",
	"you've hit your sonnet limit",
	"you've hit your team's shared budget",
	"you've hit your channel's monthly spend limit",
	"you've hit your channel's monthly usage limit",
	"you've hit your org's monthly usage limit",
	"you're out of usage credits",
	"your org is out of usage",
	"your seat type doesn't include usage credits",
	"your usage allocation has been disabled by your admin",
	"server is temporarily limiting requests",
}

func claudeOnlyQuotaText(tail, chunk []byte) bool {
	joined := make([]byte, 0, len(tail)+len(chunk))
	joined = append(joined, tail...)
	joined = append(joined, chunk...)
	text := strings.ToLower(strings.ReplaceAll(string(joined), "’", "'"))
	for _, phrase := range claudeOnlyQuotaPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return strings.Contains(text, " requires usage credits") && modelCreditsPattern().MatchString(text)
}

var claudeCodePackageMarkers = []string{`@anthropic-ai/claude-code`, `@anthropic-ai\claude-code`, `@anthropic-ai+claude-code`}

var claudeBinShimMarkers = []string{`.bin/claude`, `.bin\claude`}

var winRunnerComms = map[string]bool{
	"node": true, "bun": true, "bunx": true,
	"pnpm": true, "pnpx": true, "npx": true,
	"deno": true,
}

var winRemoteRunnerComms = buildWinRemoteRunnerComms()

func buildWinRemoteRunnerComms() map[string]bool {
	out := map[string]bool{"wsl": true}
	for name := range remoteShellComms {
		out[name] = true
	}
	return out
}

var winProbeComms = buildWinProbeComms()

func buildWinProbeComms() map[string]bool {
	out := make(map[string]bool, len(winRunnerComms)+len(winRemoteRunnerComms)+1)
	for name := range winRunnerComms {
		out[name] = true
	}
	for name := range winRemoteRunnerComms {
		out[name] = true
	}
	if bin := claudeCommOnly[claudeAgentID]; bin != "" {
		out[bin] = true
	}
	return out
}

var winPackageToolComms = map[string]bool{
	"bun": true, "bunx": true, "pnpm": true, "pnpx": true, "npx": true,
}

func winArgIsClaudeBinShim(a string) bool {
	for _, m := range claudeBinShimMarkers {
		for rest := a; ; {
			i := strings.Index(rest, m)
			if i < 0 {
				break
			}
			rest = rest[i+len(m):]
			if rest == "" || rest[0] == '.' || rest[0] == '"' || rest[0] == '\'' {
				return true
			}
		}
	}
	return false
}

func winArgvRunsClaudeCode(argv []string) bool {
	for _, a := range argv {
		low := strings.ToLower(a)
		for _, m := range claudeCodePackageMarkers {
			if strings.Contains(low, m) {
				return true
			}
		}
		if winArgIsClaudeBinShim(low) {
			return true
		}
	}
	return false
}

func winArgvHasRelativeCliJS(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	for _, a := range argv[1:] {
		low := strings.ToLower(a)
		if strings.HasPrefix(low, "./") || strings.HasPrefix(low, `.\`) {
			low = low[2:]
		}
		if low == "cli.js" {
			return true
		}
	}
	return false
}

func winArgvRunsClaudeCommand(comm string, argv []string) bool {
	if winArgvRunsClaudeCode(argv) || winArgvHasRelativeCliJS(argv) {
		return true
	}
	if !winPackageToolComms[comm] || len(argv) < 2 {
		return false
	}
	for _, a := range argv[1:] {
		switch strings.ToLower(a) {
		case "claude", "claude.cmd", "claude.exe", "claude.ps1":
			return true
		}
	}
	return false
}

func winClaudeUnder(shell int, table map[int]winProc, argvOf func(int) ([]string, bool)) string {
	return winClaudeUnderImg(shell, table, argvOf, nil)
}

func winClaudeUnderImg(shell int, table map[int]winProc, argvOf func(int) ([]string, bool), imageOf func(int) (string, bool)) string {
	if shell <= 0 || len(table) == 0 {
		return ""
	}
	children, comm := winTreeAccessors(table)
	want := func(pid int) bool { return winProbeWants(comm(pid)) }
	pids, truncated := winSubtreePidsFunc(shell, children, want)
	if truncated {
		return claudeAgentID
	}
	var runners []int
	for _, pid := range pids {
		c := comm(pid)
		if winProcRefuses(pid, c, argvOf, imageOf) {
			return claudeAgentID
		}
		if winRunnerComms[c] {
			runners = append(runners, pid)
		}
	}
	if argvOf != nil && winRunnersMayRunClaude(runners, comm, argvOf) {
		return claudeAgentID
	}
	return ""
}

func winProcRefuses(pid int, c string, argvOf func(int) ([]string, bool), imageOf func(int) (string, bool)) bool {
	if _, isClaude := liveAgentMatchComm(c, claudeCommOnly); isClaude {
		return true
	}
	if winRemoteRunnerComms[c] || winIsDistroLauncher(c) {
		return true
	}
	return winRefusesByPathOrArgv(pid, c, argvOf, imageOf)
}

func winProbeWants(comm string) bool {
	return winProbeComms[comm] || winIsDistroLauncher(comm) || containerExecComms[comm] || attachClientRefusers[comm] != nil || comm == "bash"
}

func winRefusesByPathOrArgv(pid int, comm string, argvOf func(int) ([]string, bool), imageOf func(int) (string, bool)) bool {
	switch {
	case comm == "bash":
		if imageOf == nil {
			return false
		}
		path, ok := imageOf(pid)
		return !ok || winIsSystem32Bash(path)
	case containerExecComms[comm]:
		if argvOf == nil {
			return true
		}
		argv, ok := argvOf(pid)
		return !ok || argvIsInteractiveContainerCall(argv)
	case attachClientRefusers[comm] != nil:
		return attachCallRefuses(comm, pid, argvOf)
	}
	return false
}

func winRunnersMayRunClaude(runners []int, comm func(int) string, argvOf func(int) ([]string, bool)) bool {
	for _, pid := range runners {
		argv, ok := argvOf(pid)
		if !ok || winArgvRunsClaudeCommand(comm(pid), argv) {
			return true
		}
	}
	return false
}

func winSubtreePids(root int, children func(int) []int, comm func(int) string, names map[string]bool) (out []int, truncated bool) {
	return winSubtreePidsFunc(root, children, func(pid int) bool { return names[comm(pid)] })
}

func winSubtreePidsFunc(root int, children func(int) []int, want func(int) bool) (out []int, truncated bool) {
	w := &winWalk{queue: []winQueued{{pid: root}}, seen: map[int]bool{}}
	for visited := 0; len(w.queue) > 0 && visited < liveAgentMaxNodes; visited++ {
		w.step(children, want)
	}
	return w.out, w.truncated || w.queueHasUnseen()
}

type winQueued struct{ pid, depth int }

type winWalk struct {
	queue     []winQueued
	seen      map[int]bool
	out       []int
	truncated bool
}

func (w *winWalk) step(children func(int) []int, want func(int) bool) {
	cur := w.queue[0]
	w.queue = w.queue[1:]
	if w.seen[cur.pid] {
		return
	}
	w.seen[cur.pid] = true
	if want(cur.pid) {
		w.out = append(w.out, cur.pid)
	}
	kids := children(cur.pid)
	if cur.depth >= liveAgentMaxDepth {
		w.truncated = w.truncated || w.anyUnseen(kids)
		return
	}
	for _, c := range kids {
		w.queue = append(w.queue, winQueued{pid: c, depth: cur.depth + 1})
	}
}

func (w *winWalk) anyUnseen(pids []int) bool {
	for _, p := range pids {
		if !w.seen[p] {
			return true
		}
	}
	return false
}

func (w *winWalk) queueHasUnseen() bool {
	for _, q := range w.queue {
		if !w.seen[q.pid] {
			return true
		}
	}
	return false
}
