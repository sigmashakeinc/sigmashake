package terminal

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	GateStateVersion   = 1
	gateEventTailBytes = 4 << 20
	gateFinishedTTL    = 10 * time.Minute
	gateListTTL        = 60 * time.Minute
	gateListGate       = "test"
	gateListMax        = 200
	gateStaleActive    = 2 * time.Hour
)

var gateNames = []string{"build", "test", "push"}

var gatePhase = map[string]string{"build": "building", "test": "testing", "push": "pushing"}

var gateTermRe = lazyRe(`^[A-Za-z0-9._:-]{1,128}$`)

var gateTokenRe = lazyRe(`^[A-Za-z0-9._:@+/-]{1,128}$`)

func safeGateURL(raw string) string {
	if raw == "" || len(raw) > 2048 {
		return ""
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f {
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

type GateEvent struct {
	Epoch   int64  `json:"epoch"`
	Event   string `json:"event"`
	Gate    string `json:"gate"`
	Pid     int64  `json:"pid"`
	Label   string `json:"label"`
	Rc      *int   `json:"rc"`
	Term    string `json:"term"`
	Job     string `json:"job"`
	Venue   string `json:"venue"`
	Lane    string `json:"lane"`
	State   string `json:"state"`
	Result  any    `json:"result"`
	Seat    string `json:"seat"`
	Session string `json:"session"`
	URL     string `json:"url"`
}

func (e GateEvent) isResult() bool {
	switch v := e.Result.(type) {
	case float64:
		return v == 1
	case bool:
		return v
	}
	return false
}

func (e GateEvent) isRemoteWin() bool {
	s, ok := e.Result.(string)
	return ok && s == "remote_win"
}

type GateJob struct {
	Gate        string   `json:"gate"`
	Job         string   `json:"job"`
	State       string   `json:"state"`
	Phase       string   `json:"phase"`
	Position    *int     `json:"position"`
	Venues      []string `json:"venues"`
	ResultVenue *string  `json:"result_venue"`
	HedgeFailed []string `json:"hedge_failed"`
	Label       string   `json:"label"`
	SinceMs     int64    `json:"since_ms"`
	Term        string   `json:"term"`
	StartedMs   int64    `json:"started_ms"`
	LocalRun    bool     `json:"local_run"`
	RemoteWin   bool     `json:"remote_win"`
	Seat        string   `json:"seat,omitempty"`
	Session     string   `json:"session,omitempty"`
	URL         string   `json:"url,omitempty"`
}

type GateState struct {
	Version int                  `json:"version"`
	Panes   map[string][]GateJob `json:"panes"`
	Jobs    []GateJob            `json:"jobs,omitempty"`
}

type GateStatus struct {
	Queue []int64
	Slots []int64
}

func ParseGateStatus(data []byte) *GateStatus {
	var raw struct {
		Slot []struct {
			Busy bool   `json:"busy"`
			Pid  *int64 `json:"pid"`
		} `json:"slot"`
		Queue []struct {
			Pid int64 `json:"pid"`
		} `json:"queue"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	st := &GateStatus{}
	for _, q := range raw.Queue {
		st.Queue = append(st.Queue, q.Pid)
	}
	for _, s := range raw.Slot {
		if s.Busy && s.Pid != nil {
			st.Slots = append(st.Slots, *s.Pid)
		}
	}
	return st
}

func readGateTail(path string) (data []byte, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, false
	}
	off := fi.Size() - gateEventTailBytes
	if off < 0 {
		off = 0
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, false
	}
	data, err = io.ReadAll(f)
	if err != nil {
		return nil, false
	}
	if off > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return nil, false
		}
		data = data[i+1:]
	}
	return data, true
}

func parseGateEventLines(data []byte) []GateEvent {
	var out []GateEvent
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`"term":"`)) {
			continue
		}
		var e GateEvent
		if json.Unmarshal(line, &e) != nil || !gateTermRe().MatchString(e.Term) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func ReadGateEvents(path string) []GateEvent {
	data, ok := readGateTail(path)
	if !ok {
		return nil
	}
	return parseGateEventLines(data)
}

type GateEventCache struct {
	mu    sync.Mutex
	files map[string]gateCacheEntry
}

type gateCacheEntry struct {
	size    int64
	modNano int64
	events  []GateEvent
}

func (c *GateEventCache) Events(path string) (events []GateEvent, changed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files = map[string]gateCacheEntry{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		_, had := c.files[path]
		delete(c.files, path)
		return nil, had
	}
	if cur, ok := c.files[path]; ok && cur.size == fi.Size() && cur.modNano == fi.ModTime().UnixNano() {
		return cur.events, false
	}
	ev := ReadGateEvents(path)
	c.files[path] = gateCacheEntry{size: fi.Size(), modNano: fi.ModTime().UnixNano(), events: ev}
	return ev, true
}

type gateJobAcc struct {
	hedges          []string
	hedgeFailed     []string
	gate, term, job string
	label           string
	state           string
	resultVenue     string
	seat, session   string
	url             string
	pid             int64
	seq             int
	sinceMs         int64
	lastMs          int64
	startedMs       int64
	localRun        bool
	final           bool
	remoteWin       bool
}

func (a *gateJobAcc) sealed() bool {
	return a.final
}

func (a *gateJobAcc) setState(s string, ms int64) {
	if a.state != s {
		a.state = s
		a.sinceMs = ms
	}
}

func (a *gateJobAcc) refreshState(ms int64) {
	if a.localRun || len(a.hedges) > 0 {
		a.setState("running", ms)
	} else {
		a.setState("queued", ms)
	}
}

func removeString(s []string, v string) []string {
	out := s[:0]
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func addString(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func rcOK(rc *int) bool { return rc != nil && *rc == 0 }

func isGateStateEvent(kind string) bool {
	switch kind {
	case "wait", "acquire", "release", "timeout", "refuse", "offload":
		return true
	}
	return false
}

func (e GateEvent) venue() string {
	if e.Venue == "" {
		return e.Lane
	}
	return e.Venue
}

func isHedgeVenue(v string) bool { return v == "mac" || v == "cloud" }

func (a *gateJobAcc) end(state, resultVenue string, ms int64) {
	a.final, a.resultVenue = true, resultVenue
	a.state, a.sinceMs = state, ms
}

func (a *gateJobAcc) endUnlessSealed(state string, ms int64) {
	if !a.sealed() {
		a.end(state, "", ms)
	}
}

func (a *gateJobAcc) noteIdentity(e GateEvent) {
	if e.Pid != 0 {
		a.pid = e.Pid
	}
	if e.Label != "" {
		a.label = e.Label
	}
}

func (a *gateJobAcc) applyWait(e GateEvent, seq int, ms int64) {
	if a.sealed() {
		*a = gateJobAcc{gate: a.gate, term: a.term, job: a.job}
		a.seq, a.lastMs, a.pid, a.label, a.startedMs = seq, ms, e.Pid, e.Label, ms
	}
	a.final, a.resultVenue = false, ""
	a.refreshState(ms)
}

func (a *gateJobAcc) applyAcquire(ms int64) {
	if a.sealed() {
		return
	}
	a.final, a.resultVenue = false, ""
	a.localRun = true
	a.refreshState(ms)
}

func (a *gateJobAcc) applyRelease(e GateEvent, ms int64) {
	if e.isRemoteWin() && isHedgeVenue(e.venue()) {
		a.applyRemoteWin(e, ms)
		return
	}
	if a.sealed() {
		return
	}
	a.localRun = false
	if rcOK(e.Rc) {
		a.end("passed", "local", ms)
	} else {
		a.end("failed", "local", ms)
	}
}

func (a *gateJobAcc) noteRemote(e GateEvent) {
	if gateTokenRe().MatchString(e.Seat) {
		a.seat = e.Seat
	}
	if gateTokenRe().MatchString(e.Session) {
		a.session = e.Session
	}
	if u := safeGateURL(e.URL); u != "" {
		a.url = u
	}
}

func (a *gateJobAcc) applyRemoteWin(e GateEvent, ms int64) {
	venue := e.venue()
	a.remoteWin = true
	a.hedges = addString(a.hedges, venue)
	a.hedgeFailed = removeString(a.hedgeFailed, venue)
	a.noteRemote(e)
	a.localRun = false
	if !a.sealed() {
		a.end("passed", venue, ms)
	}
}

func (a *gateJobAcc) applyOffload(e GateEvent, ms int64) {
	venue := e.venue()
	if !isHedgeVenue(venue) {
		return
	}
	if a.sealed() {
		a.applyOffloadSealed(e, venue)
		return
	}
	switch {
	case e.isResult() && rcOK(e.Rc):
		a.hedges = addString(a.hedges, venue)
		a.hedgeFailed = removeString(a.hedgeFailed, venue)
		a.noteRemote(e)
		a.end("passed", venue, ms)
	case e.isResult():
		a.applyOffloadLost(e, venue, ms)
	case e.State == "start" || e.State == "running":
		a.applyOffloadStart(e, venue, ms)
	default:
		a.applyOffloadOut(venue, ms)
	}
}

func (a *gateJobAcc) applyOffloadSealed(e GateEvent, venue string) {
	if (e.State == "start" || e.State == "running") && (a.remoteWin || a.resultVenue == venue) {
		a.noteRemote(e)
	}
}

func (a *gateJobAcc) applyOffloadLost(e GateEvent, venue string, ms int64) {
	a.hedges = removeString(a.hedges, venue)
	a.hedgeFailed = addString(a.hedgeFailed, venue)
	a.noteRemote(e)
	a.refreshState(ms)
}

func (a *gateJobAcc) applyOffloadStart(e GateEvent, venue string, ms int64) {
	a.final, a.resultVenue = false, ""
	a.hedges = addString(a.hedges, venue)
	a.hedgeFailed = removeString(a.hedgeFailed, venue)
	a.noteRemote(e)
	a.refreshState(ms)
}

func (a *gateJobAcc) applyOffloadOut(venue string, ms int64) {
	a.hedges = removeString(a.hedges, venue)
	if len(a.hedges) == 0 {
		a.seat, a.session, a.url = "", "", ""
	}
	if !a.final {
		a.refreshState(ms)
	}
}

func (a *gateJobAcc) apply(e GateEvent, seq int) {
	if !isGateStateEvent(e.Event) {
		return
	}
	ms := e.Epoch * 1000
	a.seq, a.lastMs = seq, ms
	if a.startedMs == 0 {
		a.startedMs = ms
	}
	a.noteIdentity(e)
	switch e.Event {
	case "wait":
		a.applyWait(e, seq, ms)
	case "acquire":
		a.applyAcquire(ms)
	case "release":
		a.applyRelease(e, ms)
	case "timeout":
		a.endUnlessSealed("timeout", ms)
	case "refuse":
		a.endUnlessSealed("failed", ms)
	case "offload":
		a.applyOffload(e, ms)
	}
}

func foldGateJobs(gate string, evs []GateEvent) map[string]*gateJobAcc {
	jobs := map[string]*gateJobAcc{}
	for i, e := range evs {
		if e.Gate != gate || e.Term == "" {
			continue
		}
		job := e.Job
		if job == "" {
			job = "pid-" + strconv.FormatInt(e.Pid, 10)
		}
		key := e.Term + "\x00" + job
		a := jobs[key]
		if a == nil {
			a = &gateJobAcc{gate: gate, term: e.Term, job: job}
			jobs[key] = a
		}
		a.apply(e, i)
	}
	return jobs
}

func newerGateJob(a, cur *gateJobAcc) bool {
	return cur == nil || a.sinceMs > cur.sinceMs ||
		a.sinceMs == cur.sinceMs && a.seq > cur.seq
}

func newestGateJobs(jobs map[string]*gateJobAcc) map[string]*gateJobAcc {
	newest := map[string]*gateJobAcc{}
	for _, a := range jobs {
		if a.state == "" {
			continue
		}
		if newerGateJob(a, newest[a.term]) {
			newest[a.term] = a
		}
	}
	return newest
}

func gateJobVisible(a *gateJobAcc, st *GateStatus, nowMs int64, ttl time.Duration) bool {
	if a.sealed() {
		return nowMs-a.sinceMs <= ttl.Milliseconds()
	}
	return gateJobAlive(a, st, nowMs)
}

func gateQueuePosition(st *GateStatus, pid int64) *int {
	for i, p := range st.Queue {
		if p == pid {
			pos := i + 1
			return &pos
		}
	}
	return nil
}

func buildGateJob(gate string, a *gateJobAcc, st *GateStatus) GateJob {
	job := GateJob{
		Gate:        gate,
		Job:         a.job,
		State:       a.state,
		Phase:       gatePhase[gate],
		Venues:      gateVenues(a),
		Label:       a.label,
		SinceMs:     a.sinceMs,
		Term:        a.term,
		StartedMs:   a.startedMs,
		LocalRun:    a.localRun && !a.final,
		RemoteWin:   a.remoteWin,
		Seat:        a.seat,
		Session:     a.session,
		URL:         a.url,
		HedgeFailed: append([]string{}, a.hedgeFailed...),
	}
	if a.final && a.resultVenue != "" {
		rv := a.resultVenue
		job.ResultVenue = &rv
	}
	if a.state == "queued" && st != nil {
		job.Position = gateQueuePosition(st, a.pid)
	}
	return job
}

func BuildGateState(events map[string][]GateEvent, status map[string]*GateStatus, now time.Time) GateState {
	out := GateState{Version: GateStateVersion, Panes: map[string][]GateJob{}}
	nowMs := now.UnixMilli()
	for _, gate := range gateNames {
		folded := foldGateJobs(gate, events[gate])
		st := status[gate]
		for term, a := range newestGateJobs(folded) {
			if !gateJobVisible(a, st, nowMs, gateFinishedTTL) {
				continue
			}
			out.Panes[term] = append(out.Panes[term], buildGateJob(gate, a, st))
		}
		if gate == gateListGate {
			out.Jobs = buildGateJobList(gate, folded, st, nowMs)
		}
	}
	for _, jobs := range out.Panes {
		sort.SliceStable(jobs, func(i, j int) bool { return gateOrder(jobs[i].Gate) < gateOrder(jobs[j].Gate) })
	}
	return out
}

func buildGateJobList(gate string, folded map[string]*gateJobAcc, st *GateStatus, nowMs int64) []GateJob {
	accs := make([]*gateJobAcc, 0, len(folded))
	for _, a := range folded {
		if a.state != "" && gateJobVisible(a, st, nowMs, gateListTTL) {
			accs = append(accs, a)
		}
	}
	sort.Slice(accs, func(i, j int) bool { return newerGateJob(accs[i], accs[j]) })
	if len(accs) > gateListMax {
		accs = accs[:gateListMax]
	}
	var jobs []GateJob
	if len(accs) > 0 {
		jobs = make([]GateJob, 0, len(accs))
	}
	for _, a := range accs {
		jobs = append(jobs, buildGateJob(gate, a, st))
	}
	return jobs
}

func gateOrder(g string) int {
	for i, n := range gateNames {
		if n == g {
			return i
		}
	}
	return len(gateNames)
}

func gateVenues(a *gateJobAcc) []string {
	v := []string{}
	if !a.sealed() || a.resultVenue == "local" {
		v = append(v, "local")
	}
	v = append(v, a.hedges...)
	if a.final && a.resultVenue != "" {
		v = addString(v, a.resultVenue)
	}
	return v
}

func gateJobAlive(a *gateJobAcc, st *GateStatus, nowMs int64) bool {
	if st == nil {
		return nowMs-a.lastMs <= gateStaleActive.Milliseconds()
	}
	for _, p := range st.Queue {
		if p == a.pid {
			return true
		}
	}
	for _, p := range st.Slots {
		if p == a.pid {
			return true
		}
	}
	return false
}

func GateEventFiles(locksDir string) map[string]string {
	m := make(map[string]string, len(gateNames))
	for _, g := range gateNames {
		m[g] = filepath.Join(locksDir, g+".events.jsonl")
	}
	return m
}
