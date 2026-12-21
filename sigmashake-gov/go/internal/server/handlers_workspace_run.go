package server

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/pathfix"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var randRead = rand.Read

const wsrunMaxJobs = 4

const wsrunMaxGatedJobs = 4
const wsrunReplayBufCap = 2000

const wsrunGateTimeoutExitCode = 75

const wsrunGateHeadBytes = 64 * 1024

func wsrunGateNeverRan(heavyGate string, code int, outputHead string) (bool, string) {
	if heavyGate == "" {
		return false, ""
	}
	if code == wsrunGateTimeoutExitCode {
		return true, "refused: timeout waiting for build-gate"
	}
	if !wsrunGateKillCode(code) {
		return false, ""
	}
	waiting, acquired := wsrunGateQueueState(outputHead)
	if waiting && !acquired {
		return true, "refused: cancelled while queued for build-gate (not run)"
	}
	return false, ""
}

func wsrunGateKillCode(code int) bool {
	switch code {
	case -1, 130, 137, 143:
		return true
	}
	return false
}

func wsrunGateQueueState(outputHead string) (waiting, acquired bool) {
	for _, line := range strings.Split(outputHead, "\n") {
		if strings.Contains(line, "waiting for a '") && strings.Contains(line, "slot") {
			waiting = true
		}
		if i := strings.Index(line, "slot "); i >= 0 && strings.Contains(line[i:], " acquired") {
			acquired = true
		}
	}
	return waiting, acquired
}

func wsrunJobOutputHead(j *wsrunJob) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	var b strings.Builder
	for _, ev := range j.buffer {
		if b.Len() >= wsrunGateHeadBytes {
			break
		}
		b.WriteString(ev.Line)
		b.WriteByte('\n')
	}
	return b.String()
}

const wsrunCancelKillGrace = 3 * time.Second

const wsrunShutdownKillGrace = 5 * time.Second
const wsrunShutdownPollInterval = 50 * time.Millisecond

const wsrunShutdownReapGrace = 2 * time.Second

type wsrunEvent struct {
	Line     string `json:"line"`
	Done     bool   `json:"done"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

type wsrunSubscriber struct {
	ch chan wsrunEvent
}

type wsrunJob struct {
	id              string
	slug            string
	script          string
	dir             string
	heavyGate       string
	buffer          []wsrunEvent
	cmd             *exec.Cmd
	subscribers     map[*wsrunSubscriber]struct{}
	exitCode        *int
	startedAt       int64
	parser          *TlibParser
	mu              sync.Mutex
	done            bool
	queuedAnnounced bool
	durable         bool
}

var (
	wsrunMu   sync.Mutex
	wsrunJobs = make(map[string]*wsrunJob)
)

func wsrunActiveJobCount() int {
	wsrunMu.Lock()
	defer wsrunMu.Unlock()
	n := 0
	for _, j := range wsrunJobs {
		j.mu.Lock()
		if !j.done {
			n++
		}
		j.mu.Unlock()
	}
	return n
}

var wsrunReserved = make(map[string]int)

func wsrunGateLimit(heavyGate string) int {
	if heavyGate != "" {
		return wsrunMaxGatedJobs
	}
	return wsrunMaxJobs
}

func wsrunCountLocked(heavyGate string) int {
	n := wsrunReserved[heavyGate]
	for _, j := range wsrunJobs {
		j.mu.Lock()
		if !j.done && j.heavyGate == heavyGate {
			n++
		}
		j.mu.Unlock()
	}
	return n
}

func wsrunJobCapReached(heavyGate string) (limit int, reached bool) {
	limit = wsrunGateLimit(heavyGate)
	wsrunMu.Lock()
	defer wsrunMu.Unlock()
	return limit, wsrunCountLocked(heavyGate) >= limit
}

func wsrunReserveSlot(heavyGate string) (limit int, ok bool) {
	limit = wsrunGateLimit(heavyGate)
	wsrunMu.Lock()
	defer wsrunMu.Unlock()
	if wsrunCountLocked(heavyGate) >= limit {
		return limit, false
	}
	wsrunReserved[heavyGate]++
	return limit, true
}

func wsrunReleaseSlotLocked(heavyGate string) {
	if wsrunReserved[heavyGate] <= 0 {
		fmt.Fprintf(os.Stderr, "ssg: workspace run: slot release without a reserve (gate %q)\n", heavyGate)
		delete(wsrunReserved, heavyGate)
		return
	}
	wsrunReserved[heavyGate]--
	if wsrunReserved[heavyGate] == 0 {
		delete(wsrunReserved, heavyGate)
	}
}

func wsrunReleaseSlot(heavyGate string) {
	wsrunMu.Lock()
	wsrunReleaseSlotLocked(heavyGate)
	wsrunMu.Unlock()
}

func wsrunRegisterJob(job *wsrunJob) {
	wsrunMu.Lock()
	wsrunJobs[job.id] = job
	wsrunReleaseSlotLocked(job.heavyGate)
	wsrunMu.Unlock()
}

type WsrunActiveJobInfo struct {
	JobID     string `json:"jobId"`
	Script    string `json:"script"`
	StartedAt int64  `json:"startedAt"`
	Done      bool   `json:"done"`
	ExitCode  *int   `json:"exitCode"`
}

func wsrunActiveJobsForSlug(slug string) []WsrunActiveJobInfo {
	wsrunMu.Lock()
	defer wsrunMu.Unlock()
	out := []WsrunActiveJobInfo{}
	for _, j := range wsrunJobs {
		j.mu.Lock()
		if j.slug == slug {
			info := WsrunActiveJobInfo{
				JobID:     j.id,
				Script:    j.script,
				StartedAt: j.startedAt,
				Done:      j.done,
				ExitCode:  j.exitCode,
			}
			out = append(out, info)
		}
		j.mu.Unlock()
	}
	return out
}

func wsrunPublish(j *wsrunJob, ev wsrunEvent) {
	j.mu.Lock()
	if ev.Line != "" {
		TlibFeedParser(j.parser, ev.Line)
	}
	j.buffer = append(j.buffer, ev)
	if len(j.buffer) > wsrunReplayBufCap {
		j.buffer = j.buffer[1:]
	}
	subs := make([]*wsrunSubscriber, 0, len(j.subscribers))
	for s := range j.subscribers {
		subs = append(subs, s)
	}
	j.mu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- ev:
		default:
		}
	}
}

var wsrunHeavyTokens = map[string]bool{
	"test":       true,
	"tests":      true,
	"e2e":        true,
	"build":      true,
	"rebuild":    true,
	"compile":    true,
	"coverage":   true,
	"cover":      true,
	"bench":      true,
	"vitest":     true,
	"jest":       true,
	"cypress":    true,
	"playwright": true,
	"cargo":      true,
	"vet":        true,
	"make":       true,
}

var wsrunTestGateTokens = map[string]bool{
	"test":       true,
	"tests":      true,
	"e2e":        true,
	"vitest":     true,
	"jest":       true,
	"cypress":    true,
	"playwright": true,
}

var wsrunCoverageTokens = map[string]bool{
	"coverage": true,
	"cover":    true,
}

var wsrunScriptTokenRe = lazyRe(`[:._\-/]+`)

func wsrunTokenizeScriptName(script string) []string {
	parts := wsrunScriptTokenRe().Split(strings.ToLower(script), -1)
	tokens := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			tokens = append(tokens, p)
		}
	}
	return tokens
}

func wsrunGateNameForScript(script string) string {
	tokens := wsrunTokenizeScriptName(script)
	heavy := false
	hasCoverage := false
	hasTestGate := false
	for _, t := range tokens {
		if wsrunHeavyTokens[t] {
			heavy = true
		}
		if wsrunCoverageTokens[t] {
			hasCoverage = true
		}
		if wsrunTestGateTokens[t] {
			hasTestGate = true
		}
	}
	if !heavy {
		return ""
	}
	if hasCoverage {
		return "build"
	}
	if hasTestGate {
		return "test"
	}
	return "build"
}

const wsrunMaxScriptResolveDepth = 3

var wsrunSubscriptRunRe = lazyRe(`\b(?:bun|npm|pnpm)\s+run\s+([a-zA-Z0-9_:-]+)`)

type wsrunResolvedScriptCommand struct {
	Text string
	OK   bool
}

func wsrunResolveScriptCommand(projectDir, script string) wsrunResolvedScriptCommand {
	raw, err := os.ReadFile(filepath.Join(projectDir, "package.json"))
	if err != nil {
		return wsrunResolvedScriptCommand{OK: false}
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return wsrunResolvedScriptCommand{OK: false}
	}

	ok := true
	var expand func(name string, depth int, ancestors []string) string
	expand = func(name string, depth int, ancestors []string) string {
		if depth > wsrunMaxScriptResolveDepth {
			ok = false
			return ""
		}
		for _, a := range ancestors {
			if a == name {
				ok = false
				return ""
			}
		}
		cmd, found := pkg.Scripts[name]
		if !found {
			ok = false
			return ""
		}
		nextAncestors := append(append([]string{}, ancestors...), name)
		result := cmd
		for _, m := range wsrunSubscriptRunRe().FindAllStringSubmatch(cmd, -1) {
			sub := m[1]
			result += " " + expand(sub, depth+1, nextAncestors)
		}
		return result
	}

	text := expand(script, 0, nil)
	return wsrunResolvedScriptCommand{Text: text, OK: ok}
}

var wsrunLongRunningNameTokens = map[string]bool{
	"dev":     true,
	"serve":   true,
	"start":   true,
	"watch":   true,
	"preview": true,
}

func wsrunIsLongRunningScriptName(script string) bool {
	for _, t := range wsrunTokenizeScriptName(script) {
		if wsrunLongRunningNameTokens[t] {
			return true
		}
	}
	return false
}

var wsrunNegatedWatchValues = map[string]bool{
	"false": true,
	"0":     true,
	"no":    true,
}

func wsrunHasActiveWatchFlag(resolvedText string) bool {
	tokens := strings.Fields(resolvedText)
	for i, tok := range tokens {
		flag := tok
		var inlineValue string
		hasInline := false
		if eqIdx := strings.Index(tok, "="); eqIdx != -1 {
			flag = tok[:eqIdx]
			inlineValue = tok[eqIdx+1:]
			hasInline = true
		}
		if flag != "--watch" && flag != "-w" {
			continue
		}
		var value string
		hasValue := false
		if hasInline {
			value = inlineValue
			hasValue = true
		} else if i+1 < len(tokens) {
			value = tokens[i+1]
			hasValue = true
		}
		if hasValue && wsrunNegatedWatchValues[strings.ToLower(value)] {
			continue
		}
		return true
	}
	return false
}

func wsrunIsLongRunningCommand(script, resolvedText string) bool {
	return wsrunIsLongRunningScriptName(script) || wsrunHasActiveWatchFlag(resolvedText)
}

var wsrunTestToolPhrases = []string{"bun test", "go test", "vitest", "jest", "playwright", "cypress"}

var wsrunCommandCoverageRe = lazyRe(`(?i)coverage`)

func wsrunGateNameFromResolvedCommand(script string, resolved wsrunResolvedScriptCommand) string {
	nameHasCoverage := false
	for _, t := range wsrunTokenizeScriptName(script) {
		if wsrunCoverageTokens[t] {
			nameHasCoverage = true
			break
		}
	}
	textHasCoverage := resolved.OK && wsrunCommandCoverageRe().MatchString(resolved.Text)
	if nameHasCoverage || textHasCoverage {
		return "build"
	}

	if resolved.OK {
		lower := strings.ToLower(resolved.Text)
		for _, phrase := range wsrunTestToolPhrases {
			if strings.Contains(lower, phrase) {
				return "test"
			}
		}
	}

	if wsrunGateNameForScript(script) == "test" {
		return "test"
	}
	return "build"
}

func wsrunDecideRunGate(projectDir, script string) string {
	resolved := wsrunResolveScriptCommand(projectDir, script)
	if wsrunIsLongRunningCommand(script, resolved.Text) {
		return ""
	}
	return wsrunGateNameFromResolvedCommand(script, resolved)
}

var wsrunGateWaitRe = lazyRe(`waiting for a '([^']+)' slot`)

const wsrunHeavyGateTimeoutDefault = 43200

func wsrunHeavyGateTimeoutSeconds(environ []string) int {
	out := wsrunHeavyGateTimeoutDefault
	const key = "BUILD_GATE_TIMEOUT="
	for _, e := range environ {
		if !strings.HasPrefix(e, key) {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(e[len(key):])); err == nil && n > out {
			out = n
		}
	}
	return out
}

type wsrunHeavyGatePlan struct {
	Argv []string
	Env  []string
}

func wsrunResolveHeavyGatePlan(root, slug, script, gateName string) (wsrunHeavyGatePlan, bool, string) {
	gateScript := filepath.Join(root, "scripts", "build-gate.sh")
	if fi, err := os.Stat(gateScript); err != nil || fi.IsDir() {
		return wsrunHeavyGatePlan{}, false, fmt.Sprintf("build-gate script not found: %s", gateScript)
	}
	absBash, err := exec.LookPath("bash")
	if err != nil || absBash == "" {
		return wsrunHeavyGatePlan{}, false, "bash not found on PATH — refusing ungated heavy spawn"
	}
	absBun := workspaceBunExecutable()
	if filepath.IsAbs(absBun) {
		if !wsrunIsExecutableRegularFile(absBun) {
			return wsrunHeavyGatePlan{}, false, "bun executable not found — refusing ungated heavy spawn"
		}
	} else {
		looked, lookErr := exec.LookPath(absBun)
		if lookErr != nil || looked == "" {
			return wsrunHeavyGatePlan{}, false, "bun executable not found — refusing ungated heavy spawn"
		}
		absBun = looked
	}
	base := pathfix.ChildEnvWithBunDir(absBun)
	env := append(base,
		"BUILD_GATE_NAME="+gateName,
		"BUILD_GATE_LABEL=workspace-run:"+slug+":"+script,
		"BUILD_GATE_TIMEOUT="+strconv.Itoa(wsrunHeavyGateTimeoutSeconds(base)),
	)
	return wsrunHeavyGatePlan{
		Argv: []string{absBash, gateScript, absBun, "run", script},
		Env:  env,
	}, true, ""
}

func wsrunIsExecutableRegularFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".exe", ".com", ".bat", ".cmd":
			return true
		default:
			return false
		}
	}
	return fi.Mode().Perm()&0o111 != 0
}

var wsrunScriptRe = lazyRe(`^[a-zA-Z0-9_:-]+$`)

var wsrunLiveStreamMutatorPrefixes = []string{
	"audio-tracks:",
	"desktop-guard:",
	"goxlr:",
	"goxlrd:",
	"mic:",
	"mic-dedupe:",
	"obs-audio:",
	"obs-mic:",
	"screen:",
}

var wsrunLiveStreamMutatorExact = map[string]struct{}{
	"goxlrd":         {},
	"recover":        {},
	"unfreeze-nudge": {},
	"unfreeze-watch": {},
}

func wsrunScriptIsLiveStreamMutator(script string) bool {
	low := strings.ToLower(strings.TrimSpace(script))
	if low == "test" || strings.HasPrefix(low, "test:") {
		return false
	}
	if _, ok := wsrunLiveStreamMutatorExact[low]; ok {
		return true
	}
	for _, prefix := range wsrunLiveStreamMutatorPrefixes {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func wsrunScriptIsAllowed(root, slug, script string) bool {
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		return false
	}
	if !wsrunScriptRe().MatchString(script) {
		return false
	}
	if wsrunScriptIsLiveStreamMutator(script) {
		return false
	}
	projResolved, rootResolved, ok := wsrunResolveProjectUnderRoot(root, slug)
	if !ok {
		return false
	}
	if !wsrunRealPathContained(projResolved, rootResolved) {
		return false
	}
	return wsrunPackageHasScript(projResolved, script)
}

func wsrunResolveProjectUnderRoot(root, slug string) (projResolved, rootResolved string, ok bool) {
	projectDir := filepath.Join(root, slug)
	rootResolved, err := filepath.Abs(root)
	if err != nil {
		return "", "", false
	}
	projResolved, err = filepath.Abs(projectDir)
	if err != nil {
		return "", "", false
	}
	rootWithSep := rootResolved + string(os.PathSeparator)
	if !strings.HasPrefix(projResolved+string(os.PathSeparator), rootWithSep) {
		return "", "", false
	}
	return projResolved, rootResolved, true
}

func wsrunRealPathContained(projResolved, rootResolved string) bool {
	realProj, err := filepath.EvalSymlinks(projResolved)
	if err != nil {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(rootResolved)
	if err != nil {
		return false
	}
	return strings.HasPrefix(realProj+string(os.PathSeparator), realRoot+string(os.PathSeparator))
}

func wsrunPackageHasScript(projResolved, script string) bool {
	pkgPath := filepath.Join(projResolved, "package.json")
	if _, err := os.Stat(pkgPath); err != nil {
		return false
	}
	raw, err := os.ReadFile(pkgPath)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return false
	}
	_, ok := pkg.Scripts[script]
	return ok
}

func wsrunReadPackageScriptNames(projectDir string) []string {
	raw, err := os.ReadFile(filepath.Join(projectDir, "package.json"))
	if err != nil {
		return nil
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return nil
	}
	keys := make([]string, 0, len(pkg.Scripts))
	for k := range pkg.Scripts {
		if strings.HasPrefix(k, "//") {
			continue
		}
		keys = append(keys, k)
	}
	return keys
}

func wsrunWriteTestSentinels(projectDir, script string, ok bool, exercisedKinds []TlibTestKindId) {
	wsrunWriteTestSentinelsAt(projectDir, script, ok, exercisedKinds, time.Time{})
}

func wsrunFirstTime(ts []time.Time) time.Time {
	if len(ts) == 0 {
		return time.Time{}
	}
	return ts[0]
}

func wsrunStampMillis(endTime time.Time) int64 {
	if endTime.IsZero() {
		return time.Now().UnixMilli()
	}
	return endTime.UnixMilli()
}

func wsrunWriteLeaf(projectDir, name string, data []byte, endTime time.Time) bool {
	root, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return false
	}
	if err = safeWriteUnderRoot(root, name, data, 0o644); err != nil {
		wsrunWarnLeaf("write", name, err)
		return false
	}
	if endTime.IsZero() {
		return true
	}
	if err = safeChtimesUnderRoot(root, name, endTime, endTime); err != nil {
		wsrunWarnLeaf("chtimes", name, err)
	}
	return true
}

func wsrunWarnLeaf(op, name string, err error) {
	if errors.Is(err, errSafeSymlink) {
		log.Printf("[workspace/run] WARNING: %s of %s refused: the path contains a symbolic link", op, name)
	}
}

func wsrunCreditsAggregate(kind TlibTestKindId) bool {
	for _, k := range TlibKindsCoveredByBroadTest(nil) {
		if k == kind {
			return true
		}
	}
	return false
}

func wsrunWriteTestSentinelsAt(projectDir, script string, ok bool, exercisedKinds []TlibTestKindId, endTime time.Time) {
	wsrunWriteTestSentinelsEarned(projectDir, script, ok, exercisedKinds, endTime, nil)
}

type wsrunEarned map[TlibTestKindId]bool

func wsrunWriteTestSentinelsEarned(projectDir, script string, ok bool, exercisedKinds []TlibTestKindId, endTime time.Time, earned wsrunEarned) {
	kind := TlibTestKindFromScript(script)
	if kind == "" {
		return
	}
	body := "ok\n"
	if !ok {
		body = "fail\n"
	}
	write := func(name string, body string) {
		wsrunWriteLeaf(projectDir, name, []byte(body), endTime)
	}
	if wsrunCreditsAggregate(kind) {
		write(".last-test-result", body)
	}
	var kinds []TlibTestKindId
	if len(exercisedKinds) > 0 {
		kinds = exercisedKinds
	} else if script == "test" {
		kinds = TlibKindsCoveredByBroadTest(wsrunReadPackageScriptNames(projectDir))
	} else {
		kinds = []TlibTestKindId{kind}
	}
	for _, k := range kinds {
		kindBody := body
		if earned[k] {
			kindBody = "ok\n"
		}
		write(TlibSentinelFilenameForKind(k), kindBody)
	}
}

func wsrunRecomputeKindSummary(cases []TlibTestCaseResult, base TlibTestRunSummary) TlibTestRunSummary {
	var passed, failed, skipped, todo int
	files := map[string]bool{}
	for _, c := range cases {
		if c.File != nil && *c.File != "" {
			files[*c.File] = true
		}
		switch c.Status {
		case TlibStatusPassed:
			passed++
		case TlibStatusFailed:
			failed++
		case TlibStatusSkipped:
			skipped++
		case TlibStatusTodo:
			todo++
		}
	}
	var fc *int
	if len(files) > 0 {
		n := len(files)
		fc = &n
	}
	return TlibTestRunSummary{
		Total:      len(cases),
		Passed:     passed,
		Failed:     failed,
		Skipped:    skipped,
		Todo:       todo,
		DurationMs: base.DurationMs,
		FileCount:  fc,
	}
}

func wsrunWriteTestReport(projectDir, slug, script string, parser *TlibParser, exitCode int, runEnd ...time.Time) []TlibTestKindId {
	kinds, _ := wsrunWriteTestReportEarned(projectDir, slug, script, parser, exitCode, wsrunFirstTime(runEnd))
	return kinds
}

func wsrunWriteTestReportEarned(projectDir, slug, script string, parser *TlibParser, exitCode int, endTime time.Time) ([]TlibTestKindId, wsrunEarned) {
	kind := TlibTestKindFromScript(script)
	if kind == "" {
		return nil, nil
	}
	parsed := TlibFinishParser(parser)
	broad := script == "test"
	candidateKinds := wsrunCandidateKinds(projectDir, kind, broad)
	rc := &wsrunReportCtx{
		projectDir:  projectDir,
		slug:        slug,
		script:      script,
		kind:        kind,
		parsed:      parsed,
		exitCode:    exitCode,
		endTime:     endTime,
		generatedAt: wsrunStampMillis(endTime),
		ok:          exitCode == 0,
		broad:       broad,
	}

	rc.orphans = wsrunOrphanCases(parsed, broad)
	rc.flatLayout = broad && len(parsed.Cases) > 0 && len(rc.orphans) == len(parsed.Cases)

	var exercisedKinds, cleanKinds []TlibTestKindId
	attributedFailed := map[string]bool{}
	for _, k := range candidateKinds {
		kindCases := rc.casesForKind(k)
		if broad && len(kindCases) == 0 {
			continue
		}
		if rc.writeKindReport(k, kindCases, attributedFailed) {
			cleanKinds = append(cleanKinds, k)
		}
		exercisedKinds = append(exercisedKinds, k)
	}
	earned := rc.earnedKinds(cleanKinds, len(attributedFailed))
	wsrunScrubTestResults(projectDir)
	return exercisedKinds, earned
}

func wsrunCandidateKinds(projectDir string, kind TlibTestKindId, broad bool) []TlibTestKindId {
	if broad {
		return TlibKindsCoveredByBroadTest(wsrunReadPackageScriptNames(projectDir))
	}
	return []TlibTestKindId{kind}
}

func (rc *wsrunReportCtx) earnedKinds(cleanKinds []TlibTestKindId, attributedFailed int) wsrunEarned {
	earned := wsrunEarned{}
	if rc.broad && !rc.ok && wsrunFailureAttributed(rc.parsed, attributedFailed) {
		for _, k := range cleanKinds {
			earned[k] = true
		}
	}
	return earned
}

type wsrunReportCtx struct {
	projectDir, slug, script string
	kind                     TlibTestKindId
	parsed                   TlibParsedTestOutput
	exitCode                 int
	endTime                  time.Time
	generatedAt              int64
	ok, broad, flatLayout    bool
	orphans                  []TlibTestCaseResult
}

func wsrunOrphanCases(parsed TlibParsedTestOutput, broad bool) []TlibTestCaseResult {
	var orphans []TlibTestCaseResult
	if !broad {
		return orphans
	}
	for _, c := range parsed.Cases {
		file := ""
		if c.File != nil {
			file = *c.File
		}
		if !TlibCaseBelongsToAnyKind(file) {
			orphans = append(orphans, c)
		}
	}
	return orphans
}

func (rc *wsrunReportCtx) casesForKind(k TlibTestKindId) []TlibTestCaseResult {
	if !rc.broad {
		return rc.parsed.Cases
	}
	if rc.flatLayout {
		if k != rc.kind {
			return nil
		}
		kindCases := make([]TlibTestCaseResult, len(rc.parsed.Cases))
		copy(kindCases, rc.parsed.Cases)
		return kindCases
	}
	matched := TlibFilterCasesToKind(rc.parsed.Cases, k)
	if k == rc.kind {
		return append(matched, rc.orphans...)
	}
	return matched
}

func (rc *wsrunReportCtx) writeKindReport(k TlibTestKindId, kindCases []TlibTestCaseResult, attributedFailed map[string]bool) bool {
	broadForKind := rc.broad && k != rc.kind
	var kindSummary TlibTestRunSummary
	if rc.broad && !rc.flatLayout {
		kindSummary = wsrunRecomputeKindSummary(kindCases, rc.parsed.Summary)
	} else {
		kindSummary = rc.parsed.Summary
	}
	if kindCases == nil {
		kindCases = []TlibTestCaseResult{}
	}
	report := rc.buildReport(k, kindCases, kindSummary, broadForKind)
	wsrunAddFailedCaseKeys(attributedFailed, kindCases)
	wsrunRedactReport(&report)
	clean := false
	b, err := json.Marshal(report)
	if err == nil {
		if wsrunWriteLeaf(rc.projectDir, TlibReportFilenameForKind(k), b, rc.endTime) && kindSummary.Failed == 0 && k != rc.kind {
			clean = true
		}
	}
	TlibAppendTestHistory(rc.projectDir, k, rc.historyEntry(kindSummary, broadForKind))
	return clean
}

func (rc *wsrunReportCtx) buildReport(k TlibTestKindId, kindCases []TlibTestCaseResult, kindSummary TlibTestRunSummary, broadForKind bool) TlibTestRunReport {
	outputTail := rc.parsed.OutputTail
	if outputTail == nil {
		outputTail = []string{}
	}
	return TlibTestRunReport{
		Slug:            rc.slug,
		Kind:            k,
		Script:          rc.script,
		Broad:           broadForKind,
		GeneratedAt:     rc.generatedAt,
		ExitCode:        rc.exitCode,
		Ok:              rc.ok,
		Runner:          rc.parsed.Runner,
		CaseGranularity: rc.parsed.CaseGranularity,
		Summary:         kindSummary,
		Cases:           kindCases,
		CasesTruncated:  rc.parsed.CasesTruncated,
		OutputTail:      outputTail,
		HostOs:          wshealthHostOs(),
		HostId:          ppCurrentHostID(),
	}
}

func (rc *wsrunReportCtx) historyEntry(kindSummary TlibTestRunSummary, broadForKind bool) TlibTestHistoryEntry {
	return TlibTestHistoryEntry{
		At:         rc.generatedAt,
		Ok:         rc.ok,
		ExitCode:   rc.exitCode,
		Script:     rc.script,
		Broad:      broadForKind,
		Runner:     rc.parsed.Runner,
		Total:      kindSummary.Total,
		Passed:     kindSummary.Passed,
		Failed:     kindSummary.Failed,
		Skipped:    kindSummary.Skipped,
		Todo:       kindSummary.Todo,
		DurationMs: kindSummary.DurationMs,
	}
}

func wsrunFailureAttributed(parsed TlibParsedTestOutput, attributedFailed int) bool {
	return parsed.OwnFailed != nil && *parsed.OwnFailed > 0 &&
		parsed.Summary.Failed > 0 && attributedFailed == *parsed.OwnFailed &&
		parsed.Errors == 0 && !parsed.CasesTruncated
}

func wsrunAddFailedCaseKeys(keys map[string]bool, cases []TlibTestCaseResult) {
	for _, c := range cases {
		if c.Status == "failed" {
			file := ""
			if c.File != nil {
				file = *c.File
			}
			keys[file+"\x00"+c.Name] = true
		}
	}
}

func wsrunPumpReader(r *bufio.Reader, j *wsrunJob, label string) {
	for {
		line, err := r.ReadString('\n')
		text := strings.TrimRight(line, "\r\n")
		if text != "" {
			wsrunPublish(j, wsrunEvent{Line: fmt.Sprintf("[%s] %s", label, text), Done: false})
			if label == "stderr" {
				wsrunAnnounceQueued(j, text)
			}
		}
		if err != nil {
			break
		}
	}
}

func wsrunAnnounceQueued(j *wsrunJob, text string) {
	if j.heavyGate == "" || !wsrunGateWaitRe().MatchString(text) {
		return
	}
	j.mu.Lock()
	alreadyAnnounced := j.queuedAnnounced
	j.queuedAnnounced = true
	j.mu.Unlock()
	if !alreadyAnnounced {
		wsrunPublish(j, wsrunEvent{
			Line: fmt.Sprintf("queued behind build-gate:%s", j.heavyGate),
			Done: false,
		})
	}
}

func wsrunCompleteJob(job *wsrunJob, code *int) {
	job.mu.Lock()
	job.done = true
	job.exitCode = code
	subs := make([]*wsrunSubscriber, 0, len(job.subscribers))
	for s := range job.subscribers {
		subs = append(subs, s)
	}
	job.mu.Unlock()

	doneEv := wsrunEvent{Line: "(lost)", Done: true}
	if code != nil {
		doneEv = wsrunEvent{Line: fmt.Sprintf("(exit %d)", *code), Done: true, ExitCode: code}
	}
	TlibFeedParser(job.parser, doneEv.Line)
	job.mu.Lock()
	job.buffer = append(job.buffer, doneEv)
	if len(job.buffer) > wsrunReplayBufCap {
		job.buffer = job.buffer[1:]
	}
	job.mu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- doneEv:
		default:
		}
	}

	jobID := job.id
	time.AfterFunc(60*time.Second, func() {
		wsrunMu.Lock()
		delete(wsrunJobs, jobID)
		wsrunMu.Unlock()
	})
}

func (r *Router) registerWorkspaceRun() {
	r.mux.HandleFunc("POST /api/json/workspace/run", r.handleJSONWorkspaceRun)
	r.mux.HandleFunc("GET /api/json/workspace/run/{jobId}/stream", r.handleJSONWorkspaceRunStream)
	r.mux.HandleFunc("POST /api/json/workspace/run/{jobId}/cancel", r.handleJSONWorkspaceRunCancel)
}

type wsrunPostBody struct {
	Project *string `json:"project"`
	Script  *string `json:"script"`
}

func (r *Router) handleJSONWorkspaceRun(w http.ResponseWriter, req *http.Request) {
	if config.IsMAS() {
		writeError(w, http.StatusForbidden, "Workspace script execution is disabled in App Store builds")
		return
	}
	root, slug, script, ok := wsrunParseRunRequest(w, req)
	if !ok {
		return
	}

	jobID := wsrunNewUUID()
	projectDir := filepath.Join(root, slug)

	heavyGate := wsrunDecideRunGate(projectDir, script)
	limit, admitted := wsrunReserveSlot(heavyGate)
	if !admitted {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "too_many_jobs",
			"max":   limit,
		})
		return
	}
	slot := &wsrunHeldSlot{held: true, gate: heavyGate}
	defer slot.releaseIfHeld()
	bunExe := workspaceBunExecutable()
	argv := []string{bunExe, "run", script}
	env := pathfix.ChildEnvWithBunDir(bunExe)
	if heavyGate != "" {
		plan, ok, reason := wsrunResolveHeavyGatePlan(root, slug, script, heavyGate)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error":  "build_gate_unavailable",
				"reason": reason,
			})
			return
		}
		argv, env = plan.Argv, plan.Env
	}
	meta := wsrunJobMeta{
		JobID: jobID, Slug: slug, Script: script, Kind: TlibTestKindFromScript(script),
		HeavyGate: heavyGate, ProjectDir: projectDir, Root: root,
	}
	if wsrunTryDurableRun(w, slot, meta, argv, env) {
		return
	}
	cmd, stdoutPipe, stderrPipe, startErr := wsrunStartChild(argv, env, projectDir)
	if startErr != nil {
		writeError(w, http.StatusBadRequest, startErr.Error())
		return
	}

	job := &wsrunJob{
		id:          jobID,
		slug:        slug,
		script:      script,
		cmd:         cmd,
		buffer:      make([]wsrunEvent, 0, 64),
		subscribers: make(map[*wsrunSubscriber]struct{}),
		done:        false,
		exitCode:    nil,
		startedAt:   time.Now().UnixMilli(),
		parser:      TlibNewParser(),
		heavyGate:   heavyGate,
	}

	wsrunRegisterJob(job)
	slot.held = false

	wsrunPublish(job, wsrunEvent{
		Line: fmt.Sprintf("$ cd %s && bun run %s", slug, script),
		Done: false,
	})

	go wsrunFinishJob(job, cmd, stdoutPipe, stderrPipe, projectDir)

	writeJSON(w, http.StatusOK, map[string]string{"jobId": jobID})
}

func wsrunParseRunRequest(w http.ResponseWriter, req *http.Request) (root, slug, script string, ok bool) {
	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", "", "", false
	}

	var body wsrunPostBody
	if decErr := readJSONBody(req, &body); decErr != nil {
		writeError(w, http.StatusBadRequest, decErr.Error())
		return "", "", "", false
	}

	slug = strings.TrimSpace(wsrunDerefStr(body.Project))
	script = strings.TrimSpace(wsrunDerefStr(body.Script))
	if slug == "" || script == "" {
		writeError(w, http.StatusBadRequest, "project and script required")
		return "", "", "", false
	}
	if !wsrunScriptIsAllowed(root, slug, script) {
		writeError(w, http.StatusBadRequest, "script not allowed for project")
		return "", "", "", false
	}
	return root, slug, script, true
}

type wsrunHeldSlot struct {
	held bool
	gate string
}

func (s *wsrunHeldSlot) releaseIfHeld() {
	if s.held {
		wsrunReleaseSlot(s.gate)
	}
}

func wsrunTryDurableRun(w http.ResponseWriter, slot *wsrunHeldSlot, meta wsrunJobMeta, argv, env []string) bool {
	if meta.HeavyGate == "" || !wsrunDurableEnabled() {
		return false
	}
	meta.StartedAt = time.Now().UnixMilli()
	meta.HostID = ppCurrentHostID()
	if _, derr := wsrunStartDurable(meta, argv, env); derr != nil {
		writeError(w, http.StatusBadRequest, derr.Error())
		return true
	}
	slot.held = false
	wsrunPruneJobDirs()
	writeJSON(w, http.StatusOK, map[string]string{"jobId": meta.JobID})
	return true
}

func wsrunStartChild(argv, env []string, projectDir string) (*exec.Cmd, io.ReadCloser, io.ReadCloser, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = projectDir
	wsrunDetach(cmd)
	winhide.Hide(cmd)
	stdoutPipe, pErr := cmd.StdoutPipe()
	if pErr != nil {
		return nil, nil, nil, pErr
	}
	stderrPipe, pErr := cmd.StderrPipe()
	if pErr != nil {
		return nil, nil, nil, pErr
	}
	if startErr := cmd.Start(); startErr != nil {
		return nil, nil, nil, startErr
	}
	return cmd, stdoutPipe, stderrPipe, nil
}

func wsrunFinishJob(job *wsrunJob, cmd *exec.Cmd, stdoutPipe, stderrPipe io.ReadCloser, projectDir string) {
	stdoutReader := bufio.NewReader(stdoutPipe)
	stderrReader := bufio.NewReader(stderrPipe)

	wg := sync.WaitGroup{}
	wg.Add(2)
	go func() { wsrunPumpReader(stdoutReader, job, "stdout"); wg.Done() }()
	go func() { wsrunPumpReader(stderrReader, job, "stderr"); wg.Done() }()
	wg.Wait()

	waitErr := cmd.Wait()
	code := 0
	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if waitErr != nil {
		code = 1
	}

	neverRan, reason := wsrunGateNeverRan(job.heavyGate, code, wsrunJobOutputHead(job))
	if !neverRan {
		exercised, earned := wsrunWriteTestReportEarned(projectDir, job.slug, job.script, job.parser, code, time.Time{})
		wsrunWriteTestSentinelsEarned(projectDir, job.script, code == 0, exercised, time.Time{}, earned)
	} else {
		wsrunPublish(job, wsrunEvent{Line: reason, Done: false})
	}

	wsrunCompleteJob(job, &code)
}

func (r *Router) handleJSONWorkspaceRunStream(w http.ResponseWriter, req *http.Request) {
	job, found := wsrunLookupJob(req.PathValue("jobId"))
	if !found {
		writeError(w, http.StatusNotFound, "unknown job")
		return
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	job.mu.Lock()
	replay := make([]wsrunEvent, len(job.buffer))
	copy(replay, job.buffer)
	alreadyDone := job.done
	var sub *wsrunSubscriber
	if !alreadyDone {
		sub = &wsrunSubscriber{ch: make(chan wsrunEvent, 256)}
		job.subscribers[sub] = struct{}{}
	}
	job.mu.Unlock()

	wsrunStreamJobEvents(w, fl, req, replay, alreadyDone, sub)

	if sub != nil {
		job.mu.Lock()
		delete(job.subscribers, sub)
		job.mu.Unlock()
	}
}

func wsrunStreamJobEvents(w http.ResponseWriter, fl http.Flusher, req *http.Request, replay []wsrunEvent, alreadyDone bool, sub *wsrunSubscriber) {
	for _, ev := range replay {
		if err := wsrunWriteSSEEvent(w, ev); err != nil {
			return
		}
	}
	fl.Flush()

	if alreadyDone {
		return
	}

	wsrunStreamLiveEvents(w, fl, req, sub)
}

func wsrunStreamLiveEvents(w http.ResponseWriter, fl http.Flusher, req *http.Request, sub *wsrunSubscriber) {
	for {
		select {
		case <-req.Context().Done():
			return
		case ev, open := <-sub.ch:
			if !open {
				return
			}
			if err := wsrunWriteSSEEvent(w, ev); err != nil {
				return
			}
			fl.Flush()
			if ev.Done {
				return
			}
		}
	}
}

func wsrunWriteSSEEvent(w http.ResponseWriter, ev wsrunEvent) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err
}

func (r *Router) handleJSONWorkspaceRunCancel(w http.ResponseWriter, req *http.Request) {
	job, found := wsrunLookupJob(req.PathValue("jobId"))
	if !found {
		writeError(w, http.StatusNotFound, "unknown job")
		return
	}
	if job.durable {
		wsrunCancelDurable(job)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	job.mu.Lock()
	cmd := job.cmd
	job.mu.Unlock()
	wsrunKillProcessGroup(cmd, syscall.SIGTERM)
	go func() {
		time.Sleep(wsrunCancelKillGrace)
		job.mu.Lock()
		done := job.done
		job.mu.Unlock()
		if !done {
			wsrunKillProcessGroup(cmd, syscall.SIGKILL)
		}
	}()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func wsrunJobIsDone(j *wsrunJob) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

func wsrunJobKillable(j *wsrunJob) bool {
	return !j.durable && !wsrunJobIsDone(j)
}

func wsrunKillAllJobs() {
	jobs := wsrunKillableJobs()
	if len(jobs) == 0 {
		return
	}

	cmds := make([]*exec.Cmd, len(jobs))
	for i, j := range jobs {
		j.mu.Lock()
		cmds[i] = j.cmd
		j.mu.Unlock()
		wsrunKillProcessGroup(cmds[i], syscall.SIGTERM)
	}

	if wsrunWaitJobsDone(jobs) {
		return
	}

	for i, j := range jobs {
		if !wsrunJobIsDone(j) {
			wsrunKillProcessGroup(cmds[i], syscall.SIGKILL)
		}
	}

	reapDeadline := time.Now().Add(wsrunShutdownReapGrace)
	for _, j := range jobs {
		for !wsrunJobIsDone(j) && time.Now().Before(reapDeadline) {
			time.Sleep(wsrunShutdownPollInterval)
		}
	}
}

func wsrunKillableJobs() []*wsrunJob {
	wsrunMu.Lock()
	jobs := make([]*wsrunJob, 0, len(wsrunJobs))
	for _, j := range wsrunJobs {
		if wsrunJobKillable(j) {
			jobs = append(jobs, j)
		}
	}
	wsrunMu.Unlock()
	return jobs
}

func wsrunWaitJobsDone(jobs []*wsrunJob) bool {
	deadline := time.Now().Add(wsrunShutdownKillGrace)
	for time.Now().Before(deadline) {
		if wsrunAllJobsDone(jobs) {
			return true
		}
		time.Sleep(wsrunShutdownPollInterval)
	}
	return false
}

func wsrunAllJobsDone(jobs []*wsrunJob) bool {
	for _, j := range jobs {
		if !wsrunJobIsDone(j) {
			return false
		}
	}
	return true
}

func wsrunDerefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func wsrunNewUUID() string {
	b := make([]byte, 16)
	if _, err := randRead(b); err != nil {
		ns := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(ns >> (uint(i) * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
