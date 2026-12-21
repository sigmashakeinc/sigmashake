package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func (r *Router) registerWorkspaceHealth() {
	r.mux.HandleFunc("GET /api/json/workspace/health", r.handleJSONWorkspaceHealth)
}

type wshealthKindSentinel struct {
	kind     string
	filename string
}

var wshealthAllKindSentinels = []wshealthKindSentinel{
	{"unit", ".last-test-result-unit"},
	{"integration", ".last-test-result-integration"},
	{"component", ".last-test-result-component"},
	{"e2e", ".last-test-result-e2e"},
	{"regression", ".last-test-result-regression"},
	{"api", ".last-test-result-api"},
	{"load", ".last-test-result-load"},
	{"stress", ".last-test-result-stress"},
	{"spike", ".last-test-result-spike"},
	{"soak", ".last-test-result-soak"},
	{"scalability", ".last-test-result-scalability"},
	{"chaos", ".last-test-result-chaos"},
	{"failover", ".last-test-result-failover"},
	{"dr", ".last-test-result-dr"},
	{"configuration", ".last-test-result-configuration"},
	{"onboarding", ".last-test-result-onboarding"},
	{"sast", ".last-test-result-sast"},
	{"dast", ".last-test-result-dast"},
	{"pen", ".last-test-result-pen"},
	{"dependencies", ".last-test-result-dependencies"},
}

type wshealthKindResult struct {
	At     float64             `json:"at"`
	Ok     *bool               `json:"ok"`
	Report *wshealthProvenance `json:"report,omitempty"`
}

type wshealthProvenanceSummary struct {
	Total      int      `json:"total"`
	Passed     int      `json:"passed"`
	Failed     int      `json:"failed"`
	Skipped    int      `json:"skipped"`
	Todo       int      `json:"todo"`
	DurationMs *float64 `json:"durationMs"`
}

type wshealthProvenance struct {
	Kind            string                    `json:"kind"`
	Script          string                    `json:"script"`
	Runner          string                    `json:"runner"`
	GeneratedAt     int64                     `json:"generatedAt"`
	ExitCode        int                       `json:"exitCode"`
	Ok              bool                      `json:"ok"`
	CaseGranularity string                    `json:"caseGranularity"`
	Summary         wshealthProvenanceSummary `json:"summary"`
	HostOs          string                    `json:"hostOs"`
	HostId          string                    `json:"hostId"`
}

const wshealthSameRunWindowMs = 5 * 60 * 1000

func wshealthHostOs() string {
	if goos := ppCurrentOs(); goos == "darwin" || goos == "win32" {
		return goos
	}
	return "linux"
}

type wshealthRawSummary struct {
	Total      *float64        `json:"total"`
	Passed     *float64        `json:"passed"`
	Failed     *float64        `json:"failed"`
	Skipped    *float64        `json:"skipped"`
	Todo       *float64        `json:"todo"`
	DurationMs json.RawMessage `json:"durationMs"`
}

func wshealthDuration(raw json.RawMessage) *float64 {
	var f *float64
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	return f
}

type wshealthRawReport struct {
	Kind            *string             `json:"kind"`
	Script          *string             `json:"script"`
	Runner          *string             `json:"runner"`
	GeneratedAt     *float64            `json:"generatedAt"`
	ExitCode        *float64            `json:"exitCode"`
	Ok              *bool               `json:"ok"`
	CaseGranularity *string             `json:"caseGranularity"`
	Summary         *wshealthRawSummary `json:"summary"`
	Cases           *[]json.RawMessage  `json:"cases"`
	HostOs          *string             `json:"hostOs"`
	HostId          *string             `json:"hostId"`
}

func wshealthWhole(v *float64) (int, bool) {
	if v == nil || *v < 0 || *v != math.Trunc(*v) {
		return 0, false
	}
	return int(*v), true
}

func wshealthRecordConsistent(ok bool, exitCode float64, total, passed, failed, skipped, todo, caseCount int, runner string, sentinelOk *bool) bool {
	if runner == TlibRunnerUnknown || total == 0 || caseCount == 0 {
		return false
	}
	if ok != (exitCode == 0) || (ok && failed > 0) {
		return false
	}
	if total < passed+failed+skipped+todo {
		return false
	}
	return sentinelOk != nil && *sentinelOk == ok
}

func wshealthReportFieldsPresent(r *wshealthRawReport, kind string) bool {
	if r.Kind == nil || *r.Kind != kind {
		return false
	}
	if !wshealthNonEmpty(r.Script) || !wshealthNonEmpty(r.Runner) || !wshealthNonEmpty(r.CaseGranularity) {
		return false
	}
	return wshealthValuesPresent(r)
}

func wshealthNonEmpty(v *string) bool {
	return v != nil && *v != ""
}

func wshealthValuesPresent(r *wshealthRawReport) bool {
	return r.GeneratedAt != nil && r.ExitCode != nil && r.Ok != nil && r.Summary != nil && r.Cases != nil
}

type wshealthSummaryCounts struct {
	total, passed, failed, skipped, todo int
}

func wshealthReadCounts(s *wshealthRawSummary) (wshealthSummaryCounts, bool) {
	var c wshealthSummaryCounts
	var okT, okP, okF, okS, okD bool
	c.total, okT = wshealthWhole(s.Total)
	c.passed, okP = wshealthWhole(s.Passed)
	c.failed, okF = wshealthWhole(s.Failed)
	c.skipped, okS = wshealthWhole(s.Skipped)
	c.todo, okD = wshealthWhole(s.Todo)
	return c, okT && okP && okF && okS && okD
}

func wshealthReportFromThisHost(r *wshealthRawReport) bool {
	return r.HostId != nil && *r.HostId == ppCurrentHostID() &&
		r.HostOs != nil && *r.HostOs == wshealthHostOs()
}

func wshealthBuildProvenance(r *wshealthRawReport, c wshealthSummaryCounts, exitCode float64) *wshealthProvenance {
	return &wshealthProvenance{
		Kind:            *r.Kind,
		Script:          *r.Script,
		Runner:          *r.Runner,
		GeneratedAt:     int64(*r.GeneratedAt),
		ExitCode:        int(exitCode),
		Ok:              *r.Ok,
		CaseGranularity: *r.CaseGranularity,
		Summary: wshealthProvenanceSummary{
			Total:      c.total,
			Passed:     c.passed,
			Failed:     c.failed,
			Skipped:    c.skipped,
			Todo:       c.todo,
			DurationMs: wshealthDuration(r.Summary.DurationMs),
		},
		HostOs: *r.HostOs,
		HostId: *r.HostId,
	}
}

func wshealthReadProvenance(dir string, ks wshealthKindSentinel, sentinelAtMs float64, sentinelOk *bool) *wshealthProvenance {
	raw, readErr := wshealthReadIn(dir, TlibReportFilenameForKind(ks.kind))
	if readErr != nil {
		return nil
	}
	var r wshealthRawReport
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	if !wshealthReportFieldsPresent(&r, string(ks.kind)) {
		return nil
	}
	if math.Abs(*r.GeneratedAt-sentinelAtMs) > wshealthSameRunWindowMs {
		return nil
	}
	exitCode := *r.ExitCode
	if exitCode != math.Trunc(exitCode) {
		return nil
	}
	c, countsOk := wshealthReadCounts(r.Summary)
	if !countsOk {
		return nil
	}
	if !wshealthRecordConsistent(*r.Ok, exitCode, c.total, c.passed, c.failed, c.skipped, c.todo, len(*r.Cases), *r.Runner, sentinelOk) {
		return nil
	}
	if !wshealthReportFromThisHost(&r) {
		return nil
	}
	return wshealthBuildProvenance(&r, c, exitCode)
}

type wshealthSummary struct {
	Slug                string                        `json:"slug"`
	GitDirty            bool                          `json:"gitDirty"`
	GitAheadOriginMain  int                           `json:"gitAheadOriginMain"`
	GitBehindOriginMain int                           `json:"gitBehindOriginMain"`
	DeployGateOk        *bool                         `json:"deployGateOk"`
	LastBuildAt         *float64                      `json:"lastBuildAt"`
	LastTestAt          *float64                      `json:"lastTestAt"`
	LastTestOk          *bool                         `json:"lastTestOk"`
	LastTestByKind      map[string]wshealthKindResult `json:"lastTestByKind,omitempty"`
	LastChangeAt        *float64                      `json:"lastChangeAt"`
	TestFileCount       int                           `json:"testFileCount"`
	TestState           string                        `json:"testState"`
}

func (r *Router) handleJSONWorkspaceHealth(w http.ResponseWriter, req *http.Request) {
	root, err := wshealthResolveRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	targets := wshealthEligibleTargets(root, req.URL.Query().Get("projects"))

	results, scanErr := wshealthScanAll(req.Context(), targets, wshealthGlobalSem, wshealthSummarise)
	if scanErr != nil {
		return
	}
	health := map[string]wshealthSummary{}
	for i, tg := range targets {
		health[tg.slug] = results[i]
	}

	writeJSON(w, http.StatusOK, map[string]any{"health": health})
}

func wshealthEligibleTargets(root, raw string) []wshealthTarget {
	var out []wshealthTarget
	for _, slug := range strings.Split(raw, ",") {
		slug = strings.TrimSpace(slug)
		if slug == "" || strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
			continue
		}
		if !wshealthSlugDirOK(root, slug) {
			continue
		}
		out = append(out, wshealthTarget{slug: slug, dir: filepath.Join(root, slug)})
	}
	return out
}

type wshealthTarget struct {
	slug string
	dir  string
}

func wshealthScanWorkers() int {
	n := runtime.NumCPU()
	if n > 8 {
		n = 8
	}
	if n < 1 {
		n = 1
	}
	return n
}

var wshealthGlobalSem = make(chan struct{}, wshealthScanWorkers())

func wshealthScanAll(ctx context.Context, targets []wshealthTarget, sem chan struct{}, summarise func(slug, dir string) wshealthSummary) ([]wshealthSummary, error) {
	results := make([]wshealthSummary, len(targets))
	if len(targets) == 0 {
		return results, ctx.Err()
	}
	workers := cap(sem)
	if workers < 1 {
		workers = 1
	}
	if workers > len(targets) {
		workers = len(targets)
	}
	var next int64 = -1
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			wshealthScanWorker(ctx, targets, results, &next, sem, summarise)
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func wshealthScanWorker(ctx context.Context, targets []wshealthTarget, results []wshealthSummary, next *int64, sem chan struct{}, summarise func(slug, dir string) wshealthSummary) {
	for ctx.Err() == nil {
		i := int(atomic.AddInt64(next, 1))
		if i >= len(targets) {
			return
		}
		out, ok := wshealthScanOne(ctx, sem, targets[i], summarise)
		if !ok {
			return
		}
		results[i] = out
	}
}

func wshealthScanOne(ctx context.Context, sem chan struct{}, tg wshealthTarget, summarise func(slug, dir string) wshealthSummary) (out wshealthSummary, ok bool) {
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return wshealthSummary{}, false
	}
	defer func() { <-sem }()
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[workspace-health] summarise panicked, slug=%q: %v", tg.slug, rec)
			out, ok = wshealthSummary{Slug: tg.slug}, true
		}
	}()
	return summarise(tg.slug, tg.dir), true
}

func wshealthResolveRoot(rawRoot string) (string, error) {
	if rawRoot != "" {
		return miscResolveWorkspaceRoot(rawRoot)
	}
	if env := os.Getenv("SSG_WORKSPACE_ROOT"); env != "" {
		return miscResolveWorkspaceRoot(env)
	}
	return miscResolveWorkspaceRoot("")
}

func wshealthSummarise(slug, dir string) wshealthSummary {
	dirty := wshealthGitDirty(dir)
	ahead, behind := wshealthGitAheadBehind(dir)
	deployOk := wshealthDeployGateOk(dir)
	repoRoot := filepath.Dir(dir)
	lastChangeAt := wshealthGitLastChangeAt(repoRoot, slug)

	lastBuildAt := wshealthLastMtime(
		filepath.Join(dir, "dist", "index.js"),
		filepath.Join(dir, "public", "assets", "app.js"),
		filepath.Join(dir, "build"),
		filepath.Join(dir, "artifacts"),
	)

	sentinel := filepath.Join(dir, ".last-test-result")
	lastTestAt := wshealthLastMtime(sentinel)

	var lastTestOk *bool
	if _, statErr := wshealthStatNoLink(sentinel); statErr == nil {
		if content, readErr := wshealthReadIn(dir, ".last-test-result"); readErr == nil {
			body := strings.TrimSpace(string(content))
			switch {
			case body == "ok":
				ok := true
				lastTestOk = &ok
			case body == "fail":
				ok := false
				lastTestOk = &ok
			case strings.ToLower(body) == "skip" &&
				wstfNotApplicableWhy(body, sentinel) == "":
				ok := false
				lastTestOk = &ok
			}
		}
	}

	testFileCount := wstfTotalTestFileCount(dir)
	testState, _ := wstfClassify(testFileCount, wshealthWstfSentinel(dir))

	return wshealthSummary{
		Slug:                slug,
		GitDirty:            dirty,
		GitAheadOriginMain:  ahead,
		GitBehindOriginMain: behind,
		DeployGateOk:        deployOk,
		LastBuildAt:         lastBuildAt,
		LastTestAt:          lastTestAt,
		LastTestOk:          lastTestOk,
		LastTestByKind:      wshealthReadKindSentinels(dir),
		LastChangeAt:        lastChangeAt,
		TestFileCount:       testFileCount,
		TestState:           string(testState),
	}
}

func wshealthReadKindSentinels(dir string) map[string]wshealthKindResult {
	var result map[string]wshealthKindResult
	for _, ks := range wshealthAllKindSentinels {
		path := filepath.Join(dir, ks.filename)
		fi, statErr := wshealthStatNoLink(path)
		if statErr != nil {
			continue
		}
		at := float64(fi.ModTime().UnixNano()) / 1e6

		var ok *bool
		if content, readErr := wshealthReadIn(dir, ks.filename); readErr == nil {
			trimmed := strings.ToLower(strings.TrimSpace(string(content)))
			if trimmed == "na" || trimmed == "n/a" {
				continue
			}
			if wstfNotApplicableWhy(trimmed, path) != "" {
				continue
			}
			v := trimmed == "ok"
			ok = &v
		}

		if result == nil {
			result = map[string]wshealthKindResult{}
		}
		result[ks.kind] = wshealthKindResult{At: at, Ok: ok, Report: wshealthReadProvenance(dir, ks, at, ok)}
	}
	return result
}

func wshealthRunGit(cwd string, args ...string) string {
	cmd := exec.Command("git", append([]string{"--no-optional-locks"}, args...)...)
	cmd.Dir = cwd
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func wshealthGitDirty(cwd string) bool {
	if !wshealthDirOK(cwd) {
		return false
	}
	return len(wshealthRunGit(cwd, "status", "--porcelain", "--", ".")) > 0
}

func wshealthGitAheadBehind(cwd string) (ahead, behind int) {
	if !wshealthDirOK(cwd) {
		return 0, 0
	}
	out := wshealthRunGit(cwd, "rev-list", "--left-right", "--count", "HEAD...origin/main")
	if out == "" {
		return 0, 0
	}
	parts := strings.Fields(out)
	if len(parts) > 0 {
		ahead = wshealthParseIntOrZero(parts[0])
	}
	if len(parts) > 1 {
		behind = wshealthParseIntOrZero(parts[1])
	}
	return ahead, behind
}

func wshealthParseIntOrZero(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	end := 0
	if end < len(s) && (s[end] == '+' || s[end] == '-') {
		end++
	}
	digitsStart := end
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == digitsStart {
		return 0
	}
	n, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0
	}
	return n
}

func wshealthDeployGateOk(cwd string) *bool {
	if !wshealthDirOK(cwd) {
		return nil
	}
	if !wshealthFileExists(filepath.Join(cwd, "wrangler.toml")) &&
		!wshealthFileExists(filepath.Join(cwd, "wrangler.jsonc")) &&
		!wshealthFileExists(filepath.Join(cwd, "wrangler.json")) {
		return nil
	}
	gate := filepath.Join(cwd, "..", "shared", "agent-config", "scripts", "deploy-guarded.sh")
	if !wshealthFileExists(gate) {
		return nil
	}
	err := wshealthSerialGate(os.Getenv("SSG_DEPLOY_STRICT") == "1", func() error {
		return runDeployGuardedCheck(wshealthDeployGateTimeout, cwd, gate, nil)
	})
	if err != nil {
		if _, isExit := err.(*exec.ExitError); isExit {
			f := false
			return &f
		}
		return nil
	}
	t := true
	return &t
}

var wshealthGateMu sync.Mutex

var wshealthDeployGateTimeout = 30 * time.Second

func wshealthSerialGate(strict bool, run func() error) error {
	if strict {
		wshealthGateMu.Lock()
		defer wshealthGateMu.Unlock()
	}
	return run()
}

func wshealthLastMtime(paths ...string) *float64 {
	var max *float64
	for _, p := range paths {
		fi, err := wshealthStatNoLink(p)
		if err != nil {
			continue
		}
		t := float64(fi.ModTime().UnixNano()) / 1e6
		if max == nil || t > *max {
			v := t
			max = &v
		}
	}
	return max
}

func wshealthFileExists(p string) bool {
	_, err := wshealthStatNoLink(p)
	return err == nil
}

const wshealthReadCap = 1 << 20

func wshealthSlugDirOK(root, slug string) bool {
	fi, err := safeStatUnderRoot(root, slug)
	if err != nil {
		return false
	}
	return fi.Mode()&fs.ModeSymlink == 0
}

func wshealthDirOK(cwd string) bool {
	_, err := safeDirUnderRoot(filepath.Dir(cwd), filepath.Base(cwd))
	return err == nil
}

func wshealthStatNoLink(path string) (fs.FileInfo, error) {
	fi, err := safeStatUnderRoot(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil, safePathErr("stat", path, errSafeSymlink)
	}
	return fi, nil
}

func wshealthReadIn(dir, name string) ([]byte, error) {
	return safeReadUnderRoot(filepath.Dir(dir), filepath.Join(filepath.Base(dir), name), wshealthReadCap)
}

func wshealthWstfSentinel(dir string) wstfSentinel {
	sentinel := filepath.Join(dir, ".last-test-result")
	fi, err := wshealthStatNoLink(sentinel)
	if err != nil || !fi.Mode().IsRegular() {
		return wstfSentinel{}
	}
	raw, err := wshealthReadIn(dir, ".last-test-result")
	if err != nil {
		return wstfSentinel{}
	}
	body := strings.TrimSpace(string(raw))
	mtime := fi.ModTime()
	return wstfSentinel{
		exists: true,
		mtime:  &mtime,
		body:   &body,
		naWhy:  wstfNotApplicableWhy(body, sentinel),
	}
}

func wshealthGitLastChangeAt(repoRoot, slug string) *float64 {
	out := wshealthRunGit(repoRoot, "log", "-1", "--format=%ct", "--", slug)
	if out == "" {
		return nil
	}
	secs := wshealthParseIntOrZero(out)
	if secs <= 0 {
		return nil
	}
	ms := float64(secs) * 1000
	return &ms
}
