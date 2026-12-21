package sessions

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	tailSize = 8 * 1024

	DefaultMaxIdle = 24 * time.Hour

	startSlack = 60 * time.Second
)

type Finder struct {
	projectsDir string
	MaxIdle     time.Duration
	now         func() time.Time

	procStart func(pid int) (time.Time, bool)

	unsupported []vmodel.Unsupported

	tailMu    sync.Mutex
	tails     map[string]tailEntry
	tailReads int
}

type tailEntry struct {
	size  int64
	mtime time.Time
	cwd   string
	ts    time.Time
}

func (f *Finder) WithUnsupported(u []vmodel.Unsupported) *Finder {
	f.unsupported = u
	return f
}

func (f *Finder) supports(key string) bool {
	return vmodel.Host{Unsupported: f.unsupported}.Supports(key)
}

func New() *Finder {
	return &Finder{
		projectsDir: defaultProjectsDir(),
		MaxIdle:     DefaultMaxIdle,
		now:         time.Now,
		procStart:   newProcStartReader(),
		unsupported: vmodel.PlatformUnsupported(runtime.GOOS),
	}
}

func defaultProjectsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects")
}

func NewWithDir(projectsDir string) *Finder {
	return &Finder{
		projectsDir: projectsDir,
		MaxIdle:     DefaultMaxIdle,
		now:         time.Now,
	}
}

type matchResult struct {
	roots      []vmodel.Proc
	confidence vmodel.Confidence
}

func (f *Finder) Find(procs []vmodel.Proc) ([]vmodel.Session, error) {
	raw, err := f.discoverSessions()
	if err != nil {
		return nil, err
	}
	matched := make(map[int]*matchResult, len(raw))
	cwdOK := f.supports(vmodel.MetricProcCwd)
	var claude []vmodel.Proc
	if f.supports(vmodel.MetricProcCmdline) {
		claude = claudeProcs(procs)
	} else {
		claude = claudeProcsByComm(procs)
	}
	if cwdOK {
		matchResume(raw, claude, matched)
		f.matchRecency(raw, claude, matched)
	} else {
		matchResumeAt(raw, claude, matched, vmodel.ConfLow)
		f.matchUnambiguous(raw, claude, matched)
	}

	owned := ownedIndex(procs, matched)
	procByPID := make(map[int]vmodel.Proc, len(procs))
	for _, p := range procs {
		procByPID[p.PID] = p
	}

	now := f.now()
	out := make([]vmodel.Session, 0, len(raw))
	for i, rs := range raw {
		s := aggregateSession(rs, matched[i], procByPID, owned)
		if !s.Matched && f.MaxIdle > 0 && now.Sub(rs.lastActivity) > f.MaxIdle {
			continue
		}
		out = append(out, s)
	}

	sort.Slice(out, func(i, j int) bool {
		ci, cj := confidenceRank(out[i].Confidence), confidenceRank(out[j].Confidence)
		if ci != cj {
			return ci > cj
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out, nil
}

func claudeProcs(procs []vmodel.Proc) []vmodel.Proc {
	var out []vmodel.Proc
	for _, p := range procs {
		if looksLikeClaude(p.Cmdline) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

const winClaudeImage = "claude.exe"

func claudeProcsByComm(procs []vmodel.Proc) []vmodel.Proc {
	byPID := make(map[int]vmodel.Proc, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	var out []vmodel.Proc
	for _, p := range procs {
		if p.Comm == winClaudeImage && !hasClaudeAncestor(p, byPID) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func hasClaudeAncestor(p vmodel.Proc, byPID map[int]vmodel.Proc) bool {
	seen := map[int]struct{}{p.PID: {}}
	for {
		parent, ok := byPID[p.PPID]
		if !ok {
			return false
		}
		if _, loop := seen[parent.PID]; loop {
			return false
		}
		if parent.Comm == winClaudeImage {
			return true
		}
		seen[parent.PID] = struct{}{}
		p = parent
	}
}

func matchResume(raw []rawSession, claude []vmodel.Proc, matched map[int]*matchResult) {
	matchResumeAt(raw, claude, matched, vmodel.ConfHigh)
}

func matchResumeAt(raw []rawSession, claude []vmodel.Proc, matched map[int]*matchResult, conf vmodel.Confidence) {
	byID := make(map[string]int, len(raw))
	for i, rs := range raw {
		byID[rs.sessionID] = i
	}
	for _, p := range claude {
		uuid := resumeUUID(p.Cmdline)
		if uuid == "" {
			continue
		}
		i, ok := byID[uuid]
		if !ok || matched[i] != nil {
			continue
		}
		matched[i] = &matchResult{roots: []vmodel.Proc{p}, confidence: conf}
	}
}

func (f *Finder) matchUnambiguous(raw []rawSession, claude []vmodel.Proc, matched map[int]*matchResult) {
	p, ok := soleProcWithoutResume(claude)
	if !ok {
		return
	}
	free := f.soleFreeSession(raw, p, matched)
	if free < 0 {
		return
	}
	matched[free] = &matchResult{roots: []vmodel.Proc{p}, confidence: vmodel.ConfLow}
}

func soleProcWithoutResume(claude []vmodel.Proc) (vmodel.Proc, bool) {
	var cands []vmodel.Proc
	for _, p := range claude {
		if resumeUUID(p.Cmdline) == "" {
			cands = append(cands, p)
		}
	}
	if len(cands) != 1 {
		return vmodel.Proc{}, false
	}
	return cands[0], true
}

func (f *Finder) soleFreeSession(raw []rawSession, p vmodel.Proc, matched map[int]*matchResult) int {
	var start time.Time
	var known bool
	if f.procStart != nil {
		start, known = f.procStart(p.PID)
	}
	now := f.now()
	free := -1
	for i, rs := range raw {
		if matched[i] != nil {
			continue
		}
		if f.MaxIdle > 0 && now.Sub(rs.lastActivity) > f.MaxIdle {
			continue
		}
		if known && rs.lastActivity.Before(start.Add(-startSlack)) {
			continue
		}
		if free >= 0 {
			return -1
		}
		free = i
	}
	return free
}

type pass2Proc struct {
	proc  vmodel.Proc
	start time.Time
	known bool
	elig  []int
}

func (f *Finder) matchRecency(raw []rawSession, claude []vmodel.Proc, matched map[int]*matchResult) {
	cands := f.pass2Procs(raw, claude, matched)
	contenders := make(map[int]int)
	for _, c := range cands {
		for _, i := range c.elig {
			contenders[i]++
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.known != b.known {
			return a.known
		}
		return a.known && a.start.After(b.start)
	})
	for _, c := range cands {
		best := newestFree(raw, c.elig, matched)
		if best < 0 {
			continue
		}
		matched[best] = &matchResult{
			roots:      []vmodel.Proc{c.proc},
			confidence: pass2Confidence(c, contenders[best], f.procStart != nil),
		}
	}
}

func (f *Finder) pass2Procs(raw []rawSession, claude []vmodel.Proc, matched map[int]*matchResult) []pass2Proc {
	var out []pass2Proc
	for _, p := range claude {
		if p.Cwd == "" || resumeUUID(p.Cmdline) != "" {
			continue
		}
		c := pass2Proc{proc: p}
		if f.procStart != nil {
			c.start, c.known = f.procStart(p.PID)
		}
		c.elig = eligibleSessions(raw, c, matched)
		out = append(out, c)
	}
	return out
}

func eligibleSessions(raw []rawSession, c pass2Proc, matched map[int]*matchResult) []int {
	var elig []int
	for i, rs := range raw {
		if matched[i] != nil || !isCwdDescendant(c.proc.Cwd, rs.cwd) {
			continue
		}
		if c.known && rs.lastActivity.Before(c.start.Add(-startSlack)) {
			continue
		}
		elig = append(elig, i)
	}
	return elig
}

func newestFree(raw []rawSession, elig []int, matched map[int]*matchResult) int {
	best := -1
	for _, i := range elig {
		if matched[i] != nil {
			continue
		}
		if best < 0 || raw[i].lastActivity.After(raw[best].lastActivity) {
			best = i
		}
	}
	return best
}

func pass2Confidence(c pass2Proc, contenders int, startCheck bool) vmodel.Confidence {
	if contenders > 1 {
		return vmodel.ConfLow
	}
	if startCheck && (!c.known || len(c.elig) != 1) {
		return vmodel.ConfLow
	}
	return vmodel.ConfHigh
}

func ownedIndex(procs []vmodel.Proc, matched map[int]*matchResult) map[int][]vmodel.Proc {
	roots := make(map[int]struct{}, len(matched))
	for _, mr := range matched {
		for _, r := range mr.roots {
			roots[r.PID] = struct{}{}
		}
	}
	return pruneRoots(buildChildIndex(procs), roots)
}

func aggregateSession(rs rawSession, mr *matchResult, procByPID map[int]vmodel.Proc, owned map[int][]vmodel.Proc) vmodel.Session {
	s := vmodel.Session{
		SessionID:    rs.sessionID,
		ProjectSlug:  rs.slug,
		Cwd:          rs.cwd,
		LastActivity: rs.lastActivity,
		Confidence:   vmodel.ConfNone,
	}
	if mr == nil {
		return s
	}
	pids := collectSubtrees(mr.roots, owned)
	s.Matched = true
	s.PIDs = pids
	s.ProcCount = len(pids)
	s.Confidence = mr.confidence
	for _, pid := range pids {
		if p, ok := procByPID[pid]; ok {
			s.CPUPct += p.CPUPct
			s.RSSMB += p.RSSMB
		}
	}
	return s
}

func resumeUUID(cmdline string) string {
	fields := strings.Fields(cmdline)
	for i, f := range fields {
		for _, flag := range idFlags {
			if f == flag && i+1 < len(fields) && isUUID(fields[i+1]) {
				return fields[i+1]
			}
			if v, ok := strings.CutPrefix(f, flag+"="); ok && isUUID(v) {
				return v
			}
		}
	}
	return ""
}

func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	_, err := hex.DecodeString(s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:])
	return err == nil
}

var idFlags = []string{"--resume", "--session-id"}

type rawSession struct {
	sessionID    string
	slug         string
	cwd          string
	lastActivity time.Time
}

func (f *Finder) discoverSessions() ([]rawSession, error) {
	slugEntries, err := os.ReadDir(f.projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	f.tailMu.Lock()
	defer f.tailMu.Unlock()
	prev := f.tails
	f.tails = make(map[string]tailEntry, len(prev))

	var out []rawSession
	for _, slugEntry := range slugEntries {
		if !slugEntry.IsDir() {
			continue
		}
		out = f.discoverSlug(out, slugEntry.Name(), prev)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].slug != out[j].slug {
			return out[i].slug < out[j].slug
		}
		return out[i].sessionID < out[j].sessionID
	})

	return out, nil
}

func (f *Finder) discoverSlug(out []rawSession, slug string, prev map[string]tailEntry) []rawSession {
	slugDir := filepath.Join(f.projectsDir, slug)
	fileEntries, err := os.ReadDir(slugDir)
	if err != nil {
		return out
	}
	for _, fe := range fileEntries {
		if fe.IsDir() || !strings.HasSuffix(fe.Name(), ".jsonl") {
			continue
		}
		out = append(out, f.sessionFromFile(slug, slugDir, fe, prev))
	}
	return out
}

func (f *Finder) sessionFromFile(slug, slugDir string, fe os.DirEntry, prev map[string]tailEntry) rawSession {
	filePath := filepath.Join(slugDir, fe.Name())
	fi, infoErr := fe.Info()
	cwd, ts := f.tailOf(filePath, fi, infoErr, prev)

	if ts.IsZero() && infoErr == nil {
		ts = fi.ModTime()
	}
	return rawSession{
		sessionID:    strings.TrimSuffix(fe.Name(), ".jsonl"),
		slug:         slug,
		cwd:          cwd,
		lastActivity: ts,
	}
}

func (f *Finder) tailOf(path string, fi os.FileInfo, infoErr error, prev map[string]tailEntry) (string, time.Time) {
	if infoErr == nil {
		if e, ok := prev[path]; ok && e.size == fi.Size() && e.mtime.Equal(fi.ModTime()) {
			f.tails[path] = e
			return e.cwd, e.ts
		}
	}
	cwd, ts := readLastLine(path)
	f.tailReads++
	if infoErr == nil {
		f.tails[path] = tailEntry{size: fi.Size(), mtime: fi.ModTime(), cwd: cwd, ts: ts}
	}
	return cwd, ts
}

func readLastLine(path string) (cwd string, ts time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return
	}
	start := size - tailSize
	if start < 0 {
		start = 0
	}
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		return
	}

	buf, err := io.ReadAll(f)
	if err != nil {
		return
	}

	cwd, ts, _ = parseLastLine(buf)
	return
}

func parseLastLine(buf []byte) (cwd string, ts time.Time, ok bool) {
	scanner := bufio.NewScanner(bytes.NewReader(buf))
	var lines [][]byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) > 0 {
			cp := make([]byte, len(line))
			copy(cp, line)
			lines = append(lines, cp)
		}
	}
	if len(lines) == 0 {
		return
	}

	cwdFound := false
	tsFound := false
	for i := len(lines) - 1; i >= 0; i-- {
		if cwdFound && tsFound {
			break
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(lines[i], &obj); err != nil {
			continue
		}
		if !cwdFound {
			if v, exists := obj["cwd"]; exists {
				var candidate string
				if json.Unmarshal(v, &candidate) == nil && candidate != "" {
					cwd = candidate
					cwdFound = true
				}
			}
		}
		if !tsFound {
			if v, exists := obj["timestamp"]; exists {
				var tsStr string
				if json.Unmarshal(v, &tsStr) == nil && tsStr != "" {
					if t, err := time.Parse(time.RFC3339Nano, tsStr); err == nil {
						ts = t
						tsFound = true
					}
				}
			}
		}
	}

	if cwd != "" || !ts.IsZero() {
		ok = true
	}
	return
}

func isCwdDescendant(child, parent string) bool {
	if child == "" || parent == "" {
		return false
	}
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)

	if child == parent {
		return true
	}
	parentWithSlash := parent + string(filepath.Separator)
	return strings.HasPrefix(child, parentWithSlash)
}

func looksLikeClaude(cmdline string) bool {
	fields := strings.Fields(cmdline)
	if len(fields) == 0 {
		return false
	}
	exe := filepath.Base(fields[0])
	if isClaudeName(exe) || isVersionedClaude(fields[0]) {
		return true
	}
	switch exe {
	case "node", "nodejs", "bun":
	default:
		return false
	}
	for _, arg := range fields[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		return isClaudeEntry(arg)
	}
	return false
}

func isVersionedClaude(path string) bool {
	versions := filepath.Dir(path)
	return filepath.Base(versions) == "versions" &&
		filepath.Base(filepath.Dir(versions)) == "claude"
}

func isClaudeName(base string) bool {
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		base = strings.ToLower(base[:len(base)-4])
	}
	return base == "claude" || base == "claude-code"
}

func isClaudeEntry(path string) bool {
	base := filepath.Base(path)
	if isClaudeName(base) {
		return true
	}
	return (base == "cli.js" || base == "cli.mjs") &&
		strings.Contains(filepath.ToSlash(path), "/claude-code/")
}

func pruneRoots(childIndex map[int][]vmodel.Proc, roots map[int]struct{}) map[int][]vmodel.Proc {
	out := make(map[int][]vmodel.Proc, len(childIndex))
	for ppid, kids := range childIndex {
		kept := make([]vmodel.Proc, 0, len(kids))
		for _, k := range kids {
			if _, isRoot := roots[k.PID]; !isRoot {
				kept = append(kept, k)
			}
		}
		out[ppid] = kept
	}
	return out
}

func unknownProcStart(pid int) (time.Time, bool) {
	return time.Time{}, false
}

func parseStatStart(stat string) (uint64, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	rest := strings.Fields(stat[i+1:])
	if len(rest) < 20 {
		return 0, false
	}
	v, err := strconv.ParseUint(rest[19], 10, 64)
	return v, err == nil
}

func parseBtime(stat string) (int64, bool) {
	for _, line := range strings.Split(stat, "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func buildChildIndex(procs []vmodel.Proc) map[int][]vmodel.Proc {
	idx := make(map[int][]vmodel.Proc, len(procs))
	for _, p := range procs {
		idx[p.PPID] = append(idx[p.PPID], p)
	}
	return idx
}

func collectSubtrees(roots []vmodel.Proc, childIndex map[int][]vmodel.Proc) []int {
	seen := make(map[int]struct{}, len(roots)*4)
	queue := make([]vmodel.Proc, 0, len(roots)*4)
	for _, r := range roots {
		if _, dup := seen[r.PID]; !dup {
			seen[r.PID] = struct{}{}
			queue = append(queue, r)
		}
	}

	var pids []int
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		pids = append(pids, cur.PID)
		for _, child := range childIndex[cur.PID] {
			if _, dup := seen[child.PID]; !dup {
				seen[child.PID] = struct{}{}
				queue = append(queue, child)
			}
		}
	}

	sort.Ints(pids)
	return pids
}

func confidenceRank(c vmodel.Confidence) int {
	switch c {
	case vmodel.ConfHigh:
		return 2
	case vmodel.ConfLow:
		return 1
	default:
		return 0
	}
}
