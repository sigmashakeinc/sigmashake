package classes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const claudeTranscriptsName = "claude-transcripts"

const ClassClaudeTranscripts = claudeTranscriptsName

const (
	ClaudeTranscriptsAge = 7 * idleDay
	ctMemoryDir          = "memory"
)

var ctSessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var (
	ctTakeOpen = proc.TakeOpen
	ctArgv     = proc.ArgvText
	ctTerminal = ctReadTerminal
)

func ClaudeProjectsDirs(home string) []string {
	if home == "" || !filepath.IsAbs(home) {
		return nil
	}
	cands := []string{filepath.Join(home, ".claude", "projects")}
	accounts, _ := filepath.Glob(filepath.Join(home, ".sigmashake", "claude-accounts", "*", "projects"))
	var out []string
	for _, c := range append(cands, accounts...) {
		rp, err := filepath.EvalSymlinks(c)
		if err != nil || !isDir(rp) || slices.Contains(out, rp) {
			continue
		}
		out = append(out, rp)
	}
	slices.Sort(out)
	return out
}

func NewClaudeTranscripts() core.Class { return claudeTranscripts{} }

type claudeTranscripts struct{}

func (claudeTranscripts) Name() string { return claudeTranscriptsName }

func (claudeTranscripts) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	r, err := newSlRun(claudeTranscriptsName, ctx, g, o, enough)
	if err != nil {
		return core.Result{Class: claudeTranscriptsName}, err
	}
	if !o.OptedIn(claudeTranscriptsName) {
		return r.finish()
	}
	var roots []string
	for _, d := range ClaudeProjectsDirs(slBase(o.Home)) {
		if o.InVolume(d) {
			roots = append(roots, d)
		}
	}
	if len(roots) == 0 {
		return r.finish()
	}
	t := &ctRun{slRun: r, age: ClaudeTranscriptsAge}
	if why := t.loadSources(); why != "" {
		for _, d := range roots {
			r.keep(d, "the class removes nothing: "+why)
		}
		return r.finish()
	}
	for _, d := range roots {
		t.projects(d)
	}
	return r.finish()
}

type ctRun struct {
	*slRun
	age        time.Duration
	snap       *proc.Snapshot
	busy       *busyChecker
	argv, text string
	term       ctTerminalInfo
	encoded    []string
}

func (r *ctRun) loadSources() string {
	var err error
	r.busy = newBusyChecker(ctTakeOpen, r.o.DryRun)
	if ipGOOS == "windows" {
		r.snap = proc.NewSnapshot(nil)
	} else {
		if r.snap, err = ctTakeOpen(); err != nil {
			return "cannot list the processes: " + err.Error()
		}
		r.busy.snap, r.busy.snapDone = r.snap, true
	}
	argv, err := ctArgv()
	if err != nil {
		return "cannot read the arguments of the processes: " + err.Error()
	}
	r.term, err = ctTerminal(r.o.Home)
	if errors.Is(err, errTerminalAbsent) {
		if ctTerminalRunning(argv) {
			return "cannot read the SS Terminal sessions: " + err.Error() + ", but an SS Terminal or ssg serve process runs"
		}
		r.term, err = ctTerminalInfo{}, nil
	}
	if err != nil {
		return "cannot read the SS Terminal sessions: " + err.Error()
	}
	r.argv, r.text = strings.ToLower(argv), strings.ToLower(r.term.text)
	return ""
}

type ctSession struct {
	id         string
	jsonl, dir string
	newest     time.Time
}

func (s *ctSession) paths() []string {
	var out []string
	for _, p := range []string{s.jsonl, s.dir} {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *ctRun) projects(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		r.readErr(root, err)
		return
	}
	for _, e := range entries {
		if r.stop() {
			return
		}
		if e.IsDir() {
			r.project(filepath.Join(root, e.Name()))
		}
	}
}

func (r *ctRun) project(sp string) {
	entries, err := os.ReadDir(sp)
	if err != nil {
		r.readErr(sp, err)
		return
	}
	sessions, memory, others := ctSessions(sp, entries)
	whys := make(map[string]string, len(sessions))
	all := !memory && others == 0 && len(sessions) > 0
	var newest time.Time
	for _, s := range sessions {
		whys[s.id] = r.sessionWhy(filepath.Base(sp), s)
		all = all && whys[s.id] == ""
		newest = maxTime(newest, s.newest)
	}
	if all && r.projectLiveWhy(filepath.Base(sp)) == "" && r.g.VetTree(r.ctx, sp, nil) == nil {
		r.removeTree(claudeTranscriptsName, sp, fmt.Sprintf("every session idle for %s or more, and no memory dir", r.age), newest, nil)
		return
	}
	for _, s := range sessions {
		if r.stop() {
			return
		}
		if whys[s.id] != "" {
			for _, p := range s.paths() {
				r.keep(p, whys[s.id])
			}
			continue
		}
		r.removeSession(s)
	}
}

func ctSessions(sp string, entries []os.DirEntry) (sessions []*ctSession, memory bool, others int) {
	byID := map[string]*ctSession{}
	for _, e := range entries {
		name := e.Name()
		if name == ctMemoryDir {
			memory = true
			continue
		}
		id, isFile := strings.CutSuffix(name, ".jsonl")
		if !ctSessionID.MatchString(id) || (isFile && !e.Type().IsRegular()) || (!isFile && !e.IsDir()) {
			others++
			continue
		}
		id = strings.ToLower(id)
		s := byID[id]
		if s == nil {
			s = &ctSession{id: id}
			byID[id] = s
			sessions = append(sessions, s)
		}
		if isFile {
			s.jsonl = filepath.Join(sp, name)
		} else {
			s.dir = filepath.Join(sp, name)
		}
	}
	return sessions, memory, others
}

func (r *ctRun) sessionWhy(slug string, s *ctSession) string {
	if r.canceled {
		return "the class stopped after an in-use check that could not restore a session"
	}
	switch {
	case strings.Contains(r.text, s.id):
		return "an SS Terminal session names it"
	case strings.Contains(r.argv, s.id):
		return "a process has it in its arguments"
	case r.noIDWhy(slug):
		return "an SS Terminal claude session with no session id works in this project, and it could resume this session"
	}
	for _, p := range s.paths() {
		why, _, stuck := r.busy.why(p)
		if stuck != nil {
			r.fail(p, stuck)
			r.canceled = true
			return "the in-use check could not restore it: " + stuck.Error()
		}
		if why != "" {
			return "a process has it open or works inside it (" + why + ")"
		}
	}
	var newest time.Time
	for _, p := range s.paths() {
		scan, err := scanTranscript(p, r.now, r.age)
		switch {
		case err != nil:
			return "cannot read the whole session: " + err.Error()
		case scan.memory != "":
			return "a memory dir is inside: " + scan.memory
		case scan.recent:
			return fmt.Sprintf("changed in the last %s", r.age)
		}
		newest = maxTime(newest, scan.newest)
	}
	s.newest = newest
	return ""
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func ctEncode(p string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			return c
		case c >= 'A' && c <= 'Z':
			return c + 'a' - 'A'
		}
		return '-'
	}, p)
}

func (r *ctRun) noIDWhy(slug string) bool {
	s := ctEncode(slug)
	for _, cwd := range r.term.noID {
		if strings.HasPrefix(ctEncode(cwd), s) {
			return true
		}
	}
	return false
}

func (r *ctRun) projectLiveWhy(slug string) string {
	if ipGOOS == "windows" {
		return "diskd cannot list the working dirs of processes on windows, so a whole project dir stays"
	}
	s := ctEncode(slug)
	for _, cwd := range r.term.cwds {
		if strings.HasPrefix(ctEncode(cwd), s) {
			return "an SS Terminal session has its cwd in this project"
		}
	}
	if r.encoded == nil {
		r.encoded = []string{}
		r.snap.Any(func(p string) bool {
			r.encoded = append(r.encoded, ctEncode(p))
			return false
		})
	}
	for _, e := range r.encoded {
		if strings.HasPrefix(e, s) {
			return "a process works in this project"
		}
	}
	return ""
}

func (r *ctRun) removeSession(s *ctSession) {
	for _, p := range s.paths() {
		if verr := r.g.VetTree(r.ctx, p, nil); verr != nil {
			r.account(p, "", 0, verr)
			for _, q := range s.paths() {
				if q != p {
					r.keep(q, "the Guard keeps the other part of the session")
				}
			}
			return
		}
	}
	for _, p := range s.paths() {
		r.removeTree(claudeTranscriptsName, p, fmt.Sprintf("session idle for %s or more", r.age), s.newest, nil)
	}
}

type transcriptScan struct {
	recent bool
	newest time.Time
	memory string
}

func scanTranscript(p string, now time.Time, age time.Duration) (transcriptScan, error) {
	var s transcriptScan
	err := filepath.WalkDir(p, func(q string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if recent(info, now, age, false) {
			s.recent = true
			return filepath.SkipAll
		}
		s.newest = maxTime(s.newest, info.ModTime())
		if d.Name() == ctMemoryDir {
			s.memory = q
			return filepath.SkipAll
		}
		return nil
	})
	return s, err
}

type ctTerminalInfo struct {
	text       string
	cwds, noID []string
}

var errTerminalAbsent = errors.New("the SS Terminal state dir does not exist")

const (
	ctSwitchFile      = "disk-cleanup.json"
	ctSwitchTmpPrefix = ctSwitchFile + "."
	ctSwitchTmpSuffix = ".tmp"
)

func ctOnlyDiskdFiles(entries []os.DirEntry) bool {
	if len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		own := n == ctSwitchFile ||
			(len(n) > len(ctSwitchTmpPrefix)+len(ctSwitchTmpSuffix) && strings.HasPrefix(n, ctSwitchTmpPrefix) && strings.HasSuffix(n, ctSwitchTmpSuffix))
		if !own || !e.Type().IsRegular() {
			return false
		}
	}
	return true
}

func ctPathMissing(path string) (bool, error) {
	for p := path; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		switch {
		case err == nil:
			if p == path {
				if fi.Mode()&fs.ModeSymlink != 0 {
					if _, serr := os.Stat(p); serr != nil {
						return false, fmt.Errorf("the symlink %s has no target: %w", p, serr)
					}
				}
				return false, nil
			}
			target, serr := os.Stat(p)
			if serr != nil {
				return false, fmt.Errorf("the symlink %s has no target: %w", p, serr)
			}
			if !target.IsDir() {
				return false, fmt.Errorf("%s is not a dir", p)
			}
			return true, nil
		case wtMissing(err):
			if filepath.Dir(p) == p {
				return true, nil
			}
		default:
			return false, fmt.Errorf("look at %s: %w", p, err)
		}
	}
}

func ctReadTerminal(home string) (ctTerminalInfo, error) {
	var info ctTerminalInfo
	var texts []string
	for _, dir := range wtDataDirs(home) {
		state := filepath.Join(dir, "terminal")
		if missing, err := ctPathMissing(state); err != nil {
			return ctTerminalInfo{}, fmt.Errorf("look at the terminal state dir: %w", err)
		} else if missing {
			continue
		}
		if fi, err := os.Lstat(state); err == nil && fi.IsDir() {
			entries, err := os.ReadDir(state)
			if err != nil {
				return ctTerminalInfo{}, fmt.Errorf("list the terminal state dir: %w", err)
			}
			if ctOnlyDiskdFiles(entries) {
				continue
			}
		}
		path := filepath.Join(state, "workspaces.json")
		data, err := os.ReadFile(path)
		if wtMissing(err) {
			data, err = os.ReadFile(path + ".bak")
			if wtMissing(err) {
				return ctTerminalInfo{}, fmt.Errorf("the terminal state dir %s has no manifest, so diskd cannot tell which sessions are live", state)
			}
		}
		if err != nil {
			return ctTerminalInfo{}, fmt.Errorf("read the terminal manifest: %w", err)
		}
		if err := info.add(data); err != nil {
			return ctTerminalInfo{}, err
		}
		texts = append(texts, string(data))
	}
	if len(texts) == 0 {
		return ctTerminalInfo{}, errTerminalAbsent
	}
	info.text = strings.Join(texts, "\n")
	return info, nil
}

func ctTerminalRunning(argv string) bool {
	for _, line := range strings.Split(strings.ToLower(argv), "\n") {
		if strings.Contains(line, "ss terminal") {
			return true
		}
		words := strings.Fields(line)
		for i, w := range words {
			w = strings.Trim(w, `"'`)
			base := w[strings.LastIndexAny(w, `/\`)+1:]
			base = strings.TrimSuffix(strings.Trim(base, `"'`), ".exe")
			switch {
			case strings.Contains(base, "sigmashake-terminal"), strings.Contains(base, "ss-terminal"), strings.Contains(base, "ssterminal"):
				return true
			case (base == "ssg" || strings.HasPrefix(base, "ssg-")) && slices.Contains(words[i+1:], "serve"):
				return true
			}
		}
	}
	return false
}

func (t *ctTerminalInfo) add(data []byte) error {
	var mf struct {
		Version    int `json:"version"`
		Workspaces []struct {
			Sessions []struct {
				Cwd            string `json:"cwd"`
				Agent          string `json:"agent"`
				AgentSessionID string `json:"agentSessionId"`
				RestoreCommand string `json:"restoreCommand"`
			} `json:"sessions"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return fmt.Errorf("parse the terminal manifest: %w", err)
	}
	if mf.Version < 1 {
		return fmt.Errorf("the terminal manifest has version %d, and diskd knows version 1 or later", mf.Version)
	}
	for _, ws := range mf.Workspaces {
		for _, s := range ws.Sessions {
			if s.Cwd == "" {
				continue
			}
			t.cwds = append(t.cwds, s.Cwd)
			claude := strings.EqualFold(s.Agent, "claude") || strings.Contains(s.RestoreCommand, "claude")
			if claude && s.AgentSessionID == "" {
				t.noID = append(t.noID, s.Cwd)
			}
		}
	}
	return nil
}
