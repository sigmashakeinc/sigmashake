package procsweep

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type SweepResult struct {
	Killed  []int
	Skipped []int
}

var nsArgvRe = regexp.MustCompile(`--ns=([a-f0-9]{8,64})`)

func hasSsgIdentity(cmdline string) bool {
	normalized := strings.ReplaceAll(strings.ToLower(cmdline), `\`, "/")
	return strings.Contains(normalized, "/ssg") ||
		strings.Contains(normalized, " ssg ") ||
		ssgSuffixRe.MatchString(normalized) ||
		strings.Contains(normalized, "sigmashake-gov/src/cli.ts")
}

var ssgSuffixRe = regexp.MustCompile(`\bssg$`)

var servePortFlagRe = regexp.MustCompile(`(?:^|\s)--port(?:=|\s+)(\S+)`)

func servePortOf(cmdline string, defaultPort int) (port int, ok bool) {
	m := servePortFlagRe.FindStringSubmatch(cmdline)
	if m == nil {
		return defaultPort, true
	}
	port, err := strconv.Atoi(strings.Trim(m[1], `"'`))
	return port, err == nil && port > 0
}

var selfExePath = selfExeImpl

func selfExeImpl() string {
	exe, _ := os.Executable()
	return exe
}

func isWorker(cmdline string) bool {
	return strings.Contains(cmdline, "--ffi-worker") ||
		strings.Contains(cmdline, "audit-worker") ||
		strings.Contains(cmdline, "ssg-eval-server")
}

func matchesSsgDaemon(cmdline string) bool {
	if isWorker(cmdline) || strings.Contains(cmdline, "--lsp") {
		return false
	}
	if !strings.Contains(cmdline, "daemon") {
		return false
	}
	return hasSsgIdentity(cmdline)
}

var serveServiceTokenRe = regexp.MustCompile(`(^|[\s"'])serve-service($|[\s"'])`)

func isServeServiceCmdline(cmdline string) bool {
	return serveServiceTokenRe.MatchString(cmdline)
}

func isServeWrapper(cmdline string) bool {
	return isServeServiceCmdline(cmdline) && strings.Contains(cmdline, "supervise")
}

var argvTokenRe = regexp.MustCompile(`(?:[^\s"']+|"[^"]*"|'[^']*')+`)

var argvQuoteRe = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)

func splitArgv(cmdline string) []string {
	raw := argvTokenRe.FindAllString(cmdline, -1)
	for i, tok := range raw {
		raw[i] = argvQuoteRe.ReplaceAllString(tok, "$1$2")
	}
	return raw
}

func normArgPath(tok string) string {
	return strings.ReplaceAll(strings.ToLower(tok), `\`, "/")
}

func argBase(tok string) string {
	n := normArgPath(tok)
	if i := strings.LastIndex(n, "/"); i >= 0 {
		return n[i+1:]
	}
	return n
}

var ssgBinaryBaseRe = regexp.MustCompile(`^ssg(-go(-console)?|-(linux|darwin|win32|windows)-[a-z0-9]+)?(\.exe)?$`)

var desktopBundledSsgRe = regexp.MustCompile(`^(?:/users/[^/]+)?/applications/sigmashake[^/]*\.app/contents/(?:[^/]+/)*ssg(?:-go)?`)

func splitServeArgv(cmdline string) []string {
	norm := normArgPath(cmdline)
	if len(norm) != len(cmdline) {
		return splitArgv(cmdline)
	}
	prefix := ""
	if exe := normArgPath(selfExePath()); exe != "" && strings.HasPrefix(norm, exe+" ") {
		prefix = exe
	} else if m := desktopBundledSsgRe.FindString(norm); m != "" && (len(norm) == len(m) || norm[len(m)] == ' ') {
		prefix = m
	}
	if prefix == "" || !strings.Contains(prefix, " ") {
		return splitArgv(cmdline)
	}
	return append([]string{cmdline[:len(prefix)]}, splitArgv(cmdline[len(prefix):])...)
}

var interpreterValueFlags = map[string]bool{
	"--preload": true, "-r": true, "--require": true,
	"--inspect-port": true, "--env-file": true, "--cwd": true,
}

func isGovCliScript(script string) bool {
	return strings.HasSuffix(script, "/sigmashake-gov/src/cli.ts") ||
		script == "sigmashake-gov/src/cli.ts" ||
		script == "./sigmashake-gov/src/cli.ts"
}

var ssgLauncherBaseRe = regexp.MustCompile(`^ssg(\.cjs|\.mjs|\.js)?$`)

func isInterpreterBase(base string) bool {
	switch base {
	case "bun", "bun.exe", "node", "node.exe":
		return true
	}
	return false
}

func hasSsgArgvIdentity(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	arg0 := normArgPath(argv[0])
	base := argBase(argv[0])
	if ssgBinaryBaseRe.MatchString(base) {
		return true
	}
	if !isInterpreterBase(base) {
		exe := normArgPath(selfExePath())
		return exe != "" && arg0 == exe
	}
	for i := 1; i < len(argv); i++ {
		tok := argv[i]
		if strings.HasPrefix(tok, "-") {
			if interpreterValueFlags[tok] {
				i++
			}
			continue
		}
		if tok == "run" {
			continue
		}
		return isGovCliScript(normArgPath(tok)) ||
			ssgLauncherBaseRe.MatchString(argBase(tok))
	}
	return false
}

func hasArgvToken(argv []string, want string) bool {
	for _, tok := range argv[1:] {
		if tok == want {
			return true
		}
	}
	return false
}

func matchesSsgServe(cmdline string) bool {
	if isWorker(cmdline) || strings.Contains(cmdline, "--lsp") {
		return false
	}
	if isServeServiceCmdline(cmdline) {
		return false
	}
	argv := splitServeArgv(cmdline)
	if !hasSsgArgvIdentity(argv) {
		return false
	}
	return hasArgvToken(argv, "serve")
}

func matchesSsgServeOrWrapper(cmdline string) bool {
	if isWorker(cmdline) || strings.Contains(cmdline, "--lsp") {
		return false
	}
	if isServeWrapper(cmdline) {
		return hasSsgArgvIdentity(splitServeArgv(cmdline))
	}
	return matchesSsgServe(cmdline)
}

func matchesOrphanWorker(cmdline string) bool {
	if !isWorker(cmdline) {
		return false
	}
	return strings.Contains(cmdline, "/ssg") ||
		strings.Contains(cmdline, " ssg ") ||
		strings.Contains(cmdline, "ssg")
}

type ReapDaemonOptions struct {
	WorkspaceNS  string
	WorkspaceCwd string
	DataHome     string
	Logger       Logger
}

func IsWorkspaceDaemonPID(pid int, workspaceNS, workspaceCwd string) bool {
	return IsWorkspaceDaemonPIDWithExecutable(pid, workspaceNS, workspaceCwd, "")
}

func IsWorkspaceDaemonPIDWithExecutable(pid int, workspaceNS, workspaceCwd, executable string) bool {
	if pid <= 1 {
		return false
	}
	selfDev := selfDevFn()
	for _, proc := range FindMatchingProcesses(matchesSsgDaemon) {
		if proc.PID != pid || isDevClassCmdline(proc.Cmdline) != selfDev {
			continue
		}
		if executable != "" {
			normalizedCommand := strings.ReplaceAll(strings.ToLower(proc.Cmdline), `\`, "/")
			normalizedExecutable := strings.ReplaceAll(strings.ToLower(executable), `\`, "/")
			parts := strings.Split(normalizedExecutable, "/")
			base := parts[len(parts)-1]
			if !strings.Contains(normalizedCommand, normalizedExecutable) && !strings.Contains(normalizedCommand, base) {
				continue
			}
		}
		if match := nsArgvRe.FindStringSubmatch(proc.Cmdline); match != nil {
			return match[1] == workspaceNS
		}
		return cwdInWorkspace(proc, workspaceCwd)
	}
	return false
}

func ReapStaleSiblingDaemons(opts ReapDaemonOptions) SweepResult {
	ancestors := ancestorsOf(getpid())
	candidates := FindMatchingProcesses(matchesSsgDaemon)
	selfDev := selfDevFn()
	res := SweepResult{Killed: []int{}, Skipped: []int{}}
	for _, p := range candidates {
		if daemonSweepSkips(p, ancestors, selfDev, opts) {
			res.Skipped = append(res.Skipped, p.PID)
			continue
		}
		res.Killed = append(res.Killed, p.PID)
	}
	if opts.Logger != nil && len(res.Killed) > 0 {
		opts.Logger.Info(fmt.Sprintf("[daemon] refusing PID-only reap for candidate(s): %s", joinInts(res.Killed)))
	}
	return res
}

func daemonSweepSkips(p ProcInfo, ancestors map[int]bool, selfDev bool, opts ReapDaemonOptions) bool {
	if ancestors[p.PID] {
		return true
	}
	if isDevClassCmdline(p.Cmdline) != selfDev {
		return true
	}
	if !daemonInWorkspace(p, opts) {
		return true
	}
	if opts.DataHome != "" {
		if home := dataHomeOf(p.PID); home != "" && filepath.Clean(home) != filepath.Clean(opts.DataHome) {
			return true
		}
	}
	return false
}

func daemonInWorkspace(p ProcInfo, opts ReapDaemonOptions) bool {
	if m := nsArgvRe.FindStringSubmatch(p.Cmdline); m != nil {
		return m[1] == opts.WorkspaceNS
	}
	return cwdInWorkspace(p, opts.WorkspaceCwd)
}

func ReapStaleSiblingServes(logger Logger, port, defaultPort int) SweepResult {
	ancestors := ancestorsOf(getpid())
	candidates := FindMatchingProcesses(matchesSsgServeOrWrapper)
	sc := serveSweepScope{
		ancestors: ancestors, selfDev: selfDevFn(), selfHome: filepath.Clean(config.Dir()),
		port: port, defaultPort: defaultPort,
	}
	res := SweepResult{Killed: []int{}, Skipped: []int{}}
	decide := func(p ProcInfo, verdict, why string) {
		if logger == nil {
			return
		}
		logger.Info(fmt.Sprintf("[serve] reap decision pid=%d ppid=%d: %s (%s)", p.PID, p.PPID, verdict, why))
	}
	for _, p := range candidates {
		if why, skip := sc.skipReason(p); skip {
			res.Skipped = append(res.Skipped, p.PID)
			decide(p, "skip", why)
			continue
		}
		res.Killed = append(res.Killed, p.PID)
		decide(p, "reap candidate", "same-class sibling serve outside the systemd unit")
	}
	logServeCandidates(logger, res.Killed)
	TerminateProcesses(res.Killed, TerminateOptions{})
	return res
}

type serveSweepScope struct {
	ancestors   map[int]bool
	selfDev     bool
	selfHome    string
	port        int
	defaultPort int
}

func (sc serveSweepScope) skipReason(p ProcInfo) (string, bool) {
	if why, skip := sc.skipByIdentity(p); skip {
		return why, true
	}
	return sc.skipByOwner(p)
}

func (sc serveSweepScope) skipByIdentity(p ProcInfo) (string, bool) {
	if p.PID == 1 || sc.ancestors[p.PID] {
		return "pid 1, self or ancestor", true
	}
	if isDevClassCmdline(p.Cmdline) != sc.selfDev {
		return "other runtime class", true
	}
	if pp, ok := servePortOf(p.Cmdline, sc.defaultPort); !ok || pp != sc.port {
		return "other dashboard port", true
	}
	return "", false
}

func (sc serveSweepScope) skipByOwner(p ProcInfo) (string, bool) {
	if isServeWrapper(p.Cmdline) && servePidRecord() != p.PID {
		return "serve-service standby wrapper (not the recorded serve)", true
	}
	if protected, why := serveUnitProtected(p.PID); protected {
		return why, true
	}
	if home := dataHomeOf(p.PID); home == "" || filepath.Clean(home) != sc.selfHome {
		return "other data home", true
	}
	return "", false
}

func logServeCandidates(logger Logger, found []int) {
	if logger == nil || len(found) == 0 {
		return
	}
	logger.Info(fmt.Sprintf("[serve] found %d sibling serve(s), none signalled (PID-only termination is disabled): %s", len(found), joinInts(found)))
}

type ReapOrphanOptions struct {
	WorkspaceCwd string
	Logger       Logger
}

func ReapOrphanWorkers(opts ReapOrphanOptions) SweepResult {
	ancestors := ancestorsOf(getpid())
	candidates := FindMatchingProcesses(matchesOrphanWorker)
	res := SweepResult{Killed: []int{}, Skipped: []int{}}
	for _, p := range candidates {
		if ancestors[p.PID] {
			res.Skipped = append(res.Skipped, p.PID)
			continue
		}
		parentGone := p.PPID == 1 || (p.PPID > 1 && !processAlive(p.PPID))
		if !parentGone {
			res.Skipped = append(res.Skipped, p.PID)
			continue
		}
		if opts.WorkspaceCwd != "" && p.Cwd != "" && !cwdMatchesWorkspace(p.Cwd, opts.WorkspaceCwd) {
			res.Skipped = append(res.Skipped, p.PID)
			continue
		}
		res.Killed = append(res.Killed, p.PID)
	}
	logKilled(opts.Logger, "reap", "orphan worker", res.Killed)
	TerminateProcesses(res.Killed, TerminateOptions{Grace: 1500 * time.Millisecond})
	return res
}

func cwdInWorkspace(p ProcInfo, workspaceCwd string) bool {
	if workspaceCwd == "" {
		return false
	}
	cwd := processCwd(p)
	return cwd != "" && cwdMatchesWorkspace(cwd, workspaceCwd)
}

func cwdMatchesWorkspace(procCwd, workspaceCwd string) bool {
	if strings.HasSuffix(procCwd, " (deleted)") {
		return false
	}
	if procCwd == workspaceCwd {
		return true
	}
	return strings.HasPrefix(procCwd, workspaceCwd+"/")
}

func logKilled(logger Logger, tag, what string, killed []int) {
	if logger == nil || len(killed) == 0 {
		return
	}
	logger.Info(fmt.Sprintf("[%s] reaping %d %s(s): %s", tag, len(killed), what, joinInts(killed)))
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%d", x)
	}
	return strings.Join(parts, ", ")
}
