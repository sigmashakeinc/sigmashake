package monoprogress

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	MaxRuns         = 40
	MaxAge          = 7 * 24 * time.Hour
	MaxProgressTail = 256 << 10
	MaxFollowupsLen = 512 << 10
)

type Gates struct {
	Pass    int `json:"pass"`
	Fail    int `json:"fail"`
	Blocked int `json:"blocked"`
}

type Followups struct {
	FixNowOpen int `json:"fixNowOpen"`
	Blocked    int `json:"blocked"`
	Fixed      int `json:"fixed"`
}

type Run struct {
	RunID             string    `json:"runId"`
	TerminalSessionID string    `json:"terminalSessionId"`
	AgentSessionID    string    `json:"agentSessionId"`
	Cwd               string    `json:"cwd"`
	Host              string    `json:"host"`
	Goal              string    `json:"goal"`
	Phase             string    `json:"phase"`
	PhaseTitle        string    `json:"phaseTitle"`
	PhasesSeen        []string  `json:"phasesSeen"`
	Gate              string    `json:"gate"`
	Verdict           string    `json:"verdict"`
	Gates             Gates     `json:"gates"`
	Followups         Followups `json:"followups"`
	State             string    `json:"state"`
	StartedAt         string    `json:"startedAt"`
	UpdatedAt         string    `json:"updatedAt"`
	Source            string    `json:"source"`
}

type Snapshot struct {
	GeneratedAt       string  `json:"generatedAt"`
	StaleAfterSeconds int     `json:"staleAfterSeconds"`
	Phases            []Phase `json:"phases"`
	Runs              []Run   `json:"runs"`
	Skipped           int     `json:"skipped,omitempty"`
}

type parsedRun struct {
	run       Run
	updated   time.Time
	skipped   int
	done      bool
	hasEvents bool
}

type cacheKey struct {
	path  string
	mtime int64
	size  int64
}

var (
	cacheMu       sync.Mutex
	progressCache = map[cacheKey]parsedRun{}
	followupCache = map[cacheKey]Followups{}
)

func Load(now time.Time) Snapshot {
	return LoadDir(config.Dir(), now)
}

func LoadPanes(now time.Time, panes []Pane) Snapshot {
	return LoadDirPanes(config.Dir(), now, panes)
}

func LoadDir(dataDir string, now time.Time) Snapshot {
	return LoadDirPanes(dataDir, now, nil)
}

func LoadDirPanes(dataDir string, now time.Time, panes []Pane) Snapshot {
	snap := Snapshot{
		GeneratedAt:       now.UTC().Format(time.RFC3339),
		StaleAfterSeconds: StaleAfterSecond,
		Phases:            slices.Clone(DefaultPhases),
		Runs:              []Run{},
	}
	seenP := map[cacheKey]parsedRun{}
	seenF := map[cacheKey]Followups{}
	for _, c := range listRunFiles(dataDir, now) {
		pr := cachedProgress(c.runID, c.path, c.fi)
		seenP[keyOf(c.path, c.fi)] = pr
		snap.Skipped += pr.skipped
		if pr.hasEvents {
			snap.Runs = append(snap.Runs, finishRun(c, pr, now, seenF))
		}
	}
	seenM := snap.bind(dataDir, now, panes, seenF)
	sort.SliceStable(snap.Runs, func(i, j int) bool { return snap.Runs[i].UpdatedAt > snap.Runs[j].UpdatedAt })
	replaceCaches(seenP, seenF, seenM)
	return snap
}

type runFile struct {
	runID string
	path  string
	fi    os.FileInfo
}

func listRunFiles(dataDir string, now time.Time) []runFile {
	var cands []runFile
	entries, _ := os.ReadDir(dataDir)
	for _, e := range entries {
		if c, ok := runFileOf(dataDir, e, now); ok {
			cands = append(cands, c)
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].fi.ModTime().After(cands[j].fi.ModTime()) })
	if len(cands) > MaxRuns {
		cands = cands[:MaxRuns]
	}
	return cands
}

func runFileOf(dataDir string, e os.DirEntry, now time.Time) (runFile, bool) {
	name := e.Name()
	if !e.IsDir() || !strings.HasPrefix(name, DirPrefix) {
		return runFile{}, false
	}
	runID := strings.TrimPrefix(name, DirPrefix)
	if !RunIDRegexp.MatchString(runID) {
		return runFile{}, false
	}
	p := filepath.Join(dataDir, name, ProgressFile)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || now.Sub(fi.ModTime()) > MaxAge {
		return runFile{}, false
	}
	return runFile{runID, p, fi}, true
}

func finishRun(c runFile, pr parsedRun, now time.Time, seenF map[cacheKey]Followups) Run {
	run := pr.run
	if fu, _, ok := readFollowups(filepath.Dir(c.path), seenF); ok {
		run.Followups = fu
	}
	run.Source = SourceEvents
	run.State = runState(pr, now)
	return run
}

func readFollowups(runDir string, seenF map[cacheKey]Followups) (fu Followups, mtime time.Time, ok bool) {
	fp := filepath.Join(runDir, FollowupsFile)
	ffi, err := os.Lstat(fp)
	if err != nil || !ffi.Mode().IsRegular() {
		return Followups{}, time.Time{}, false
	}
	fu = cachedFollowups(fp, ffi)
	seenF[keyOf(fp, ffi)] = fu
	return fu, ffi.ModTime(), true
}

func runState(pr parsedRun, now time.Time) string {
	if pr.done {
		return "done"
	}
	return activeState(pr.updated, now)
}

func activeState(t, now time.Time) string {
	if now.Sub(t) < StaleAfterSecond*time.Second {
		return "active"
	}
	return "stale"
}

func replaceCaches(seenP map[cacheKey]parsedRun, seenF map[cacheKey]Followups, seenM map[cacheKey][]string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	progressCache = map[cacheKey]parsedRun{}
	followupCache = map[cacheKey]Followups{}
	mentionCache = seenM
	for k, v := range seenP {
		progressCache[k] = v
	}
	for k, v := range seenF {
		followupCache[k] = v
	}
}

func keyOf(path string, fi os.FileInfo) cacheKey {
	return cacheKey{path: path, mtime: fi.ModTime().UnixNano(), size: fi.Size()}
}

func cachedProgress(runID, path string, fi os.FileInfo) parsedRun {
	k := keyOf(path, fi)
	cacheMu.Lock()
	pr, ok := progressCache[k]
	cacheMu.Unlock()
	if ok {
		return pr
	}
	data := readTail(path, fi.Size(), MaxProgressTail)
	pr = parseProgress(runID, data)
	return pr
}

func cachedFollowups(path string, fi os.FileInfo) Followups {
	k := keyOf(path, fi)
	cacheMu.Lock()
	fu, ok := followupCache[k]
	cacheMu.Unlock()
	if ok {
		return fu
	}
	return countFollowups(readHead(path, MaxFollowupsLen), fi.Size() > MaxFollowupsLen)
}

func readTail(path string, size int64, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if size <= max {
		b, _ := io.ReadAll(io.LimitReader(f, max))
		return b
	}
	if _, err := f.Seek(size-max-1, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, max+1))
	if len(b) == 0 {
		return nil
	}
	if b[0] == '\n' {
		return b[1:]
	}
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[i+1:]
	}
	return nil
}

func readHead(path string, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, max))
	return b
}

func countFollowups(data []byte, truncated bool) Followups {
	if truncated {
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i]
		} else {
			data = nil
		}
	}
	var fu Followups
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, "· FIX-NOW · open") {
			fu.FixNowOpen++
		}
		if strings.Contains(line, "· BLOCKED ·") {
			fu.Blocked++
		}
		if strings.Contains(line, "· fixed ·") {
			fu.Fixed++
		}
	}
	return fu
}

func parseProgress(runID string, data []byte) parsedRun {
	acc := progressAcc{
		runID: runID,
		run:   Run{RunID: runID, PhasesSeen: []string{}},
		seen:  map[string]bool{},
		last:  map[[2]string]string{},
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		acc.addLine(line)
	}
	return acc.finish()
}

type progressAcc struct {
	pr            parsedRun
	runID         string
	run           Run
	seen          map[string]bool
	last          map[[2]string]string
	first, latest time.Time
}

func (a *progressAcc) addLine(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var ev Event
	if err := json.Unmarshal(line, &ev); err != nil || ev.RunID != a.runID {
		a.pr.skipped++
		return
	}
	ts, err := time.Parse(time.RFC3339, ev.TS)
	if err != nil {
		a.pr.skipped++
		return
	}
	a.apply(ev, ts)
}

func (a *progressAcc) apply(ev Event, ts time.Time) {
	if !a.pr.hasEvents || ts.Before(a.first) {
		a.first = ts
	}
	if !a.pr.hasEvents || !ts.Before(a.latest) {
		a.latest = ts
	}
	a.pr.hasEvents = true
	if ev.Done {
		a.pr.done = true
	}
	run := &a.run
	run.Phase, run.Gate, run.Verdict = ev.Phase, ev.Gate, ev.Verdict
	for dst, src := range map[*string]string{
		&run.TerminalSessionID: ev.TerminalSessionID,
		&run.AgentSessionID:    ev.AgentSessionID,
		&run.Cwd:               ev.Cwd,
		&run.Host:              ev.Host,
		&run.Goal:              ev.Goal,
	} {
		if src != "" {
			*dst = src
		}
	}
	a.seen[ev.Phase] = true
	if ev.Gate != "" && ev.Verdict != "" {
		a.last[[2]string{ev.Phase, ev.Gate}] = ev.Verdict
	}
}

func (a *progressAcc) finish() parsedRun {
	run := &a.run
	for _, p := range DefaultPhases {
		if a.seen[p.ID] {
			run.PhasesSeen = append(run.PhasesSeen, p.ID)
		}
		if p.ID == run.Phase {
			run.PhaseTitle = p.Title
		}
	}
	for _, v := range a.last {
		switch v {
		case VerdictPass:
			run.Gates.Pass++
		case VerdictFail:
			run.Gates.Fail++
		case VerdictBlocked:
			run.Gates.Blocked++
		}
	}
	run.StartedAt = a.first.UTC().Format(time.RFC3339)
	run.UpdatedAt = a.latest.UTC().Format(time.RFC3339)
	a.pr.run, a.pr.updated = *run, a.latest
	return a.pr
}
