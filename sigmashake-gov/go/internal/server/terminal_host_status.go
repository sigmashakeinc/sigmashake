package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	hostStatusHolderMax   = 80
	hostStatusNoteMax     = 200
	hostDiskMaxVolumes    = 16
	hostDiskMaxCandidates = 64
	hostGateStaleMax      = 60 * time.Second
)

var hostStatusTrafficBase = func() string {
	port := strings.TrimSpace(os.Getenv("BUILD_GATE_UI_PORT"))
	if !hostStatusPortDigits(port) {
		port = "7912"
	}
	return "http://127.0.0.1:" + port
}

func hostStatusPortDigits(s string) bool {
	if len(s) < 1 || len(s) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n >= 1 && n <= 65535
}

var hostStatusVitalsURL = func() string {
	port := "7914"
	dir := os.Getenv("SIGMASHAKE_VITALS_DIR")
	if dir == "" {
		if cfg, err := os.UserConfigDir(); err == nil {
			dir = filepath.Join(cfg, "sigmashake-vitals")
		} else if home, herr := os.UserHomeDir(); herr == nil {
			dir = filepath.Join(home, ".config", "sigmashake-vitals")
		} else {
			dir = os.TempDir()
		}
	}
	if raw := readSmallRegularFile(filepath.Join(dir, "vitals.port"), 16); raw != nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n >= 1 && n <= 65535 {
			port = strconv.Itoa(n)
		}
	}
	return "http://127.0.0.1:" + port + "/api/vitals"
}

func readSmallRegularFile(path string, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return nil
	}
	return raw
}

type hostGateStatus struct { //goperf:ignore GP001 wire key order
	InUse          int               `json:"inUse"`
	EffectiveSlots *int              `json:"effectiveSlots"`
	Slots          int               `json:"slots"`
	Queued         int               `json:"queued"`
	Holder         string            `json:"holder"`
	GatePresent    bool              `json:"gatePresent"`
	GateNote       string            `json:"gateNote"`
	Stale          bool              `json:"stale"`
	AgeSec         int               `json:"ageSec"`
	Sessions       []hostGateSession `json:"sessions"`
	Road           *trafficRoad      `json:"road,omitempty"`
}

type hostGateSession struct {
	Role    string `json:"role"`
	Label   string `json:"label"`
	Term    string `json:"term"`
	PID     int    `json:"pid"`
	Seconds int    `json:"seconds"`
	Venue   string `json:"venue"`
	Project string `json:"-"`
}

type hostGPUStatus struct {
	Name       string   `json:"name"`
	UtilPct    float64  `json:"utilPct"`
	MemUsedPct *float64 `json:"memUsedPct"`
	PowerW     *float64 `json:"powerW"`
	TempC      *float64 `json:"tempC"`
}

type hostVitalsStatus struct {
	CPUPct   float64        `json:"cpuPct"`
	CPUStale bool           `json:"cpuStale"`
	MemPct   float64        `json:"memPct"`
	SwapPct  float64        `json:"swapPct"`
	GPU      *hostGPUStatus `json:"gpu"`
}

type hostDiskVolume struct {
	Path       string  `json:"path"`
	UsedPct    float64 `json:"usedPct"`
	FreeBytes  uint64  `json:"freeBytes"`
	TotalBytes uint64  `json:"totalBytes"`
}

type hostDiskStatus struct {
	UsedPct    float64          `json:"usedPct"`
	FreeBytes  uint64           `json:"freeBytes"`
	TotalBytes uint64           `json:"totalBytes"`
	Path       string           `json:"path"`
	Stale      bool             `json:"stale"`
	Volumes    []hostDiskVolume `json:"volumes"`
}

type hostGateWire struct {
	InUse          int                  `json:"inUse"`
	Degraded       bool                 `json:"degraded"`
	EffectiveSlots *int                 `json:"effectiveSlots"`
	Slots          int                  `json:"slots"`
	Holders        []hostGateHolderWire `json:"holders"`
	Queue          []hostGateWaiterWire `json:"queue"`
	Road           json.RawMessage      `json:"road"`
	Host           *struct {
		GatePresent *bool   `json:"gatePresent"`
		GateNote    *string `json:"gateNote"`
	} `json:"host"`
}

type hostGateHolderWire struct {
	Label       string  `json:"label"`
	Cwd         string  `json:"cwd"`
	Term        string  `json:"term"`
	PID         int     `json:"pid"`
	HeldSeconds float64 `json:"heldSeconds"`
	Venue       string  `json:"venue"`
}

type hostGateWaiterWire struct {
	Label          string  `json:"label"`
	Cwd            string  `json:"cwd"`
	Term           string  `json:"term"`
	PID            int     `json:"pid"`
	WaitingSeconds float64 `json:"waitingSeconds"`
}

type hostVitalsWire struct {
	Unsupported []struct {
		Key string `json:"key"`
	} `json:"unsupported"`
	CPU struct {
		TotalPct float64 `json:"total_pct"`
		Stale    bool    `json:"stale"`
	} `json:"cpu"`
	Mem struct {
		UsedPct     float64 `json:"used_pct"`
		SwapUsedPct float64 `json:"swap_used_pct"`
	} `json:"mem"`
	GPU struct {
		Stale bool `json:"stale"`
		GPUs  []struct {
			Name       string  `json:"name"`
			UtilPct    float64 `json:"util_pct"`
			MemUsedPct float64 `json:"mem_used_pct"`
			PowerWatts float64 `json:"power_watts"`
			TempC      float64 `json:"temp_c"`
		} `json:"gpus"`
	} `json:"gpu"`
}

func hostStatusFetch(url string, out any) (code string) {
	return hostStatusFetchWith(factoryHTTPClient, factoryProbeTimeout, url, out)
}

func hostStatusFetchWith(client *http.Client, timeout time.Duration, url string, out any) (code string) {
	return hostStatusFetchMax(client, timeout, url, out, hostStatusBodyMax)
}

const hostStatusBodyMax = 1 << 20

func hostStatusFetchMax(client *http.Client, timeout time.Duration, url string, out any, maxBytes int64) (code string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "bad_request"
	}
	resp, err := client.Do(req)
	if err != nil {
		var ne net.Error
		switch {
		case ctx.Err() == context.DeadlineExceeded || (errors.As(err, &ne) && ne.Timeout()):
			return "timeout"
		case hostStatusIsRefused(err):
			return "refused"
		}
		return "unreachable"
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("http_%d", resp.StatusCode)
	}
	if json.Unmarshal(body, out) != nil {
		return "bad_json"
	}
	return ""
}

func hostStatusIsRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == 10061
}

func hostCutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func hostGateSeconds(v float64) int {
	if v < 1 {
		return 0
	}
	return int(v)
}

func hostGateSessions(w hostGateWire) []hostGateSession {
	holders := make([]hostGateSession, 0, len(w.Holders))
	for _, h := range w.Holders {
		holders = append(holders, hostGateSession{
			Role:    "holder",
			Label:   hostCutRunes(h.Label, hostStatusHolderMax),
			Term:    hostCutRunes(h.Term, hostStatusHolderMax),
			PID:     h.PID,
			Seconds: hostGateSeconds(h.HeldSeconds),
			Venue:   hostCutRunes(h.Venue, hostStatusHolderMax),
			Project: hostGateProject(h.Cwd, h.Label),
		})
	}
	waiters := make([]hostGateSession, 0, len(w.Queue))
	for _, q := range w.Queue {
		waiters = append(waiters, hostGateSession{
			Role:    "waiter",
			Label:   hostCutRunes(q.Label, hostStatusHolderMax),
			Term:    hostCutRunes(q.Term, hostStatusHolderMax),
			PID:     q.PID,
			Seconds: hostGateSeconds(q.WaitingSeconds),
			Project: hostGateProject(q.Cwd, q.Label),
		})
	}
	bySeconds := func(s []hostGateSession) func(i, j int) bool {
		return func(i, j int) bool { return s[i].Seconds > s[j].Seconds }
	}
	sort.SliceStable(holders, bySeconds(holders))
	sort.SliceStable(waiters, bySeconds(waiters))
	return append(holders, waiters...)
}

func hostGateProject(cwd, label string) string {
	return terminalSubProject(agentthreads.DeriveProject(append([]string{cwd}, strings.Fields(label)...)...))
}

func hostGateFromWire(w hostGateWire) *hostGateStatus {
	holder := ""
	if len(w.Holders) > 0 {
		holder = hostCutRunes(w.Holders[0].Label, hostStatusHolderMax)
	}
	g := &hostGateStatus{
		InUse:          w.InUse,
		EffectiveSlots: w.EffectiveSlots,
		Slots:          w.Slots,
		Queued:         len(w.Queue),
		Holder:         holder,
		GatePresent:    true,
		Sessions:       hostGateSessions(w),
	}
	if w.Host != nil && w.Host.GatePresent != nil && !*w.Host.GatePresent {
		g.GatePresent = false
		if w.Host.GateNote != nil {
			g.GateNote = *w.Host.GateNote
			if r := []rune(g.GateNote); len(r) > hostStatusNoteMax {
				g.GateNote = string(r[:hostStatusNoteMax])
			}
		}
	}
	return g
}

func hostVitalsFromWire(w hostVitalsWire) *hostVitalsStatus {
	v := &hostVitalsStatus{CPUPct: w.CPU.TotalPct, CPUStale: w.CPU.Stale, MemPct: w.Mem.UsedPct, SwapPct: w.Mem.SwapUsedPct}
	if !w.GPU.Stale && len(w.GPU.GPUs) > 0 {
		g := w.GPU.GPUs[0]
		v.GPU = &hostGPUStatus{
			Name:       g.Name,
			UtilPct:    g.UtilPct,
			MemUsedPct: measured(g.MemUsedPct, w.unsupported("gpu.mem_used", "gpu.mem_total")),
			PowerW:     measured(g.PowerWatts, w.unsupported("gpu.power")),
			TempC:      measured(g.TempC, w.unsupported("gpu.temp")),
		}
	}
	return v
}

func (w hostVitalsWire) unsupported(keys ...string) bool {
	for _, u := range w.Unsupported {
		for _, k := range keys {
			if u.Key == k {
				return true
			}
		}
	}
	return false
}

func measured(v float64, unsupported bool) *float64 {
	if unsupported {
		return nil
	}
	return &v
}

func hostDiskRootPath(goos, systemDrive string) string {
	if goos != "windows" {
		return "/"
	}
	d := strings.TrimRight(systemDrive, `\/`)
	if len(d) != 2 || d[1] != ':' || !(d[0] >= 'A' && d[0] <= 'Z' || d[0] >= 'a' && d[0] <= 'z') {
		d = "C:"
	}
	return d + `\`
}

func hostDiskWatchPaths(goos, systemDrive, dataDir, monoRoot string, mounts ...string) []string {
	paths := []string{hostDiskRootPath(goos, systemDrive)}
	seen := map[string]bool{paths[0]: true}
	for _, p := range append([]string{dataDir, monoRoot}, mounts...) {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if len(paths) > hostDiskMaxCandidates {
		paths = paths[:hostDiskMaxCandidates]
	}
	return paths
}

var hostStatusVolumePaths = func() []string {
	return hostDiskWatchPaths(runtime.GOOS, os.Getenv("SystemDrive"), config.Dir(), ppb7FindMonorepoRoot(), hostDiskMountPaths()...)
}

var hostStatusStatVolume = pulseStatVolume

func hostDiskVolumeOf(p string, st pulseVolStat) hostDiskVolume {
	avail := st.Avail
	if avail > st.Total {
		avail = st.Total
	}
	return hostDiskVolume{
		Path:       p,
		UsedPct:    float64(st.Total-avail) * 100 / float64(st.Total),
		FreeBytes:  avail,
		TotalBytes: st.Total,
	}
}

func hostDiskCollect() (*hostDiskStatus, error) {
	seen := map[string]bool{}
	vols := []hostDiskVolume{}
	var firstErr error
	paths := hostStatusVolumePaths()
	for i, r := range hostDiskStatAll(paths, hostStatusStatVolume, hostDiskStatTimeout) {
		if r.err != nil && firstErr == nil {
			firstErr = r.err
		}
		if r.err != nil || r.st.Total == 0 || pulseVolDup(seen, r.st.ID) {
			continue
		}
		vols = append(vols, hostDiskVolumeOf(paths[i], r.st))
	}
	if len(vols) == 0 {
		if firstErr == nil {
			firstErr = errors.New("no volume")
		}
		return nil, firstErr
	}
	sort.SliceStable(vols, func(i, j int) bool { return vols[i].UsedPct > vols[j].UsedPct })
	if len(vols) > hostDiskMaxVolumes {
		vols = vols[:hostDiskMaxVolumes]
	}
	top := vols[0]
	return &hostDiskStatus{UsedPct: top.UsedPct, FreeBytes: top.FreeBytes, TotalBytes: top.TotalBytes, Path: top.Path, Volumes: vols}, nil
}

var hostDiskState struct {
	mu   sync.Mutex
	last *hostDiskStatus
	busy bool
}

func hostDiskStale() *hostDiskStatus {
	hostDiskState.mu.Lock()
	defer hostDiskState.mu.Unlock()
	if hostDiskState.last == nil {
		return nil
	}
	d := *hostDiskState.last
	d.Stale = true
	return &d
}

func hostDiskRead() (*hostDiskStatus, string) {
	hostDiskState.mu.Lock()
	if hostDiskState.busy {
		hostDiskState.mu.Unlock()
		return hostDiskStale(), "timeout"
	}
	hostDiskState.busy = true
	hostDiskState.mu.Unlock()

	type result struct {
		d   *hostDiskStatus
		err error
	}
	ch := make(chan result, 1)
	go func() {
		d, err := hostDiskCollect()
		hostDiskState.mu.Lock()
		hostDiskState.busy = false
		if err == nil {
			hostDiskState.last = d
		}
		hostDiskState.mu.Unlock()
		ch <- result{d, err}
	}()
	timer := time.NewTimer(factoryProbeTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			return hostDiskStale(), "unavailable"
		}
		return r.d, ""
	case <-timer.C:
		return hostDiskStale(), "timeout"
	}
}

var hostStatusNow = time.Now

var hostGateMemory struct {
	mu   sync.Mutex
	last map[string]hostGateMemo
}

type hostGateMemo struct {
	gate hostGateStatus
	at   time.Time
}

func hostGateRemember(name string, g *hostGateStatus) {
	hostGateMemory.mu.Lock()
	defer hostGateMemory.mu.Unlock()
	if hostGateMemory.last == nil {
		hostGateMemory.last = map[string]hostGateMemo{}
	}
	hostGateMemory.last[name] = hostGateMemo{gate: *g, at: hostStatusNow()}
}

func hostGateResolveFailure(name, code string) *hostGateStatus {
	hostGateMemory.mu.Lock()
	defer hostGateMemory.mu.Unlock()
	if code == "refused" {
		delete(hostGateMemory.last, name)
		return nil
	}
	m, ok := hostGateMemory.last[name]
	if !ok {
		return nil
	}
	age := hostStatusNow().Sub(m.at)
	if age > hostGateStaleMax {
		return nil
	}
	g := m.gate
	g.Stale = true
	g.Road = nil
	if age > 0 {
		g.AgeSec = int(age / time.Second)
	}
	return &g
}

const hostStatusRoadPath = "/api/road"

func computeHostStatus() map[string]any {
	return computeHostStatusWithFeed(nil)
}

func computeHostStatusWithFeed(feed func() map[string]hostTrafficPick) map[string]any {
	base := hostStatusTrafficBase()
	vitalsURL := hostStatusVitalsURL()
	f := &hostStatusFan{errs: make([]string, len(hostStatusGateNames)+2)}

	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	if feed != nil {
		run(func() { f.picks = feed() })
	}
	for i := range hostStatusGateNames {
		run(func() { f.fetchGate(base, i) })
	}
	run(func() { f.fetchRoad(base) })
	run(func() { f.fetchVitals(vitalsURL) })
	run(f.fetchDisk)
	wg.Wait()
	return f.result(feed != nil)
}

var (
	hostStatusGateNames = [...]string{"build", "test", "push"}
	hostStatusGatePaths = [...]string{"/api/state", "/api/test-state", "/api/push-state"}
)

type hostStatusFan struct {
	gates     [len(hostStatusGateNames)]*hostGateStatus
	errs      []string
	vitals    *hostVitalsStatus
	disk      *hostDiskStatus
	picks     map[string]hostTrafficPick
	roadOwn   *trafficRoad
	roadState *trafficRoad
}

func (f *hostStatusFan) fetchGate(base string, i int) {
	name := hostStatusGateNames[i]
	var w hostGateWire
	if code := hostStatusFetch(base+hostStatusGatePaths[i], &w); code != "" {
		f.errs[i] = name + ": " + code
		f.gates[i] = hostGateResolveFailure(name, code)
		return
	}
	f.gates[i] = hostGateFromWire(w)
	if name == "build" {
		f.gates[i].Road = sanitizeTrafficRoadForGate(w.Road, w.Degraded)
		f.roadState = f.gates[i].Road
	}
	hostGateRemember(name, f.gates[i])
}

func (f *hostStatusFan) fetchRoad(base string) {
	var raw json.RawMessage
	if hostStatusFetch(base+hostStatusRoadPath, &raw) == "" {
		f.roadOwn = sanitizeTrafficRoad(raw)
	}
}

func (f *hostStatusFan) fetchVitals(url string) {
	var w hostVitalsWire
	if code := hostStatusFetch(url, &w); code != "" {
		f.errs[len(hostStatusGateNames)] = "vitals: " + code
		return
	}
	f.vitals = hostVitalsFromWire(w)
}

func (f *hostStatusFan) fetchDisk() {
	var code string
	if f.disk, code = hostDiskRead(); code != "" {
		f.errs[len(hostStatusGateNames)+1] = "disk: " + code
	}
}

func (f *hostStatusFan) result(withGate bool) map[string]any {
	errList := []string{}
	for _, e := range f.errs {
		if e != "" {
			errList = append(errList, e)
		}
	}
	res := map[string]any{
		"ok":        true,
		"fetchedAt": time.Now().UnixMilli(),
		"build":     f.gates[0],
		"test":      f.gates[1],
		"push":      f.gates[2],
		"vitals":    f.vitals,
		"disk":      f.disk,
		"errors":    errList,
	}
	if withGate {
		res["gate"] = f.picks
	}
	road := f.roadOwn
	if road == nil {
		road = f.roadState
	}
	if road != nil {
		res["road"] = road
	}
	return res
}

const hostStatusMemo = 5 * time.Second

const hostStatusStaleMax = 30 * time.Second

var hostStatusCoalescers sync.Map

func newHostStatusCoalescer() *factoryChecksCoalescer {
	return &factoryChecksCoalescer{window: hostStatusMemo}
}

func hostStatusFreshRoad(res map[string]any, now time.Time) map[string]any {
	top, _ := res["road"].(*trafficRoad)
	g, _ := res["build"].(*hostGateStatus)
	var own *trafficRoad
	if g != nil {
		own = g.Road
	}
	freshTop, freshOwn := trafficRoadAtTime(top, now), trafficRoadAtTime(own, now)
	if freshTop == top && freshOwn == own {
		return res
	}
	out := make(map[string]any, len(res))
	for k, v := range res {
		out[k] = v
	}
	if freshTop != top {
		out["road"] = freshTop
	}
	if freshOwn != own {
		gate := *g
		gate.Road = freshOwn
		out["build"] = &gate
	}
	return out
}

const hostTrafficSessionsMax = 64

const hostTrafficSessionIDMax = 128

type hostTrafficPick struct {
	lane       string
	state      string
	place      int
	placeKnown bool
	sinceMs    int64
	jobs       int
	lanes      []hostTrafficPick
}

type hostTrafficSessionLane struct {
	Lane     string `json:"lane"`
	State    string `json:"state"`
	Place    *int   `json:"place"`
	Phase    string `json:"phase"`
	EtaSec   *int   `json:"etaSec"`
	SinceSec int64  `json:"sinceSec"`
	Jobs     int    `json:"jobs"`
}

type hostTrafficSession struct {
	Lane     string                   `json:"lane"`
	State    string                   `json:"state"`
	Place    *int                     `json:"place"`
	Phase    string                   `json:"phase"`
	EtaSec   *int                     `json:"etaSec"`
	SinceSec int64                    `json:"sinceSec"`
	Jobs     int                      `json:"jobs"`
	Lanes    []hostTrafficSessionLane `json:"lanes"`
}

func hostTrafficPlace(j *terminal.GateJob) (int, bool) {
	if j.State != "queued" {
		return 0, false
	}
	if j.Position != nil && *j.Position >= 1 {
		return *j.Position, true
	}
	return 1, false
}

func hostTrafficBetter(a, b *terminal.GateJob) bool {
	ar, br := a.State == "running", b.State == "running"
	if ar != br {
		return ar
	}
	pa, _ := hostTrafficPlace(a)
	pb, _ := hostTrafficPlace(b)
	if pa != pb {
		return pa < pb
	}
	if a.SinceMs != b.SinceMs {
		return a.SinceMs < b.SinceMs
	}
	return a.Gate < b.Gate
}

func hostTrafficPickOf(j *terminal.GateJob, jobs int) hostTrafficPick {
	place, known := hostTrafficPlace(j)
	return hostTrafficPick{lane: j.Gate, state: j.State, place: place, placeKnown: known, sinceMs: j.SinceMs, jobs: jobs}
}

func hostTrafficLanePicks(best map[string]*terminal.GateJob, live map[string]int) []hostTrafficPick {
	jobs := make([]*terminal.GateJob, 0, len(best))
	for _, j := range best {
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(a, b int) bool { return hostTrafficBetter(jobs[a], jobs[b]) })
	out := make([]hostTrafficPick, len(jobs))
	for i, j := range jobs {
		out[i] = hostTrafficPickOf(j, live[j.Gate])
	}
	return out
}

func hostTrafficPicks(panes map[string][]terminal.GateJob) map[string]hostTrafficPick {
	out := make(map[string]hostTrafficPick, len(panes))
	for id, jobs := range panes {
		if id == "" || len(id) > hostTrafficSessionIDMax {
			continue
		}
		if pick, ok := hostTrafficSessionPick(jobs); ok {
			out[id] = pick
		}
	}
	hostTrafficTrimSessions(out)
	return out
}

var hostTrafficKnownLanes = map[string]bool{"build": true, "test": true, "push": true}

var hostTrafficGateState = func(r *Router, now time.Time) terminal.GateState {
	return r.gateFeed().compute(now)
}

func hostTrafficLiveJob(j *terminal.GateJob) bool {
	return (j.State == "queued" || j.State == "running") && hostTrafficKnownLanes[j.Gate]
}

func hostTrafficSessionPick(jobs []terminal.GateJob) (hostTrafficPick, bool) {
	var best *terminal.GateJob
	live := 0
	laneBest := map[string]*terminal.GateJob{}
	laneLive := map[string]int{}
	for i := range jobs {
		j := &jobs[i]
		if !hostTrafficLiveJob(j) {
			continue
		}
		live++
		laneLive[j.Gate]++
		if b := laneBest[j.Gate]; b == nil || hostTrafficBetter(j, b) {
			laneBest[j.Gate] = j
		}
		if best == nil || hostTrafficBetter(j, best) {
			best = j
		}
	}
	if best == nil {
		return hostTrafficPick{}, false
	}
	pick := hostTrafficPickOf(best, live)
	pick.lanes = hostTrafficLanePicks(laneBest, laneLive)
	return pick, true
}

func hostTrafficTrimSessions(out map[string]hostTrafficPick) {
	if len(out) <= hostTrafficSessionsMax {
		return
	}
	ids := make([]string, 0, len(out))
	for id := range out {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		ri, rj := out[ids[i]].state == "running", out[ids[j]].state == "running"
		if ri != rj {
			return ri
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids[hostTrafficSessionsMax:] {
		delete(out, id)
	}
}

func hostTrafficLamp(road *trafficRoad, p hostTrafficPick) (string, *int) {
	if road == nil {
		return "unknown", nil
	}
	phase := hostTrafficLanePhase(road, p.lane)
	if p.state != "queued" || !p.placeKnown {
		return phase, nil
	}
	return phase, hostTrafficQueuedEta(road, p)
}

func hostTrafficLanePhase(road *trafficRoad, lane string) string {
	for _, l := range road.Lanes {
		if l.Lane == lane && trafficRoadPhaseSet[l.Phase] {
			return l.Phase
		}
	}
	return "unknown"
}

func hostTrafficQueuedEta(road *trafficRoad, p hostTrafficPick) *int {
	for _, s := range road.Strips {
		if hostTrafficStripFits(s, p) {
			eta := int(math.Round(math.Max(*s.EtaSec, 0)))
			return &eta
		}
	}
	return nil
}

func hostTrafficStripFits(s trafficRoadStrip, p hostTrafficPick) bool {
	if s.Lane != p.lane || (s.Phase != "taxi" && s.Phase != "holding") {
		return false
	}
	if s.Position == nil || *s.Position != p.place || s.EtaSec == nil {
		return false
	}
	return !math.IsNaN(*s.EtaSec) && !math.IsInf(*s.EtaSec, 0)
}

func hostTrafficSessionLaneOf(road *trafficRoad, p hostTrafficPick, now time.Time) hostTrafficSessionLane {
	phase, eta := hostTrafficLamp(road, p)
	var place *int
	if p.state != "queued" || p.placeKnown {
		place = &p.place
	}
	return hostTrafficSessionLane{
		Lane: p.lane, State: p.state, Place: place, Phase: phase, EtaSec: eta,
		SinceSec: max((now.UnixMilli()-p.sinceMs)/1000, 0), Jobs: p.jobs,
	}
}

func hostStatusFinishGate(res map[string]any, now time.Time) map[string]any {
	road, _ := res["road"].(*trafficRoad)
	picks, _ := res["gate"].(map[string]hostTrafficPick)
	sessions := make(map[string]hostTrafficSession, len(picks))
	for id, p := range picks {
		top := hostTrafficSessionLaneOf(road, p, now)
		lanes := make([]hostTrafficSessionLane, len(p.lanes))
		for i, lp := range p.lanes {
			lanes[i] = hostTrafficSessionLaneOf(road, lp, now)
		}
		sessions[id] = hostTrafficSession{
			Lane: top.Lane, State: top.State, Place: top.Place, Phase: top.Phase, EtaSec: top.EtaSec,
			SinceSec: top.SinceSec, Jobs: top.Jobs, Lanes: lanes,
		}
	}
	out := make(map[string]any, len(res)+1)
	for k, v := range res {
		out[k] = v
	}
	out["gate"] = map[string]any{"sessions": sessions}
	return out
}

func (r *Router) computeHostStatusWithTraffic() map[string]any {
	return computeHostStatusWithFeed(func() map[string]hostTrafficPick {
		return hostTrafficPicks(hostTrafficGateState(r, hostStatusNow()).Panes)
	})
}

func (r *Router) handleTerminalHostStatus(w http.ResponseWriter, _ *http.Request) {
	v, _ := hostStatusCoalescers.LoadOrStore(r, newHostStatusCoalescer())
	res := v.(*factoryChecksCoalescer).doStale(r.computeHostStatusWithTraffic, hostStatusStaleMax)
	now := hostStatusNow()
	out := hostStatusFinishGate(hostStatusFreshRoad(res, now), now)
	if body, ok := scionStatusSource.peek(); ok {
		out["scion"] = json.RawMessage(body)
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *Router) startHostStatusWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsGo(func(ctx context.Context) {
		if ctx.Err() != nil {
			return
		}
		v, _ := hostStatusCoalescers.LoadOrStore(r, newHostStatusCoalescer())
		v.(*factoryChecksCoalescer).doStale(r.computeHostStatusWithTraffic, hostStatusStaleMax)
	})
}

func (r *Router) registerTerminalHostStatus() {
	r.mux.HandleFunc("GET /api/terminal/host-status", r.handleTerminalHostStatus)
}
