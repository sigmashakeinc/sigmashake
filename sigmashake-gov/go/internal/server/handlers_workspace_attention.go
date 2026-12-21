package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type wsattCommitInfo struct {
	Sha     string `json:"sha"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	IsoDate string `json:"isoDate"`
}

type wsattDeployDetail struct {
	Applicable      bool              `json:"applicable"`
	Ok              *bool             `json:"ok"`
	Reason          string            `json:"reason"`
	ChangedFiles    []string          `json:"changedFiles"`
	UntrackedFiles  []string          `json:"untrackedFiles"`
	UnpushedCommits []wsattCommitInfo `json:"unpushedCommits"`
	SuggestedFix    string            `json:"suggestedFix"`
}

//goperf:ignore GP001 wire key order
type wsattTestsDetail struct {
	Applicable    bool     `json:"applicable"`
	Ok            *bool    `json:"ok"`
	LastRunAt     *int64   `json:"lastRunAt"`
	SentinelValue *string  `json:"sentinelValue"`
	Scripts       []string `json:"scripts"`
	SuggestedFix  string   `json:"suggestedFix"`
	Reason        string   `json:"reason"`
	State         string   `json:"state"`
	NeverRun      bool     `json:"neverRun"`
	TestFileCount int      `json:"testFileCount"`
}

type wsattBuildDetail struct {
	Applicable   bool     `json:"applicable"`
	LastBuildAt  *int64   `json:"lastBuildAt"`
	AgeDays      *int     `json:"ageDays"`
	Scripts      []string `json:"scripts"`
	SuggestedFix string   `json:"suggestedFix"`
	Reason       string   `json:"reason"`
}

type wsattGitDetail struct {
	Dirty            bool              `json:"dirty"`
	AheadOriginMain  int               `json:"aheadOriginMain"`
	BehindOriginMain int               `json:"behindOriginMain"`
	DirtyFiles       []string          `json:"dirtyFiles"`
	UnpushedCommits  []wsattCommitInfo `json:"unpushedCommits"`
	SuggestedFix     string            `json:"suggestedFix"`
}

type wsattAssignmentRecord struct {
	Ts     int64   `json:"ts"`
	Slug   string  `json:"slug"`
	Kind   string  `json:"kind"`
	Reason string  `json:"reason"`
	JobID  *string `json:"jobId,omitempty"`
}

type wsattAiDetail struct {
	RuntimeConfigured bool                   `json:"runtimeConfigured"`
	ActiveJobs        []WsrunActiveJobInfo   `json:"activeJobs"`
	LastAssignment    *wsattAssignmentRecord `json:"lastAssignment"`
	Explanation       string                 `json:"explanation"`
	ManualDispatch    []string               `json:"manualDispatch"`
}

type wsattAttentionDetails struct {
	Slug        string            `json:"slug"`
	GeneratedAt int64             `json:"generatedAt"`
	Deploy      wsattDeployDetail `json:"deploy"`
	Tests       wsattTestsDetail  `json:"tests"`
	Build       wsattBuildDetail  `json:"build"`
	Git         wsattGitDetail    `json:"git"`
	Ai          wsattAiDetail     `json:"ai"`
}

func (r *Router) registerWorkspaceAttention() {
	r.mux.HandleFunc("GET /api/json/workspace/attention-details", r.handleJSONWorkspaceAttentionDetails)
}

func (r *Router) handleJSONWorkspaceAttentionDetails(w http.ResponseWriter, req *http.Request) {
	slug, dir, ok := wsattResolveDetailsTarget(w, req)
	if !ok {
		return
	}

	res := wsattRunGitProbes(dir)

	sentinel := wsattReadSentinel(dir)
	lastBuildAt := wsattLastBuildMtime(dir)

	scripts := wsattReadScripts(dir)

	testFileCount := wstfTotalTestFileCount(dir)

	hasWranglerToml := wsattHasWranglerConfig(dir)

	details := wsattAttentionDetails{
		Slug:        slug,
		GeneratedAt: time.Now().UnixMilli(),
		Deploy: wsattBuildDeployDetail(
			hasWranglerToml,
			res.gate.ok,
			res.gate.stderrTail,
			res.changed,
			res.untracked,
			res.ahead,
		),
		Tests: wsattBuildTestsDetail(scripts, testFileCount, sentinel.value, sentinel.mtime, sentinel.naWhy),
		Build: wsattBuildBuildDetail(scripts, lastBuildAt),
		Git:   wsattBuildGitDetail(res.dirtyFiles, res.ahead, res.behind),
		Ai:    wsattBuildAiDetail(slug),
	}

	writeJSON(w, http.StatusOK, details)
}

func wsattResolveDetailsTarget(w http.ResponseWriter, req *http.Request) (slug, dir string, ok bool) {
	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", "", false
	}

	slug = strings.TrimSpace(req.URL.Query().Get("slug"))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "slug required")
		return "", "", false
	}
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		writeError(w, http.StatusBadRequest, "invalid slug")
		return "", "", false
	}

	dir = filepath.Join(root, slug)
	if !wshealthSlugDirOK(root, slug) {
		writeError(w, http.StatusNotFound, "project not found")
		return "", "", false
	}

	all := miscDiscoverProjects(root)
	var foundCard *miscMonorepoProjectCard
	for i := range all {
		if all[i].slug == slug {
			foundCard = &all[i]
			break
		}
	}
	if foundCard == nil {
		writeError(w, http.StatusNotFound, "project not in registry")
		return "", "", false
	}
	return slug, dir, true
}

type wsattGitResults struct {
	dirtyFiles []string
	changed    []string
	untracked  []string
	ahead      []wsattCommitInfo
	behind     int
	gate       wsattGateResult
}

func wsattRunGitProbes(dir string) wsattGitResults {
	res := wsattGitResults{}

	type asyncStr []string
	type asyncCommit []wsattCommitInfo
	type asyncInt int
	type asyncGate wsattGateResult

	chDirty := make(chan asyncStr, 1)
	chChanged := make(chan asyncStr, 1)
	chUntracked := make(chan asyncStr, 1)
	chAhead := make(chan asyncCommit, 1)
	chBehind := make(chan asyncInt, 1)
	chGate := make(chan asyncGate, 1)

	go func() { chDirty <- wsattStatusFiles(dir) }()
	go func() { chChanged <- wsattChangedVsOrigin(dir) }()
	go func() { chUntracked <- wsattUntrackedInProject(dir) }()
	go func() { chAhead <- wsattUnpushedCommits(dir) }()
	go func() { chBehind <- asyncInt(wsattBehindCount(dir)) }()
	go func() { chGate <- asyncGate(wsattRunDeployGateProbe(dir)) }()

	res.dirtyFiles = []string((<-chDirty))
	res.changed = []string((<-chChanged))
	res.untracked = []string((<-chUntracked))
	res.ahead = []wsattCommitInfo((<-chAhead))
	res.behind = int(<-chBehind)
	res.gate = wsattGateResult(<-chGate)
	return res
}

func wsattHasWranglerConfig(dir string) bool {
	return wshealthFileExists(filepath.Join(dir, "wrangler.toml")) ||
		wshealthFileExists(filepath.Join(dir, "wrangler.jsonc")) ||
		wshealthFileExists(filepath.Join(dir, "wrangler.json"))
}

func wsattReadScripts(dir string) []string {
	raw, err := wshealthReadIn(dir, "package.json")
	if err != nil {
		return []string{}
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return []string{}
	}
	keys := make([]string, 0, len(pkg.Scripts))
	for k := range pkg.Scripts {
		keys = append(keys, k)
	}
	return keys
}

func wsattRunGit(cwd string, args []string) (stdout string, ok bool) {
	if !wshealthDirOK(cwd) {
		return "", false
	}
	cmdArgs := append([]string{}, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Dir = cwd
	winhide.Hide(cmd)
	var out bytes.Buffer
	var errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	return out.String(), err == nil
}

func wsattStatusFiles(cwd string) []string {
	stdout, ok := wsattRunGit(cwd, []string{"status", "--porcelain"})
	if !ok {
		return []string{}
	}
	return wsattFilterLines(stdout, 20)
}

func wsattChangedVsOrigin(cwd string) []string {
	stdout, ok := wsattRunGit(cwd, []string{"diff", "--name-only", "origin/main", "--", "."})
	if !ok {
		return []string{}
	}
	return wsattFilterLines(stdout, 20)
}

func wsattUntrackedInProject(cwd string) []string {
	stdout, ok := wsattRunGit(cwd, []string{"ls-files", "--others", "--exclude-standard", "--", "."})
	if !ok {
		return []string{}
	}
	return wsattFilterLines(stdout, 20)
}

func wsattUnpushedCommits(cwd string) []wsattCommitInfo {
	const format = "%H\x1f%s\x1f%an\x1f%aI"
	stdout, ok := wsattRunGit(cwd, []string{
		"log", "origin/main..HEAD",
		fmt.Sprintf("--format=%s", format),
		"-10", "--", ".",
	})
	if !ok {
		return []wsattCommitInfo{}
	}
	var out []wsattCommitInfo
	for _, line := range strings.Split(stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\x1f")
		ci := wsattCommitInfo{}
		if len(parts) > 0 {
			ci.Sha = wsattSliceStr(strings.TrimSpace(parts[0]), 12)
		}
		if len(parts) > 1 {
			ci.Subject = parts[1]
		}
		if len(parts) > 2 {
			ci.Author = parts[2]
		}
		if len(parts) > 3 {
			ci.IsoDate = strings.TrimSpace(parts[3])
		}
		out = append(out, ci)
	}
	if out == nil {
		return []wsattCommitInfo{}
	}
	return out
}

func wsattBehindCount(cwd string) int {
	stdout, ok := wsattRunGit(cwd, []string{"rev-list", "--count", "HEAD..origin/main"})
	if !ok {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(stdout))
	return n
}

type wsattGateResult struct {
	ok         *bool
	stderrTail string
}

var wsattDeployGateTimeout = 30 * time.Second

func wsattRunDeployGateProbe(cwd string) wsattGateResult {
	if !wshealthDirOK(cwd) {
		return wsattGateResult{ok: nil}
	}
	hasWrangler := wshealthFileExists(filepath.Join(cwd, "wrangler.toml")) ||
		wshealthFileExists(filepath.Join(cwd, "wrangler.jsonc")) ||
		wshealthFileExists(filepath.Join(cwd, "wrangler.json"))
	if !hasWrangler {
		return wsattGateResult{ok: nil}
	}
	gate := filepath.Join(cwd, "..", "shared", "agent-config", "scripts", "deploy-guarded.sh")
	if !wshealthFileExists(gate) {
		return wsattGateResult{ok: nil}
	}
	errOut := &wsTailWriter{max: 2048}
	err := runDeployGuardedCheck(wsattDeployGateTimeout, cwd, gate, errOut)
	stderr := errOut.String()
	if err == context.DeadlineExceeded {
		return wsattGateResult{ok: nil, stderrTail: stderr}
	}
	if err == nil {
		t := true
		return wsattGateResult{ok: &t, stderrTail: stderr}
	}
	f := false
	return wsattGateResult{ok: &f, stderrTail: stderr}
}

type wsattSentinelResult struct {
	value *string
	mtime *int64
	naWhy string
}

func wsattReadSentinel(dir string) wsattSentinelResult {
	sentinel := filepath.Join(dir, ".last-test-result")
	fi, err := wshealthStatNoLink(sentinel)
	if err != nil {
		return wsattSentinelResult{}
	}
	raw, err := wshealthReadIn(dir, ".last-test-result")
	if err != nil {
		return wsattSentinelResult{}
	}
	content := string(raw)
	if len(content) > 4096 {
		content = content[:4096]
	}
	mtime := fi.ModTime().UnixMilli()
	return wsattSentinelResult{
		value: &content,
		mtime: &mtime,
		naWhy: wstfNotApplicableWhy(strings.TrimSpace(content), sentinel),
	}
}

func wsattLastBuildMtime(dir string) *int64 {
	var max *int64
	for _, rel := range []string{"dist/index.js", "public/assets/app.js", "build", "artifacts"} {
		p := filepath.Join(dir, rel)
		fi, err := wshealthStatNoLink(p)
		if err != nil {
			continue
		}
		t := fi.ModTime().UnixMilli()
		if max == nil || t > *max {
			v := t
			max = &v
		}
	}
	return max
}

func wsattBuildDeployDetail(
	hasWranglerToml bool,
	gateOk *bool,
	gateStderr string,
	changed []string,
	untracked []string,
	unpushed []wsattCommitInfo,
) wsattDeployDetail {
	emptyFiles := []string{}
	emptyCommits := []wsattCommitInfo{}
	if changed == nil {
		changed = emptyFiles
	}
	if untracked == nil {
		untracked = emptyFiles
	}
	if unpushed == nil {
		unpushed = emptyCommits
	}

	if !hasWranglerToml {
		return wsattDeployDetail{
			Applicable:      false,
			Ok:              nil,
			Reason:          "No wrangler config — this project is not a Cloudflare Worker, so the deploy gate does not apply.",
			ChangedFiles:    emptyFiles,
			UntrackedFiles:  emptyFiles,
			UnpushedCommits: emptyCommits,
			SuggestedFix:    "",
		}
	}
	if gateOk == nil {
		return wsattDeployDetail{
			Applicable:      true,
			Ok:              nil,
			Reason:          "Deploy gate could not run (script missing or unexecutable). Check shared/agent-config/scripts/deploy-guarded.sh.",
			ChangedFiles:    changed,
			UntrackedFiles:  untracked,
			UnpushedCommits: unpushed,
			SuggestedFix:    "ls ../shared/agent-config/scripts/deploy-guarded.sh && bash ../shared/agent-config/scripts/deploy-guarded.sh --check",
		}
	}
	if *gateOk {
		t := true
		return wsattDeployDetail{
			Applicable:      true,
			Ok:              &t,
			Reason:          "Deploy gate cleared. (Note: strict mode is OFF by default — the gate accepts unpushed work unless SSG_DEPLOY_STRICT=1.)",
			ChangedFiles:    emptyFiles,
			UntrackedFiles:  emptyFiles,
			UnpushedCommits: emptyCommits,
			SuggestedFix:    "",
		}
	}
	return wsattDeployRefusedDetail(gateStderr, changed, untracked, unpushed)
}

func wsattDeployRefusedDetail(gateStderr string, changed, untracked []string, unpushed []wsattCommitInfo) wsattDeployDetail {
	reason := wsattDeployRefusedReason(gateStderr, changed, untracked, unpushed)
	suggestedFix := "git add -A && git commit -m \"<msg>\" && git push"
	if len(changed)+len(untracked)+len(unpushed) == 0 {
		suggestedFix = "unset SSG_DEPLOY_STRICT  # gate is opt-in; default deploys without the check"
	}
	f := false
	return wsattDeployDetail{
		Applicable:      true,
		Ok:              &f,
		Reason:          reason,
		ChangedFiles:    changed,
		UntrackedFiles:  untracked,
		UnpushedCommits: unpushed,
		SuggestedFix:    suggestedFix,
	}
}

func wsattDeployRefusedReason(gateStderr string, changed, untracked []string, unpushed []wsattCommitInfo) string {
	var reasonParts []string
	if len(changed) > 0 {
		reasonParts = append(reasonParts, fmt.Sprintf("%d changed file(s) vs. origin/main", len(changed)))
	}
	if len(untracked) > 0 {
		reasonParts = append(reasonParts, fmt.Sprintf("%d untracked file(s)", len(untracked)))
	}
	if len(unpushed) > 0 {
		reasonParts = append(reasonParts, fmt.Sprintf("%d unpushed commit(s)", len(unpushed)))
	}
	if len(reasonParts) > 0 {
		return "Deploy gate refused (strict mode): " + strings.Join(reasonParts, " · ") + "."
	}
	tail := strings.TrimSpace(gateStderr)
	if len(tail) > 256 {
		tail = tail[len(tail)-256:]
	}
	if tail == "" {
		tail = "(empty)"
	}
	return "Deploy gate refused. Tail of gate output: " + tail
}

func wsattBuildTestsDetail(scripts []string, testFileCount int, sentinelValue *string, sentinelMtime *int64, naWhy string) wsattTestsDetail {
	testScripts := wsattFilterScripts(scripts, func(s string) bool {
		return s == "test" || strings.HasPrefix(s, "test:")
	})

	state, reason := wsattClassifyTestsState(testFileCount, sentinelValue, sentinelMtime, naWhy)
	d := wsattTestsDetail{
		Scripts:       testScripts,
		Reason:        reason,
		State:         string(state),
		TestFileCount: testFileCount,
	}

	switch {
	case state == wstfNotApplicable:
		d.LastRunAt = sentinelMtime
		d.SentinelValue = sentinelValue
		return d
	case state == wstfStale && naWhy != "":
		d.Applicable = true
		d.LastRunAt = sentinelMtime
		d.SentinelValue = sentinelValue
		return d
	case state == wstfNoTests:
		return d
	case state == wstfNeverRun:
		d.Applicable = true
		d.LastRunAt = sentinelMtime
		d.SentinelValue = sentinelValue
		d.SuggestedFix = wsattNeverRunFix(testFileCount, testScripts)
		d.NeverRun = true
		return d
	}

	d.Applicable = true
	d.Ok = wsattTestsOkPtr(state)
	d.LastRunAt = sentinelMtime
	d.SentinelValue = sentinelValue
	if state != wstfFresh && len(testScripts) > 0 {
		d.SuggestedFix = fmt.Sprintf("bun run %s", testScripts[0])
	}
	return d
}

func wsattClassifyTestsState(testFileCount int, sentinelValue *string, sentinelMtime *int64, naWhy string) (wstfTestState, string) {
	var sentinelBody *string
	if sentinelValue != nil {
		trimmed := strings.TrimSpace(*sentinelValue)
		sentinelBody = &trimmed
	}
	var mtime *time.Time
	if sentinelMtime != nil {
		t := time.UnixMilli(*sentinelMtime)
		mtime = &t
	}
	return wstfClassify(testFileCount, wstfSentinel{
		exists: sentinelMtime != nil,
		mtime:  mtime,
		body:   sentinelBody,
		naWhy:  naWhy,
	})
}

func wsattNeverRunFix(testFileCount int, testScripts []string) string {
	if len(testScripts) > 0 {
		return fmt.Sprintf("bun run %s && echo ok > .last-test-result || echo fail > .last-test-result", testScripts[0])
	}
	return fmt.Sprintf(
		"# %d real test file(s) found but no package.json test script exists — run this service's real test suite manually, then: echo ok > .last-test-result || echo fail > .last-test-result",
		testFileCount,
	)
}

func wsattTestsOkPtr(state wstfTestState) *bool {
	switch state {
	case wstfFresh:
		v := true
		return &v
	case wstfFailed:
		v := false
		return &v
	}
	return nil
}

func wsattBuildBuildDetail(scripts []string, lastBuildAt *int64) wsattBuildDetail {
	hasBuild := false
	for _, s := range scripts {
		if s == "build" || strings.HasPrefix(s, "build:") {
			hasBuild = true
			break
		}
	}
	buildScripts := wsattFilterScripts(scripts, func(s string) bool {
		return s == "build" || strings.HasPrefix(s, "build:")
	})
	if !hasBuild {
		return wsattBuildDetail{
			Applicable:   false,
			LastBuildAt:  nil,
			AgeDays:      nil,
			Scripts:      []string{},
			Reason:       "No build script — nothing to refresh.",
			SuggestedFix: "",
		}
	}
	if lastBuildAt == nil {
		return wsattBuildDetail{
			Applicable:   true,
			LastBuildAt:  nil,
			AgeDays:      nil,
			Scripts:      buildScripts,
			Reason:       "Build script exists but no artifact found at the expected paths (dist/index.js, public/assets/app.js, build/, artifacts/).",
			SuggestedFix: "bun run build",
		}
	}
	ageDaysF := float64(time.Now().UnixMilli()-*lastBuildAt) / float64(86_400_000)
	ageDays := int(ageDaysF)
	if ageDays >= 7 {
		return wsattBuildDetail{
			Applicable:   true,
			LastBuildAt:  lastBuildAt,
			AgeDays:      &ageDays,
			Scripts:      buildScripts,
			Reason:       fmt.Sprintf("Last build was %d day(s) ago. Considered stale after 7 days.", ageDays),
			SuggestedFix: "bun run build",
		}
	}
	return wsattBuildDetail{
		Applicable:   true,
		LastBuildAt:  lastBuildAt,
		AgeDays:      &ageDays,
		Scripts:      buildScripts,
		Reason:       fmt.Sprintf("Built %d day(s) ago.", ageDays),
		SuggestedFix: "",
	}
}

func wsattBuildGitDetail(dirtyFiles []string, ahead []wsattCommitInfo, behindCount int) wsattGitDetail {
	if dirtyFiles == nil {
		dirtyFiles = []string{}
	}
	if ahead == nil {
		ahead = []wsattCommitInfo{}
	}
	aheadCount := len(ahead)
	suggestedFix := ""
	if len(dirtyFiles) > 0 {
		suggestedFix = "git add -A && git commit -m \"<msg>\" && git push"
	} else if aheadCount > 0 {
		suggestedFix = "git push"
	} else if behindCount > 0 {
		suggestedFix = "git pull --rebase origin main"
	}
	return wsattGitDetail{
		Dirty:            len(dirtyFiles) > 0,
		AheadOriginMain:  aheadCount,
		BehindOriginMain: behindCount,
		DirtyFiles:       dirtyFiles,
		UnpushedCommits:  ahead,
		SuggestedFix:     suggestedFix,
	}
}

func wsattBuildAiDetail(slug string) wsattAiDetail {
	active := wsrunActiveJobsForSlug(slug)
	if active == nil {
		active = []WsrunActiveJobInfo{}
	}
	last := wsattReadLastAssignment(slug)

	var explanation string
	if len(active) > 0 {
		scripts := make([]string, len(active))
		for i, j := range active {
			scripts[i] = j.Script
		}
		explanation = fmt.Sprintf(
			"A bun run job is already in flight for %s (%s). Wait for it to settle before dispatching another.",
			slug, strings.Join(scripts, ", "),
		)
	} else {
		explanation = "No autonomous agent runtime is wired into the daemon yet. The workspace can spawn `bun run` jobs and surface their output, but does not start a Claude Code session on its own. Until that runtime ships, use one of the manual dispatch commands below — `claude` opens an interactive session in the project; `/loop` keeps re-running a script until it passes."
	}

	return wsattAiDetail{
		RuntimeConfigured: false,
		ActiveJobs:        active,
		LastAssignment:    last,
		Explanation:       explanation,
		ManualDispatch: []string{
			fmt.Sprintf("cd %s && claude  # interactive Claude Code session", slug),
			fmt.Sprintf("cd %s && /loop 10m bun run %s:test  # auto-fix loop", slug, slug),
			fmt.Sprintf("bun run %s:test  # one-shot, no AI", slug),
		},
	}
}

func wsattAssignmentLog() string {
	return config.Path("workspace-assignments.jsonl")
}

func wsattReadLastAssignment(slug string) *wsattAssignmentRecord {
	logPath := wsattAssignmentLog()
	f, err := os.Open(logPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var lines []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		var rec wsattAssignmentRecord
		if json.Unmarshal([]byte(trimmed), &rec) == nil && rec.Slug == slug {
			return &rec
		}
	}
	return nil
}

func wsattFilterLines(stdout string, maxLines int) []string {
	out := []string{}
	for _, raw := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func wsattFilterScripts(scripts []string, pred func(string) bool) []string {
	out := []string{}
	for _, s := range scripts {
		if pred(s) {
			out = append(out, s)
		}
	}
	return out
}

func wsattSliceStr(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
