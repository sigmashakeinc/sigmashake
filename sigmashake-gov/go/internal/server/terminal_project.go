package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	terminalProjectTailBytes = 64 << 10
	terminalProjectSeedBytes = 1 << 20
	terminalProjectCallMax   = 32
	terminalProjectCacheMax  = 1024
)

var terminalProjectRe = lazyRe(`^sigmashake-[a-z0-9]+(-[a-z0-9]+)*$`)

var terminalProjectPathKeys = []string{"file_path", "path", "notebook_path", "workdir"}

func terminalSubProject(name string) string {
	if name == "sigmashake-mono" || !terminalProjectRe().MatchString(name) {
		return ""
	}
	return name
}

type terminalProjectHit struct {
	size    int64
	mtime   time.Time
	readAt  time.Time
	project string
}

var terminalProjectCache struct {
	mu sync.Mutex
	m  map[string]terminalProjectHit
}

var terminalProjectTail = readTranscriptTail

var terminalProjectSeed = func(path string, size int64) ([]byte, bool) {
	return readTranscriptTailN(path, size, terminalProjectSeedBytes)
}

func readTranscriptTail(path string, size int64) []byte {
	buf, _ := readTranscriptTailN(path, size, terminalProjectTailBytes)
	return buf
}

func readTranscriptTailN(path string, size, limit int64) (buf []byte, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	off := size - limit
	if off < 0 {
		off = 0
	}
	buf, err = io.ReadAll(io.NewSectionReader(f, off, size-off))
	if err != nil {
		return nil, false
	}
	if off > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil, true
		}
		buf = buf[i+1:]
	}
	return buf, true
}

type transcriptLine struct {
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type transcriptToolUse struct {
	Type  string                     `json:"type"`
	Input map[string]json.RawMessage `json:"input"`
}

func transcriptProject(tail []byte, callMax int) string {
	lines := bytes.Split(tail, []byte{'\n'})
	calls := 0
	for i := len(lines) - 1; i >= 0 && calls < callMax; i-- {
		if !bytes.Contains(lines[i], []byte(`"tool_use"`)) {
			continue
		}
		var ln transcriptLine
		if json.Unmarshal(lines[i], &ln) != nil {
			continue
		}
		var blocks []transcriptToolUse
		if json.Unmarshal(ln.Message.Content, &blocks) != nil {
			continue
		}
		for j := len(blocks) - 1; j >= 0 && calls < callMax; j-- {
			if blocks[j].Type != "tool_use" {
				continue
			}
			calls++
			if p := terminalSubProject(agentthreads.DeriveProject(appendToolValues(nil, blocks[j].Input)...)); p != "" {
				return p
			}
		}
	}
	return ""
}

func appendToolValues(out []string, in map[string]json.RawMessage) []string {
	str := func(key string) string {
		var s string
		if json.Unmarshal(in[key], &s) != nil {
			return ""
		}
		return s
	}
	for _, k := range terminalProjectPathKeys {
		if s := str(k); s != "" {
			out = append(out, s)
		}
	}
	return append(out, strings.Fields(str("command"))...)
}

const (
	terminalTranscriptTTL     = 30 * time.Second
	terminalTranscriptMissTTL = 5 * time.Second
	terminalTranscriptMax     = 256
)

type terminalTranscriptHit struct {
	path string
	at   time.Time
}

var terminalTranscriptCache struct {
	mu sync.Mutex
	m  map[string]terminalTranscriptHit
}

func terminalTranscriptReset() {
	terminalTranscriptCache.mu.Lock()
	terminalTranscriptCache.m = nil
	terminalTranscriptCache.mu.Unlock()
}

func terminalTranscriptScan(conv string) string {
	if !terminal.ValidAgentSessionID(conv) {
		return ""
	}
	seen := map[string]bool{}
	files := map[string]bool{}
	for _, d := range attentionClaudeDirs() {
		projects, err := filepath.EvalSymlinks(filepath.Join(d.path, "projects"))
		if err != nil || seen[projects] {
			continue
		}
		seen[projects] = true
		entries, err := os.ReadDir(projects)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(projects, e.Name(), conv+".jsonl")
			if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if real, err := filepath.EvalSymlinks(p); err == nil {
				files[real] = true
			}
		}
	}
	if len(files) != 1 {
		return ""
	}
	for real := range files {
		return real
	}
	return ""
}

func terminalTranscriptPath(conv string) string {
	now := hostStatusNow()
	c := &terminalTranscriptCache
	c.mu.Lock()
	h, ok := c.m[conv]
	c.mu.Unlock()
	if ok {
		age := now.Sub(h.at)
		if h.path == "" && age >= 0 && age < terminalTranscriptMissTTL {
			return ""
		}
		if h.path != "" && age >= 0 && age < terminalTranscriptTTL {
			if _, err := os.Stat(h.path); err == nil {
				return h.path
			}
		}
	}
	path := terminalTranscriptScan(conv)
	c.mu.Lock()
	if _, present := c.m[conv]; c.m == nil || (!present && len(c.m) >= terminalTranscriptMax) {
		c.m = map[string]terminalTranscriptHit{}
	}
	c.m[conv] = terminalTranscriptHit{path: path, at: now}
	c.mu.Unlock()
	return path
}

const terminalProjectMinAge = 2 * time.Second

func terminalProjectFresh(h terminalProjectHit, fi os.FileInfo, now time.Time) bool {
	if h.size == fi.Size() && h.mtime.Equal(fi.ModTime()) {
		return true
	}
	if fi.ModTime().Before(h.mtime) {
		return false
	}
	age := now.Sub(h.readAt)
	return age >= 0 && age < terminalProjectMinAge
}

func terminalActivityProject(conv string) string {
	path := terminalTranscriptPath(conv)
	if path == "" {
		return ""
	}
	c := &terminalProjectCache
	c.mu.Lock()
	h, ok := c.m[path]
	c.mu.Unlock()
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	now := hostStatusNow()
	if ok && terminalProjectFresh(h, fi, now) {
		return h.project
	}
	project := transcriptProject(terminalProjectTail(path, fi.Size()), terminalProjectCallMax)
	if project == "" && !ok && fi.Size() > terminalProjectTailBytes {
		buf, read := terminalProjectSeed(path, fi.Size())
		if !read {
			return ""
		}
		project = transcriptProject(buf, math.MaxInt)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, present := c.m[path]
	if present && cur != h && (cur.size > fi.Size() || cur.mtime.After(fi.ModTime())) {
		return cur.project
	}
	if project == "" && present && fi.Size() >= cur.size && !fi.ModTime().Before(cur.mtime) {
		project = cur.project
	}
	if c.m == nil || (!present && len(c.m) >= terminalProjectCacheMax) {
		c.m = map[string]terminalProjectHit{}
	}
	c.m[path] = terminalProjectHit{size: fi.Size(), mtime: fi.ModTime(), readAt: now, project: project}
	return project
}

func fillSessionProject(row *terminalSessionJSON, liveCwd func() string) {
	if row.Agent == "claude" || row.LiveAgent == "claude" {
		if p := terminalActivityProject(row.AgentSessionID); p != "" {
			row.Project, row.ProjectSource = p, "activity"
			return
		}
	}
	cwd := row.Cwd
	if !row.Dormant {
		if c := liveCwd(); c != "" {
			cwd = c
		}
	}
	if cwd == "" {
		return
	}
	if p := agentthreads.DeriveProject(cwd); p != "unknown" && p != "sigmashake-mono" {
		row.Project, row.ProjectSource = p, "cwd"
	}
}

type projectJob struct {
	Gate    string `json:"gate"`
	Role    string `json:"role"`
	Label   string `json:"label"`
	Term    string `json:"term"`
	Project string `json:"project,omitempty"`
}

type projectActivity struct {
	Jobs        []projectJob `json:"jobs"`
	Claims      []hostClaim  `json:"claims"`
	ClaimsStale bool         `json:"claimsStale"`
}

var projectActivityGates = []string{"build", "test", "push"}

func projectActivityPeek(now time.Time) projectActivity {
	jobs := []projectJob{}
	hostGateMemory.mu.Lock()
	for _, name := range projectActivityGates {
		m, ok := hostGateMemory.last[name]
		if !ok || now.Sub(m.at) > hostGateStaleMax {
			continue
		}
		part := make([]projectJob, 0, len(m.gate.Sessions))
		for _, s := range m.gate.Sessions {
			part = append(part, projectJob{Gate: name, Role: s.Role, Label: s.Label, Term: s.Term, Project: s.Project})
		}
		sort.SliceStable(part, func(i, j int) bool {
			a, b := part[i], part[j]
			switch {
			case a.Role != b.Role:
				return a.Role < b.Role
			case a.Label != b.Label:
				return a.Label < b.Label
			case a.Term != b.Term:
				return a.Term < b.Term
			}
			return a.Project < b.Project
		})
		jobs = append(jobs, part...)
	}
	hostGateMemory.mu.Unlock()
	claims, stale := hostClaimsPeek(now)
	return projectActivity{Jobs: jobs, Claims: claims, ClaimsStale: stale}
}

const projectActivityRefreshGap = 10 * time.Second

var projectActivityRefreshState struct {
	mu   sync.Mutex
	at   time.Time
	busy bool
}

var projectActivityRefresh = func(r *Router) {
	if testing.Testing() {
		return
	}
	projectActivityRefreshWork(r)
}

func projectActivityRefreshWork(r *Router) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); hostClaimsRefresh() }()
	go func() {
		defer wg.Done()
		v, _ := hostStatusCoalescers.LoadOrStore(r, newHostStatusCoalescer())
		v.(*factoryChecksCoalescer).doStale(computeHostStatus, hostStatusStaleMax)
	}()
	wg.Wait()
}

func (r *Router) projectActivityFor(req *http.Request) projectActivity {
	if isRemoteListenerRequest(req) {
		return projectActivity{Jobs: []projectJob{}, Claims: []hostClaim{}, ClaimsStale: true}
	}
	r.kickProjectActivity()
	return projectActivityPeek(hostStatusNow())
}

func (r *Router) kickProjectActivity() {
	now := hostStatusNow()
	st := &projectActivityRefreshState
	st.mu.Lock()
	if st.busy || (!st.at.IsZero() && now.Sub(st.at) < projectActivityRefreshGap) {
		st.mu.Unlock()
		return
	}
	st.busy, st.at = true, now
	st.mu.Unlock()
	release := func() {
		st.mu.Lock()
		st.busy = false
		st.mu.Unlock()
	}
	if !r.tokenomicsGo(func(context.Context) {
		defer release()
		defer func() {
			if v := recover(); v != nil {
				log.Printf("[terminal/project] refresh panic: %v", v)
			}
		}()
		projectActivityRefresh(r)
	}) {
		release()
	}
}
