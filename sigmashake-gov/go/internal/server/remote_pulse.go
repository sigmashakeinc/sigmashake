package server

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const (
	pulseVersion      = 1
	pulseTTLSeconds   = 5
	pulseCacheTTL     = 3 * time.Second
	pulseMaxSessions  = 50
	pulseMaxRecent    = 10
	pulseTitleMax     = 80
	pulseGPUCapCeilW  = 301.0
	pulseStatusOK     = "ok"
	pulseStatusPart   = "partial"
	pulseStatusDown   = "unavailable"
	pulseStatusNoSupp = "unsupported"
)

var pulseSectionBudget = 1500 * time.Millisecond

var pulseNow = time.Now

var pulseGateSupported = func() bool { return runtime.GOOS != "windows" }

var pulseTokenUsage = func(ctx context.Context, ids []string) (map[string]tokenstore.SessionUsageRow, error) {
	return tokenstore.Default.SessionUsage(ctx, ids)
}

var pulseVolumePaths = func() []pulseVolumePath {
	return pulseVolumePathsWith(string(os.PathSeparator), config.Dir(), hostDiskMountPaths())
}

const pulseDriveName = "drive"

func pulseVolumePathsWith(root, dataDir string, mounts []string) []pulseVolumePath {
	out := []pulseVolumePath{{"root", root}, {"data", dataDir}}
	seen := map[string]bool{root: true, dataDir: true}
	for _, m := range mounts {
		if m == "" || seen[m] || len(out) >= hostDiskMaxCandidates {
			continue
		}
		seen[m] = true
		out = append(out, pulseVolumePath{pulseDriveName, m})
	}
	return out
}

func pulseVolDup(seen map[string]bool, id string) bool {
	if id == "" {
		return false
	}
	if seen[id] {
		return true
	}
	seen[id] = true
	return false
}

func pulseFsidID(v [2]int32) string {
	if v[0] == 0 && v[1] == 0 {
		return ""
	}
	return strconv.Itoa(int(v[0])) + ":" + strconv.Itoa(int(v[1]))
}

var errPulseTimeout = errors.New("timeout")

var errPulseUnsupported = errors.New("not supported on this OS")

type pulseEnv struct {
	Status string  `json:"status"`
	Reason *string `json:"reason"`
	code   string
}

func pulseState(status, reason, code string) pulseEnv {
	e := pulseEnv{Status: status, code: code}
	if reason != "" {
		e.Reason = &reason
	}
	return e
}

func pulseOK() pulseEnv { return pulseEnv{Status: pulseStatusOK} }

type pulseHolder struct {
	Label string `json:"label"`
	HeldS *int64 `json:"heldS"`
	Job   string `json:"job"`
}

type pulseQueued struct {
	Label   string `json:"label"`
	WaitedS int64  `json:"waitedS"`
	EtaS    *int64 `json:"etaS"`
}

type pulseRecent struct {
	Label   string `json:"label"`
	Result  string `json:"result"`
	Rc      *int   `json:"rc"`
	RanS    int64  `json:"ranS"`
	EndedAt int64  `json:"endedAt"`
}

type pulseGate struct {
	pulseEnv
	InUse          *int          `json:"inUse"`
	Slots          *int          `json:"slots"`
	EffectiveSlots *int          `json:"effectiveSlots"`
	Queued         *int          `json:"queued"`
	ReasonCode     *string       `json:"reasonCode"`
	Holders        []pulseHolder `json:"holders"`
	Queue          []pulseQueued `json:"queue"`
	Recent         []pulseRecent `json:"recent"`
	Stale          bool          `json:"stale"`
	AgeSec         int           `json:"ageSec"`
	GatePresent    *bool         `json:"gatePresent,omitempty"`
	GateNote       string        `json:"gateNote,omitempty"`
}

type pulseGates struct {
	Build pulseGate `json:"build"`
	Test  pulseGate `json:"test"`
	Push  pulseGate `json:"push"`
}

type pulseCPU struct {
	pulseEnv
	Pct   *float64 `json:"pct"`
	Stale bool     `json:"stale"`
}

type pulseMemory struct {
	pulseEnv
	UsedPct    *float64 `json:"usedPct"`
	AvailBytes *uint64  `json:"availBytes"`
	TotalBytes *uint64  `json:"totalBytes"`
	SwapPct    *float64 `json:"swapPct"`
}

type pulseLoad struct {
	pulseEnv
	One     *float64 `json:"one"`
	Five    *float64 `json:"five"`
	Fifteen *float64 `json:"fifteen"`
	Cores   int      `json:"cores"`
}

type pulseVolume struct {
	Name       string  `json:"name"`
	TotalBytes uint64  `json:"totalBytes"`
	FreeBytes  uint64  `json:"freeBytes"`
	UsedPct    float64 `json:"usedPct"`
	Stale      bool    `json:"stale"`
}

type pulseDisk struct {
	pulseEnv
	Stale   bool          `json:"stale"`
	Volumes []pulseVolume `json:"volumes"`
}

type pulseGPU struct {
	pulseEnv
	Name       *string  `json:"name"`
	UtilPct    *float64 `json:"utilPct"`
	MemUsedPct *float64 `json:"memUsedPct"`
	TempC      *float64 `json:"tempC"`
}

type pulsePower struct {
	pulseEnv
	GPUDrawW *float64 `json:"gpuDrawW"`
	GPUCapW  *float64 `json:"gpuCapW"`
	Capped   *bool    `json:"capped"`
}

type pulseResources struct {
	CPU    pulseCPU    `json:"cpu"`
	Memory pulseMemory `json:"memory"`
	Load   pulseLoad   `json:"load"`
	Disk   pulseDisk   `json:"disk"`
	GPU    pulseGPU    `json:"gpu"`
	Power  pulsePower  `json:"power"`
}

type pulseDecisions struct {
	Allow int64 `json:"allow"`
	Block int64 `json:"block"`
	Ask   int64 `json:"ask"`
}

type pulseToday struct {
	pulseDecisions
	Total int64 `json:"total"`
}

type pulseTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Total      int64 `json:"total"`
}

type pulseSession struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Agent      string          `json:"agent"`
	Model      *string         `json:"model"`
	Status     string          `json:"status"`
	StartedAt  int64           `json:"startedAt"`
	DurationS  int64           `json:"durationS"`
	Tokens     *pulseTokens    `json:"tokens"`
	CostUsd    *float64        `json:"costUsd"`
	ContextPct *float64        `json:"contextPct"`
	Decisions  *pulseDecisions `json:"decisions"`
}

type pulseSessions struct {
	pulseEnv
	Today pulseToday     `json:"today"`
	Items []pulseSession `json:"items"`
}

type pulseHostInfo struct {
	Hostname   string `json:"hostname"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	SSGVersion string `json:"ssgVersion"`
}

type pulseError struct {
	Section string `json:"section"`
	Code    string `json:"code"`
}

type pulseBody struct {
	Version   int            `json:"version"`
	FetchedAt int64          `json:"fetchedAt"`
	TTLS      int            `json:"ttlS"`
	Host      pulseHostInfo  `json:"host"`
	Gates     pulseGates     `json:"gates"`
	Resources pulseResources `json:"resources"`
	Sessions  pulseSessions  `json:"sessions"`
	Errors    []pulseError   `json:"errors"`
}

func pulseRun[T any](deadline time.Time, fn func(ctx context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn(ctx)
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, errPulseTimeout
	}
}

func pulseCode(err error) string {
	switch {
	case errors.Is(err, errPulseTimeout), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, tokenstore.ErrUnavailable):
		return "unavailable"
	default:
		return "error"
	}
}

func parseProcLoadavg(data []byte) (l [3]float64, ok bool) {
	f := strings.Fields(string(data))
	if len(f) < 3 {
		return l, false
	}
	for i := range l {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return l, false
		}
		l[i] = v
	}
	return l, true
}

func parseDarwinLoadavg(b []byte) (l [3]float64, ok bool) {
	if len(b) < 24 {
		return l, false
	}
	scale := int64(binary.LittleEndian.Uint64(b[16:24]))
	if scale <= 0 {
		return l, false
	}
	for i := range l {
		l[i] = float64(binary.LittleEndian.Uint32(b[i*4:])) / float64(scale)
	}
	return l, true
}

func meminfoLine(line string) (key string, bytes uint64, ok bool) {
	key, rest, found := strings.Cut(line, ":")
	if !found || (key != "MemTotal" && key != "MemAvailable") {
		return "", 0, false
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		return "", 0, false
	}
	kb, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return key, kb * 1024, true
}

func parseProcMeminfo(data []byte) (avail, total uint64, ok bool) {
	var haveA, haveT bool
	for _, line := range strings.Split(string(data), "\n") {
		key, bytes, found := meminfoLine(line)
		switch {
		case !found:
		case key == "MemTotal":
			total, haveT = bytes, true
		default:
			avail, haveA = bytes, true
		}
	}
	return avail, total, haveA && haveT && total > 0 && avail <= total
}

func pulseUsedPct(total, free, avail uint64) float64 {
	if free > total {
		free = total
	}
	used := total - free
	denom := used + avail
	if denom == 0 {
		return 0
	}
	return math.Round(float64(used)/float64(denom)*1000) / 10
}

type pulseNativeMem struct {
	Avail, Total uint64
}

type pulseVolumePath struct{ Name, Path string }

type pulseVolStat struct {
	Total, Free, Avail uint64
	ID                 string
}

type pulseGateWire struct {
	InUse          *int    `json:"inUse"`
	Slots          *int    `json:"slots"`
	EffectiveSlots *int    `json:"effectiveSlots"`
	ReasonCode     *string `json:"reason_code"`
	Holders        []struct {
		Label       *string  `json:"label"`
		HeldSeconds *float64 `json:"heldSeconds"`
		Job         string   `json:"job"`
	} `json:"holders"`
	Queue []struct {
		Label          string   `json:"label"`
		WaitingSeconds float64  `json:"waitingSeconds"`
		EtaSeconds     *float64 `json:"etaSeconds"`
	} `json:"queue"`
	History []struct {
		Label string   `json:"label"`
		Event string   `json:"event"`
		Rc    *int     `json:"rc"`
		Ran   *float64 `json:"ran"`
		Epoch float64  `json:"epoch"`
	} `json:"history"`
	Host *struct {
		GatePresent *bool   `json:"gatePresent"`
		GateNote    *string `json:"gateNote"`
	} `json:"host"`
}

func pulseTrunc(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

func pulseSecs(v *float64) *int64 {
	if v == nil || *v < 0 || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	n := int64(*v)
	return &n
}

func pulseEmptyGate(e pulseEnv) pulseGate {
	return pulseGate{pulseEnv: e, Holders: []pulseHolder{}, Queue: []pulseQueued{}, Recent: []pulseRecent{}}
}

func pulseNoGate(w pulseGateWire) (g pulseGate, ok bool) {
	if w.Host == nil || w.Host.GatePresent == nil || *w.Host.GatePresent {
		return g, false
	}
	note := "no gate on this host"
	if w.Host.GateNote != nil {
		if n := pulseCleanNote(*w.Host.GateNote, pulseGateNoteMax); n != "" {
			note = n
		}
	}
	g = pulseEmptyGate(pulseState(pulseStatusDown, note, "no_gate"))
	no := false
	g.GatePresent, g.GateNote = &no, note
	return g, true
}

const pulseGateNoteMax = 120

var pulsePathRe = lazyRe(`(^|[\s"'(=])(/[^\s"')]+|~/[^\s"')]+|[A-Za-z]:[\\/][^\s"')]*)`)

func pulseCleanNote(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = pulsePathRe().ReplaceAllString(s, "${1}<path>")
	return pulseTrunc(s, max)
}

func pulseHoldersFrom(w pulseGateWire) []pulseHolder {
	out := make([]pulseHolder, 0, len(w.Holders))
	for _, h := range w.Holders {
		label := ""
		if h.Label != nil {
			label = pulseTrunc(*h.Label, hostStatusHolderMax)
		}
		out = append(out, pulseHolder{Label: label, HeldS: pulseSecs(h.HeldSeconds), Job: pulseTrunc(h.Job, hostStatusHolderMax)})
	}
	return out
}

func pulseQueueFrom(w pulseGateWire) []pulseQueued {
	out := make([]pulseQueued, 0, len(w.Queue))
	for _, q := range w.Queue {
		waited := int64(0)
		if q.WaitingSeconds > 0 && !math.IsInf(q.WaitingSeconds, 0) {
			waited = int64(q.WaitingSeconds)
		}
		out = append(out, pulseQueued{Label: pulseTrunc(q.Label, hostStatusHolderMax), WaitedS: waited, EtaS: pulseSecs(q.EtaSeconds)})
	}
	return out
}

func pulseRunResult(event string, rc *int) string {
	switch {
	case event == "timeout":
		return "timeout"
	case rc == nil || *rc != 0:
		return "fail"
	}
	return "pass"
}

func pulseRecentFrom(w pulseGateWire) []pulseRecent {
	out := []pulseRecent{}
	hist := w.History
	sort.SliceStable(hist, func(i, j int) bool { return hist[i].Epoch > hist[j].Epoch })
	for _, h := range hist {
		if len(out) == pulseMaxRecent {
			break
		}
		ran := int64(0)
		if h.Ran != nil && *h.Ran > 0 && !math.IsInf(*h.Ran, 0) {
			ran = int64(*h.Ran)
		}
		out = append(out, pulseRecent{
			Label: pulseTrunc(h.Label, hostStatusHolderMax), Result: pulseRunResult(h.Event, h.Rc), Rc: h.Rc, RanS: ran,
			EndedAt: int64(h.Epoch) * 1000,
		})
	}
	return out
}

func pulseGateFromWire(w pulseGateWire) pulseGate {
	if g, none := pulseNoGate(w); none {
		return g
	}
	queued := len(w.Queue)
	present := true
	return pulseGate{
		pulseEnv: pulseOK(), InUse: w.InUse, Slots: w.Slots, EffectiveSlots: w.EffectiveSlots,
		ReasonCode: w.ReasonCode, Queued: &queued,
		Holders: pulseHoldersFrom(w), Queue: pulseQueueFrom(w), Recent: pulseRecentFrom(w),
		GatePresent: &present,
	}
}

func pulseClient() *http.Client {
	c := *factoryHTTPClient
	if c.Transport == nil {
		c.Transport = http.DefaultTransport
	}
	return &c
}

func pulseGateSection(deadline time.Time, path string) pulseGate {
	empty := pulseEmptyGate
	if !pulseGateSupported() {
		return empty(pulseState(pulseStatusNoSupp, "no build gate on this OS", ""))
	}
	trafficBase, client, timeout := hostStatusTrafficBase, pulseClient(), factoryProbeTimeout
	g, err := pulseRun(deadline, func(context.Context) (pulseGate, error) {
		var w pulseGateWire
		if code := hostStatusFetchWith(client, timeout, trafficBase()+path, &w); code != "" {
			return pulseGate{}, errors.New(code)
		}
		return pulseGateFromWire(w), nil
	})
	if err != nil {
		code := pulseCode(err)
		if code == "error" {
			code = err.Error()
		}
		return empty(pulseState(pulseStatusDown, "traffic service: "+code, code))
	}
	return g
}

type pulseVitals struct {
	*hostVitalsStatus
	GPUCapW float64
}

type pulseVitalsExtra struct {
	GPU struct {
		GPUs []struct {
			PowerLimitWatts float64 `json:"power_limit_watts"`
		} `json:"gpus"`
	} `json:"gpu"`
}

func pulseVitalsSection(deadline time.Time) (pulseVitals, error) {
	vitalsURL, client, timeout := hostStatusVitalsURL, pulseClient(), factoryProbeTimeout
	return pulseRun(deadline, func(context.Context) (pulseVitals, error) {
		var raw json.RawMessage
		if code := hostStatusFetchWith(client, timeout, vitalsURL(), &raw); code != "" {
			return pulseVitals{}, errors.New(code)
		}
		var w hostVitalsWire
		var x pulseVitalsExtra
		if json.Unmarshal(raw, &w) != nil || json.Unmarshal(raw, &x) != nil {
			return pulseVitals{}, errors.New("bad_json")
		}
		v := pulseVitals{hostVitalsStatus: hostVitalsFromWire(w)}
		if !w.GPU.Stale && len(x.GPU.GPUs) > 0 && x.GPU.GPUs[0].PowerLimitWatts > 0 {
			v.GPUCapW = x.GPU.GPUs[0].PowerLimitWatts
		}
		return v, nil
	})
}

func fp(v float64) *float64 { return &v }

type pulseNative struct {
	Load pulseLoad
	Mem  *pulseNativeMem
}

func pulseVitalsDown(vitErr error) pulseEnv {
	vitCode := ""
	if vitErr != nil {
		vitCode = pulseCode(vitErr)
		if vitCode == "error" {
			vitCode = vitErr.Error()
		}
	}
	return pulseState(pulseStatusDown, "vitals offline", vitCode)
}

func pulseLoadFrom(native pulseNative, nativeErr error) pulseLoad {
	if nativeErr != nil {
		return pulseLoad{pulseEnv: pulseState(pulseStatusDown, "load read failed", pulseCode(nativeErr)), Cores: runtime.NumCPU()}
	}
	return native.Load
}

func pulseMemoryFrom(vit pulseVitals, vitErr error, native pulseNative) pulseMemory {
	mem := pulseMemory{pulseEnv: pulseOK()}
	if native.Mem != nil {
		a, t := native.Mem.Avail, native.Mem.Total
		mem.AvailBytes, mem.TotalBytes = &a, &t
		mem.UsedPct = fp(math.Round(float64(t-a)/float64(t)*1000) / 10)
	}
	if vitErr == nil {
		mem.UsedPct, mem.SwapPct = fp(vit.MemPct), fp(vit.SwapPct)
	}
	if mem.UsedPct == nil {
		mem.pulseEnv = pulseVitalsDown(vitErr)
	}
	return mem
}

func pulseGPUFrom(vit pulseVitals, vitErr error) (pulseGPU, pulsePower) {
	switch {
	case vitErr != nil:
		down := pulseVitalsDown(vitErr)
		return pulseGPU{pulseEnv: down}, pulsePower{pulseEnv: down}
	case vit.GPU == nil:
		none := pulseState(pulseStatusNoSupp, "no GPU reported", "")
		return pulseGPU{pulseEnv: none}, pulsePower{pulseEnv: none}
	}
	g := vit.GPU
	name := g.Name
	gpu := pulseGPU{pulseEnv: pulseOK(), Name: &name, UtilPct: fp(g.UtilPct), MemUsedPct: g.MemUsedPct, TempC: g.TempC}
	if g.MemUsedPct == nil || g.TempC == nil {
		gpu.pulseEnv = pulseState(pulseStatusPart, "some GPU metrics are not supported on this OS", "")
	}
	return gpu, pulsePowerFrom(g.PowerW, vit.GPUCapW)
}

func pulseCPUFrom(vit pulseVitals, vitErr error) pulseCPU {
	if vitErr != nil {
		return pulseCPU{pulseEnv: pulseVitalsDown(vitErr)}
	}
	return pulseCPU{pulseEnv: pulseOK(), Pct: fp(vit.CPUPct), Stale: vit.CPUStale}
}

func pulseResourcesFrom(vit pulseVitals, vitErr error, native pulseNative, nativeErr error, disk pulseDisk) pulseResources {
	res := pulseResources{Disk: disk}
	res.CPU = pulseCPUFrom(vit, vitErr)
	res.Load = pulseLoadFrom(native, nativeErr)
	res.Memory = pulseMemoryFrom(vit, vitErr, native)
	res.GPU, res.Power = pulseGPUFrom(vit, vitErr)
	return res
}

func pulsePowerFrom(draw *float64, capW float64) pulsePower {
	if draw == nil {
		return pulsePower{pulseEnv: pulseState(pulseStatusNoSupp, "power draw is not supported on this OS", "")}
	}
	p := pulsePower{pulseEnv: pulseOK(), GPUDrawW: draw}
	if capW <= 0 {
		p.pulseEnv = pulseState(pulseStatusPart, "power cap is not known", "")
		return p
	}
	capped := capW <= pulseGPUCapCeilW
	p.GPUCapW, p.Capped = fp(capW), &capped
	return p
}

func pulseVolumeFrom(name string, st pulseVolStat) pulseVolume {
	free := st.Avail
	if free > st.Total {
		free = st.Total
	}
	return pulseVolume{Name: name, TotalBytes: st.Total, FreeBytes: free, UsedPct: pulseUsedPct(st.Total, st.Free, st.Avail)}
}

func pulseVolumeName(name string, drives *int) string {
	if name != pulseDriveName {
		return name
	}
	*drives++
	return pulseDriveName + strconv.Itoa(*drives)
}

func pulseReadVolumes(volumePaths func() []pulseVolumePath, stat func(string) (pulseVolStat, error), timeout time.Duration) (pulseDisk, error) {
	out := pulseDisk{pulseEnv: pulseOK(), Volumes: []pulseVolume{}}
	seen := map[string]bool{}
	var firstErr error
	vols := volumePaths()
	paths := make([]string, len(vols))
	for i, p := range vols {
		paths[i] = p.Path
	}
	drives := 0
	for i, r := range hostDiskStatAll(paths, stat, timeout) {
		if r.err != nil {
			pulseVolumeName(vols[i].Name, &drives)
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		if pulseVolDup(seen, r.st.ID) {
			continue
		}
		out.Volumes = append(out.Volumes, pulseVolumeFrom(pulseVolumeName(vols[i].Name, &drives), r.st))
	}
	if len(out.Volumes) == 0 && firstErr != nil {
		return pulseDisk{}, firstErr
	}
	return out, nil
}

func pulseDiskSection(deadline time.Time) pulseDisk {
	volumePaths := pulseVolumePaths
	timeout := hostDiskStatTimeout
	d, err := pulseRun(deadline, func(context.Context) (pulseDisk, error) {
		return pulseReadVolumes(volumePaths, pulseStatVolume, timeout)
	})
	switch {
	case errors.Is(err, errPulseUnsupported):
		return pulseDisk{pulseEnv: pulseState(pulseStatusNoSupp, "disk figures are not supported on this OS", ""), Volumes: []pulseVolume{}}
	case err != nil:
		return pulseDisk{pulseEnv: pulseState(pulseStatusDown, "disk read failed", pulseCode(err)), Volumes: []pulseVolume{}}
	}
	return d
}

func pulseNativeSection(deadline time.Time) (pulseNative, error) {
	return pulseRun(deadline, func(context.Context) (pulseNative, error) {
		n := pulseNative{Load: pulseReadLoad()}
		if m, ok := pulseReadMemory(); ok {
			n.Mem = &m
		}
		return n, nil
	})
}

func pulseTodayCounts(ctx context.Context, d *db.DB, now time.Time) (pulseToday, error) {
	var t pulseToday
	if d == nil || d.SQLDB() == nil {
		return t, errors.New("no audit database")
	}
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rows, err := d.SQLDB().QueryContext(ctx,
		`SELECT decision, COUNT(*) FROM audit_log
		 WHERE timestamp >= ? AND timestamp < ? AND tool != '__session'
		 GROUP BY decision LIMIT 16`, dayStart.Unix(), dayStart.AddDate(0, 0, 1).Unix())
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var dec string
		var n int64
		if err := rows.Scan(&dec, &n); err != nil {
			return t, err
		}
		t.Total += n
		addDecision(&t.pulseDecisions, dec, n)
	}
	return t, rows.Err()
}

func addDecision(d *pulseDecisions, decision string, n int64) {
	switch decision {
	case "allow":
		d.Allow += n
	case "block":
		d.Block += n
	case "ask":
		d.Ask += n
	}
}

func pulseSessionDecisions(ctx context.Context, d *db.DB, ids []string) (map[string]*pulseDecisions, error) {
	out := map[string]*pulseDecisions{}
	if len(ids) == 0 {
		return out, nil
	}
	if d == nil || d.SQLDB() == nil {
		return nil, errors.New("no audit database")
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := d.SQLDB().QueryContext(ctx,
		`SELECT session_id, decision, COUNT(*) FROM audit_log
		 WHERE session_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
		   AND tool != '__session' AND decision IN ('allow','block','ask')
		 GROUP BY session_id, decision`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, dec string
		var n int64
		if err := rows.Scan(&id, &dec, &n); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = &pulseDecisions{}
		}
		addDecision(out[id], dec, n)
	}
	return out, rows.Err()
}

func pulseStatusOf(dormant, recovering, busy bool) string {
	switch {
	case dormant:
		return "dormant"
	case recovering:
		return "recovering"
	case busy:
		return "busy"
	}
	return "idle"
}

func pulseSessionIDs(rows []terminalSessionJSON) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.AgentSessionID != "" {
			ids = append(ids, row.AgentSessionID)
		}
	}
	return ids
}

type pulseLookups struct {
	usage            map[string]tokenstore.SessionUsageRow
	decisions        map[string]*pulseDecisions
	usageErr, decErr error
}

func (r *Router) pulseLookup(deadline time.Time, ids []string) pulseLookups {
	var l pulseLookups
	var wg sync.WaitGroup
	usageFn := pulseTokenUsage
	wg.Add(2)
	go func() {
		defer wg.Done()
		l.usage, l.usageErr = pulseRun(deadline, func(ctx context.Context) (map[string]tokenstore.SessionUsageRow, error) {
			return usageFn(ctx, ids)
		})
	}()
	go func() {
		defer wg.Done()
		l.decisions, l.decErr = pulseRun(deadline, func(ctx context.Context) (map[string]*pulseDecisions, error) {
			return pulseSessionDecisions(ctx, r.db, ids)
		})
	}()
	wg.Wait()
	return l
}

func pulseApplyUsage(s *pulseSession, u tokenstore.SessionUsageRow) {
	s.Tokens = &pulseTokens{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens, Total: u.TotalTokens}
	cost, model := u.CostUsd, u.Model
	s.CostUsd = &cost
	if model != "" {
		s.Model = &model
	}
}

func pulseSessionFrom(row terminalSessionJSON, now time.Time, l pulseLookups) pulseSession {
	s := pulseSession{
		ID: row.ID, Title: pulseTrunc(row.Title, pulseTitleMax), Agent: row.Agent,
		Status:    pulseStatusOf(row.Dormant, row.Recovering, row.HookBusy || row.HookBgTasks > 0),
		StartedAt: row.Created.UnixMilli(), ContextPct: row.ContextPct,
	}
	if d := now.Sub(row.Created); d > 0 {
		s.DurationS = int64(d / time.Second)
	}
	if row.AgentSessionID == "" {
		return s
	}
	if u, ok := l.usage[row.AgentSessionID]; ok {
		pulseApplyUsage(&s, u)
	}
	s.Decisions = l.decisions[row.AgentSessionID]
	return s
}

func pulsePartialState(todayErr error, l pulseLookups) (env pulseEnv, ok bool) {
	for _, f := range []struct {
		err  error
		what string
	}{{todayErr, "audit counts"}, {l.usageErr, "token totals"}, {l.decErr, "audit counts"}} {
		if f.err == nil {
			continue
		}
		code := pulseCode(f.err)
		if code == "error" {
			code = "lookup_failed"
		}
		return pulseState(pulseStatusPart, f.what+" not available", code), true
	}
	return env, false
}

func pulseShownRows(rows []terminalSessionJSON) []terminalSessionJSON {
	out := make([]terminalSessionJSON, 0, len(rows))
	for _, row := range rows {
		if row.Shown {
			out = append(out, row)
		}
	}
	if len(out) == 0 {
		return rows
	}
	return out
}

func (r *Router) pulseSessionsSection(start, now time.Time) pulseSessions {
	deadline := start.Add(pulseSectionBudget)
	out := pulseSessions{pulseEnv: pulseOK(), Items: []pulseSession{}}
	if r.termHub == nil {
		out.pulseEnv = pulseState(pulseStatusDown, "terminal manager not running", "no_terminal")
		return out
	}
	var wg sync.WaitGroup
	var todayErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		out.Today, todayErr = pulseRun(deadline, func(ctx context.Context) (pulseToday, error) {
			return pulseTodayCounts(ctx, r.db, now)
		})
	}()

	rows := pulseShownRows(r.listTerminalSessionsJSON())
	if len(rows) > pulseMaxSessions {
		rows = rows[:pulseMaxSessions]
	}
	lookups := r.pulseLookup(deadline, pulseSessionIDs(rows))
	wg.Wait()

	for _, row := range rows {
		out.Items = append(out.Items, pulseSessionFrom(row, now, lookups))
	}
	if env, partial := pulsePartialState(todayErr, lookups); partial {
		out.pulseEnv = env
	}
	return out
}

func (r *Router) pulseCompute() (etag string, body []byte) {
	start := pulseNow()
	deadline := start.Add(pulseSectionBudget)
	b := pulseBody{Version: pulseVersion, TTLS: pulseTTLSeconds}
	hostname, _ := os.Hostname()
	b.Host = pulseHostInfo{Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, SSGVersion: r.version}

	var vit pulseVitals
	var vitErr, nativeErr error
	var native pulseNative
	var disk pulseDisk
	var wg sync.WaitGroup
	run := func(f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	mem := r.pulseLast()
	run(func() { b.Gates.Build = mem.gate("build", pulseGateSection(deadline, "/api/state"), pulseNow()) })
	run(func() { b.Gates.Test = mem.gate("test", pulseGateSection(deadline, "/api/test-state"), pulseNow()) })
	run(func() { b.Gates.Push = mem.gate("push", pulseGateSection(deadline, "/api/push-state"), pulseNow()) })
	run(func() { vit, vitErr = pulseVitalsSection(deadline) })
	run(func() { native, nativeErr = pulseNativeSection(deadline) })
	run(func() { disk = mem.diskBlock(pulseDiskSection(deadline)) })
	run(func() { b.Sessions = r.pulseSessionsSection(start, start) })
	wg.Wait()

	b.Resources = pulseResourcesFrom(vit, vitErr, native, nativeErr, disk)
	b.Errors = pulseErrors(&b)

	b.FetchedAt = 0
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	b.FetchedAt = start.UnixMilli()
	body, err := json.Marshal(b)
	if err != nil {
		body = []byte(`{"version":1,"errors":[{"section":"body","code":"marshal"}]}`)
	}
	return etag, body
}

func pulseErrors(b *pulseBody) []pulseError {
	out := []pulseError{}
	for _, s := range []struct {
		name string
		env  pulseEnv
	}{
		{"gates.build", b.Gates.Build.pulseEnv}, {"gates.test", b.Gates.Test.pulseEnv}, {"gates.push", b.Gates.Push.pulseEnv},
		{"cpu", b.Resources.CPU.pulseEnv}, {"memory", b.Resources.Memory.pulseEnv}, {"load", b.Resources.Load.pulseEnv},
		{"disk", b.Resources.Disk.pulseEnv}, {"gpu", b.Resources.GPU.pulseEnv}, {"power", b.Resources.Power.pulseEnv},
		{"sessions", b.Sessions.pulseEnv},
	} {
		if s.env.code != "" {
			out = append(out, pulseError{Section: s.name, Code: s.env.code})
		}
	}
	return out
}

const pulseGateStaleMax = hostGateStaleMax

type pulseLastGood struct {
	mu    sync.Mutex
	gates map[string]pulseGateMemo
	disk  *pulseDisk
}

type pulseGateMemo struct {
	gate pulseGate
	at   time.Time
}

var pulseLastGoods sync.Map

func (r *Router) pulseLast() *pulseLastGood {
	v, _ := pulseLastGoods.LoadOrStore(r, &pulseLastGood{})
	return v.(*pulseLastGood)
}

func pulseStaleReason(g pulseEnv) string {
	reason := "last good value"
	if g.Reason != nil {
		reason += " (" + *g.Reason + ")"
	}
	return reason
}

func (m *pulseLastGood) gate(name string, g pulseGate, now time.Time) pulseGate {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case g.Status == pulseStatusOK:
		if m.gates == nil {
			m.gates = map[string]pulseGateMemo{}
		}
		m.gates[name] = pulseGateMemo{gate: g, at: now}
		return g
	case g.code == "" || g.code == "no_gate" || g.code == "refused":
		delete(m.gates, name)
		return g
	}
	last, ok := m.gates[name]
	if !ok {
		return g
	}
	age := now.Sub(last.at)
	if age > pulseGateStaleMax {
		delete(m.gates, name)
		return g
	}
	out := last.gate
	out.pulseEnv = pulseState(pulseStatusOK, pulseStaleReason(g.pulseEnv), g.code)
	out.Stale = true
	if age > 0 {
		out.AgeSec = int(age / time.Second)
	}
	return out
}

func (m *pulseLastGood) diskBlock(d pulseDisk) pulseDisk {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case d.Status == pulseStatusOK:
		saved := d
		m.disk = &saved
		return d
	case d.code == "" || m.disk == nil:
		return d
	}
	out := *m.disk
	out.pulseEnv = pulseState(pulseStatusOK, pulseStaleReason(d.pulseEnv), d.code)
	out.Stale = true
	out.Volumes = make([]pulseVolume, len(m.disk.Volumes))
	for i, v := range m.disk.Volumes {
		v.Stale = true
		out.Volumes[i] = v
	}
	return out
}

type remotePulseCache struct {
	mu       sync.Mutex
	at       time.Time
	etag     string
	body     []byte
	inflight chan struct{}
}

var remotePulseCaches sync.Map

func (c *remotePulseCache) get(compute func() (string, []byte)) (etag string, body []byte) {
	for {
		c.mu.Lock()
		if c.inflight == nil && c.body != nil && pulseNow().Sub(c.at) < pulseCacheTTL {
			etag, body = c.etag, c.body
			c.mu.Unlock()
			return etag, body
		}
		if c.inflight != nil {
			wait := c.inflight
			c.mu.Unlock()
			<-wait
			c.mu.Lock()
			etag, body = c.etag, c.body
			c.mu.Unlock()
			if body != nil {
				return etag, body
			}
			continue
		}
		done := make(chan struct{})
		c.inflight = done
		c.mu.Unlock()

		return c.fill(done, compute)
	}
}

func (c *remotePulseCache) fill(done chan struct{}, compute func() (string, []byte)) (etag string, body []byte) {
	defer func() {
		if recover() != nil {
			etag, body = pulseUnavailableBody()
		}
		c.mu.Lock()
		c.inflight = nil
		c.mu.Unlock()
		close(done)
	}()
	tag, raw := compute()
	c.mu.Lock()
	c.etag, c.body, c.at = tag, raw, pulseNow()
	etag, body = c.etag, c.body
	c.mu.Unlock()
	return etag, body
}

func pulseUnavailableBody() (etag string, body []byte) {
	env := pulseState(pulseStatusDown, "internal error", "panic")
	gate := pulseGate{pulseEnv: env, Holders: []pulseHolder{}, Queue: []pulseQueued{}, Recent: []pulseRecent{}}
	hostname, _ := os.Hostname()
	b := pulseBody{
		Version: pulseVersion, TTLS: pulseTTLSeconds,
		Host:      pulseHostInfo{Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH},
		Gates:     pulseGates{Build: gate, Test: gate, Push: gate},
		Resources: pulseResources{CPU: pulseCPU{pulseEnv: env}, Memory: pulseMemory{pulseEnv: env}, Load: pulseLoad{pulseEnv: env, Cores: runtime.NumCPU()}, Disk: pulseDisk{pulseEnv: env, Volumes: []pulseVolume{}}, GPU: pulseGPU{pulseEnv: env}, Power: pulsePower{pulseEnv: env}},
		Sessions:  pulseSessions{pulseEnv: env, Items: []pulseSession{}},
	}
	b.Errors = pulseErrors(&b)
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	b.FetchedAt = pulseNow().UnixMilli()
	body, _ = json.Marshal(b)
	return `"` + hex.EncodeToString(sum[:8]) + `"`, body
}

func (r *Router) handleRemotePulse(w http.ResponseWriter, req *http.Request) {
	v, _ := remotePulseCaches.LoadOrStore(r, &remotePulseCache{})
	etag, body := v.(*remotePulseCache).get(r.pulseCompute)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-store")
	if inm := req.Header.Get("If-None-Match"); inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (r *Router) registerRemotePulse() {
	r.mux.HandleFunc("GET /api/remote/pulse", r.handleRemotePulse)
}
