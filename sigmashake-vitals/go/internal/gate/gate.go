package gate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type GateEvent struct {
	TS     time.Time `json:"ts"`
	Event  string    `json:"event"`
	Gate   string    `json:"gate"`
	PID    int       `json:"pid"`
	Slot   int       `json:"slot"`
	Label  string    `json:"label"`
	Cwd    string    `json:"cwd"`
	Waited int       `json:"waited"`
	Ran    int       `json:"ran"`
	RC     int       `json:"rc"`
	Reason string    `json:"reason"`
}

type cbState int

const (
	cbClosed cbState = iota
	cbOpen
	cbHalfOpen
)

const (
	cbOpenThreshold = 3
	cbCooldown      = 15 * time.Second
	spawnTimeout    = 5 * time.Second
)

type breaker struct {
	mu                  sync.Mutex
	state               cbState
	consecutiveFailures int
	openedAt            time.Time
	lastGood            *vmodel.Gate
}

func (b *breaker) canProbe(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case cbClosed, cbHalfOpen:
		return true
	case cbOpen:
		if now.Sub(b.openedAt) >= cbCooldown {
			b.state = cbHalfOpen
			return true
		}
		return false
	}
	return false
}

func (b *breaker) onSuccess(g vmodel.Gate) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = cbClosed
	b.consecutiveFailures = 0
	b.openedAt = time.Time{}
	b.lastGood = &g
}

func (b *breaker) onFailure(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consecutiveFailures++
	if b.consecutiveFailures >= cbOpenThreshold {
		if b.state != cbOpen {
			b.state = cbOpen
			b.openedAt = now
		}
	}
}

func (b *breaker) lastKnownGood(name string) vmodel.Gate {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastGood != nil {
		g := *b.lastGood
		g.Healthy = false
		g.Stale = true
		return g
	}
	return vmodel.Gate{Name: name, Healthy: false, Stale: true}
}

type spawnFn func(gateName string) ([]byte, error)

type Reader struct {
	repoRoot string
	lockDir  string
	spawn    spawnFn
	breakers map[string]*breaker
	mu       sync.Mutex
	clock    func() time.Time
	goos     string
	alive    func(pid int) bool
	scan     lockScan
	scanAt   time.Time
}

const scanReuse = 2 * time.Second

const maxLeaseBytes = 64 * 1024

const maxSlotNo = 64

const NoGateNote = "No build gate on this host. The lock directory has no gate files."

const eventsOnlyNote = "This host has gate events files and no slot files. The page shows the gate events only."

const unreadableNote = "The reader cannot read the lock directory. The slot state is unknown."

const unreadableCode = "unreadable"

const eventsOnlyCode = "events-only"

func (r *Reader) osName() string {
	if r.goos != "" {
		return r.goos
	}
	return runtime.GOOS
}

func (r *Reader) spawns() bool {
	return r.osName() == "linux"
}

const LightGate = "light"

const legacyLightCeiling = 1

var gateNames = []string{"build", "test", "push", LightGate}

func New(repoRoot string) *Reader {
	r := &Reader{
		repoRoot: repoRoot,
		lockDir:  resolveLockDir(),
		breakers: make(map[string]*breaker),
		goos:     runtime.GOOS,
	}
	r.spawn = r.realSpawn
	return r
}

func NewWithSpawn(repoRoot string, spawn func(gateName string) ([]byte, error)) *Reader {
	r := &Reader{
		repoRoot: repoRoot,
		lockDir:  resolveLockDir(),
		breakers: make(map[string]*breaker),
		spawn:    spawn,
		goos:     "linux",
	}
	return r
}

func resolveLockDir() string {
	if d := os.Getenv("BUILD_GATE_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("~", ".sigmashake", "locks")
	}
	return filepath.Join(home, ".sigmashake", "locks")
}

func (r *Reader) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

func (r *Reader) getBreaker(gate string) *breaker {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.breakers[gate]; ok {
		return b
	}
	b := &breaker{}
	r.breakers[gate] = b
	return b
}

func (r *Reader) Read() []vmodel.Gate {
	if !r.spawns() {
		return r.readLeases()
	}
	gates := make([]vmodel.Gate, 0, len(gateNames))
	for _, name := range gateNames {
		gates = append(gates, r.readOne(name))
	}
	return gates
}

func (r *Reader) eventsPath(name string) string {
	return filepath.Join(r.lockDir, name+".events.jsonl")
}

type lockScan struct {
	files      map[string]bool
	maxSlot    map[string]int
	unreadable bool
}

func slotName(name string) (string, int, bool) {
	name = strings.TrimSuffix(name, ".meta")
	i := strings.LastIndex(name, ".slot-")
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(name[i+len(".slot-"):])
	if err != nil || n < 1 || n > maxSlotNo {
		return "", 0, false
	}
	return name[:i], n, true
}

func (r *Reader) scanLockDir() lockScan {
	ents, err := os.ReadDir(r.lockDir)
	if err != nil {
		return lockScan{unreadable: !errors.Is(err, fs.ErrNotExist)}
	}
	s := lockScan{files: make(map[string]bool, len(ents)), maxSlot: map[string]int{}}
	for _, e := range ents {
		if e.Type().IsRegular() {
			s.files[e.Name()] = true
		}
		if g, n, ok := slotName(e.Name()); ok && n > s.maxSlot[g] {
			s.maxSlot[g] = n
		}
	}
	return s
}

func (r *Reader) scanForNote() lockScan {
	r.mu.Lock()
	s, at := r.scan, r.scanAt
	r.mu.Unlock()
	if s.files != nil || s.unreadable {
		if d := r.now().Sub(at); d >= 0 && d < scanReuse {
			return s
		}
	}
	return r.scanLockDir()
}

func (s lockScan) has(name string) bool {
	return s.files[name+".events.jsonl"] || s.maxSlot[name] > 0
}

func (s lockScan) slotCount(name string) int {
	return s.maxSlot[name]
}

func (r *Reader) readLeases() []vmodel.Gate {
	s := r.scanLockDir()
	r.mu.Lock()
	r.scan, r.scanAt = s, r.now()
	r.mu.Unlock()
	gates := make([]vmodel.Gate, 0, len(gateNames))
	for _, name := range gateNames {
		switch {
		case s.unreadable:
			gates = append(gates, unreadableGate(name))
		case !s.has(name):
		case s.slotCount(name) == 0:
			gates = append(gates, vmodel.Gate{
				Name:       name,
				Healthy:    false,
				Reason:     eventsOnlyNote,
				ReasonCode: eventsOnlyCode,
			})
		default:
			gates = append(gates, r.leaseGate(s, name, s.slotCount(name)))
		}
	}
	return gates
}

func unreadableGate(name string) vmodel.Gate {
	return vmodel.Gate{Name: name, Healthy: false, Reason: unreadableNote, ReasonCode: unreadableCode}
}

func (r *Reader) leaseGate(s lockScan, name string, n int) vmodel.Gate {
	now := r.now()
	g := vmodel.Gate{Name: name, Slots: n, Ceiling: n, Healthy: true}
	for i := 1; i <= n; i++ {
		slot, ok := r.leaseSlot(name, i, now)
		if !ok {
			return unreadableGate(name)
		}
		if slot.Busy {
			g.InUse++
		}
		g.Slot = append(g.Slot, slot)
	}
	g.Reason, g.ReasonCode = "unknown (probe skipped)", "unknown"
	r.applyVerdict(&g, s, now)
	return g
}

func (r *Reader) leaseSlot(name string, i int, now time.Time) (vmodel.GateSlot, bool) {
	raw, err := readBounded(filepath.Join(r.lockDir, name+".slot-"+strconv.Itoa(i)+".meta"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return vmodel.GateSlot{}, false
	}
	slot := vmodel.GateSlot{N: i}
	alive := r.alive
	if alive == nil {
		alive = pidAlive
	}
	m, ok := parseLeaseMeta(raw, now)
	if !ok {
		return slot, len(raw) == 0
	}
	if !alive(m.pid) {
		return slot, true
	}
	return vmodel.GateSlot{N: i, Busy: true, PID: m.pid, Label: m.label, Cwd: m.cwd, HeldSeconds: m.held}, true
}

func (r *Reader) applyVerdict(g *vmodel.Gate, s lockScan, now time.Time) {
	if g.Slots == 1 {
		g.EffectiveSlots, g.Reason, g.ReasonCode = 1, "strict serialize (ceiling=1)", "ceiling"
		return
	}
	if !s.files[g.Name+".widen.cache"] {
		return
	}
	raw, err := readBounded(filepath.Join(r.lockDir, g.Name+".widen.cache"))
	v, ok := parseWidenCache(raw, now)
	if err != nil || !ok {
		return
	}
	g.Widen, g.EffectiveSlots, g.Reason, g.ReasonCode = v.widen, 1, v.why, v.code
	if v.widen {
		g.EffectiveSlots = g.Slots
	}
}

func readBounded(path string) ([]byte, error) {
	if info, err := os.Lstat(path); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("gate: not a regular file: " + path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("gate: not a regular file: " + path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxLeaseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLeaseBytes {
		return nil, errors.New("gate: file is too big: " + path)
	}
	return raw, nil
}

type widenVerdict struct {
	widen bool
	why   string
	code  string
}

const widenTTL = 10 * time.Second

func parseWidenCache(raw []byte, now time.Time) (widenVerdict, bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	epochTok, payload, ok := strings.Cut(strings.TrimSpace(line), " ")
	if !ok {
		return widenVerdict{}, false
	}
	epoch, err := strconv.ParseInt(epochTok, 10, 64)
	if err != nil || epoch < 0 || strings.HasPrefix(epochTok, "+") {
		return widenVerdict{}, false
	}
	verdict, why, ok := strings.Cut(payload, "|")
	if !ok {
		return widenVerdict{}, false
	}
	age := now.Unix() - epoch
	if age >= int64(widenTTL/time.Second) || age < -5 {
		return widenVerdict{}, false
	}
	return widenVerdict{widen: verdict == "widen", why: why, code: widenReasonCode(verdict == "widen", why)}, true
}

func widenReasonCode(widen bool, why string) string {
	if widen {
		return "ok"
	}
	for _, c := range []struct{ sub, code string }{
		{"ceiling=1", "ceiling"},
		{"low RAM", "mem-floor"},
		{"memory pressure", "mem-pressure"},
		{"caps not armed", "caps"},
		{"box busy", "gpu-busy"},
		{"power-guard unavail", "power-guard-unavail"},
		{"power-guard load", "power-guard-unavail"},
		{"power probe", "power-probe"},
	} {
		if strings.Contains(why, c.sub) {
			return c.code
		}
	}
	return "unknown"
}

type leaseMeta struct {
	pid        int
	label, cwd string
	held       int
}

func parseLeaseMeta(raw []byte, now time.Time) (leaseMeta, bool) {
	text := strings.TrimSpace(string(raw))
	if first, _, _ := strings.Cut(text, "\n"); strings.HasPrefix(first, "{") {
		return parseJSONLease(first, now)
	}
	return parseLegacyLease(text, now)
}

func parseLegacyLease(text string, now time.Time) (leaseMeta, bool) {
	var m leaseMeta
	var start string
	for _, line := range strings.Split(text, "\n") {
		applyLegacyLine(&m, &start, strings.TrimSpace(line))
	}
	if t, err := time.Parse(time.RFC3339, start); err == nil {
		m.held = heldSince(now, t)
	}
	return m, m.pid > 0
}

func applyLegacyLine(m *leaseMeta, start *string, line string) {
	switch {
	case strings.HasPrefix(line, "label="):
		m.label = strings.TrimPrefix(line, "label=")
	case strings.HasPrefix(line, "cwd="):
		m.cwd = strings.TrimPrefix(line, "cwd=")
	case strings.Contains(line, "pid="):
		for _, tok := range strings.Fields(line) {
			applyLegacyToken(m, start, tok)
		}
	}
}

func applyLegacyToken(m *leaseMeta, start *string, tok string) {
	if v, ok := strings.CutPrefix(tok, "pid="); ok {
		m.pid = 0
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && validPID(n) {
			m.pid = int(n)
		}
		return
	}
	if v, ok := strings.CutPrefix(tok, "start="); ok {
		*start = v
	}
}

func parseJSONLease(line string, now time.Time) (leaseMeta, bool) {
	var o struct {
		PID   float64 `json:"pid"`
		TSMs  float64 `json:"ts_ms"`
		Label string  `json:"label"`
		Cwd   string  `json:"cwd"`
	}
	if json.Unmarshal([]byte(line), &o) != nil {
		return leaseMeta{}, false
	}
	m := leaseMeta{label: o.Label, cwd: o.Cwd}
	if o.PID == math.Trunc(o.PID) && o.PID >= 1 && o.PID <= math.MaxInt32 {
		m.pid = int(o.PID)
	}
	if o.TSMs > 0 {
		m.held = heldSince(now, time.UnixMilli(int64(o.TSMs)))
	}
	return m, m.pid > 0
}

func validPID(n int64) bool {
	return n > 0 && n <= math.MaxInt32
}

func heldSince(now, start time.Time) int {
	if d := int(now.Sub(start) / time.Second); d > 0 {
		return d
	}
	return 0
}

func pidAlive(pid int) bool {
	if !validPID(int64(pid)) {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer p.Release()
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM) || runtime.GOOS == "windows"
}

func (r *Reader) Present() bool {
	if r.spawns() {
		return true
	}
	s := r.scanForNote()
	if s.unreadable {
		return true
	}
	for _, name := range gateNames {
		if s.has(name) {
			return true
		}
	}
	return false
}

func (r *Reader) Note() string {
	if r.spawns() {
		return ""
	}
	s := r.scanForNote()
	if s.unreadable {
		return unreadableNote
	}
	present := false
	for _, name := range gateNames {
		if s.slotCount(name) > 0 {
			return ""
		}
		present = present || s.has(name)
	}
	if present {
		return eventsOnlyNote
	}
	return NoGateNote
}

func (r *Reader) readOne(name string) vmodel.Gate {
	b := r.getBreaker(name)
	now := r.now()

	if !b.canProbe(now) {
		return b.lastKnownGood(name)
	}

	raw, err := r.spawn(name)
	if err != nil {
		b.onFailure(r.now())
		return b.lastKnownGood(name)
	}

	g, ok := parseStatusJSON(name, raw)
	if !ok {
		b.onFailure(r.now())
		return b.lastKnownGood(name)
	}

	markProbeSkipped(&g)
	g.Healthy = true
	g.Stale = false
	b.onSuccess(g)
	return g
}

func markProbeSkipped(g *vmodel.Gate) {
	if g.ReasonCode != "power-probe" {
		return
	}
	g.EffectiveSlots = 0
	g.Widen = false
	g.Reason = "unknown (probe skipped)"
	g.ReasonCode = "unknown"
}

func spawnEnv(base []string, gateName string) []string {
	return append(append([]string(nil), base...), "BUILD_GATE_NAME="+gateName, "BUILD_GATE_POWER_PROBE=false")
}

func (r *Reader) RecentEvents(gateName string, n int) []GateEvent {
	if n <= 0 {
		return nil
	}
	return readTailEvents(r.eventsPath(gateName), n)
}

type rawStatusJSON struct {
	Gate           string        `json:"gate"`
	Slots          int           `json:"slots"`
	Ceiling        int           `json:"ceiling"`
	EffectiveSlots int           `json:"effective_slots"`
	Widen          bool          `json:"widen"`
	Reason         string        `json:"reason"`
	ReasonCode     string        `json:"reason_code"`
	LockDir        string        `json:"lock_dir"`
	InUse          int           `json:"in_use"`
	Slot           []rawSlotJSON `json:"slot"`
}

type rawSlotJSON struct {
	N           int             `json:"n"`
	Busy        bool            `json:"busy"`
	PID         json.RawMessage `json:"pid"`
	Start       json.RawMessage `json:"start"`
	Label       json.RawMessage `json:"label"`
	Cwd         json.RawMessage `json:"cwd"`
	HeldSeconds json.RawMessage `json:"held_seconds"`
}

type rawLightFieldsJSON struct {
	LightCeiling *int    `json:"light_ceiling"`
	TierWhy      *string `json:"tier_why"`
}

func parseStatusJSON(name string, raw []byte) (vmodel.Gate, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return vmodel.Gate{}, false
	}

	var s rawStatusJSON
	if err := json.Unmarshal(raw, &s); err != nil {
		return vmodel.Gate{}, false
	}
	var lf rawLightFieldsJSON
	if err := json.Unmarshal(raw, &lf); err != nil {
		return vmodel.Gate{}, false
	}
	if name == LightGate && lf.LightCeiling == nil && lf.TierWhy == nil {
		s.Slots = min(s.Slots, legacyLightCeiling)
		s.Ceiling = min(s.Ceiling, legacyLightCeiling)
		s.EffectiveSlots = min(s.EffectiveSlots, legacyLightCeiling)
	}

	g := vmodel.Gate{
		Name:           s.Gate,
		Slots:          s.Slots,
		Ceiling:        s.Ceiling,
		EffectiveSlots: s.EffectiveSlots,
		Widen:          s.Widen,
		Reason:         s.Reason,
		ReasonCode:     s.ReasonCode,
		InUse:          s.InUse,
	}
	if g.Name == "" {
		g.Name = name
	}

	for _, rs := range s.Slot {
		slot := vmodel.GateSlot{
			N:    rs.N,
			Busy: rs.Busy,
		}
		slot.PID = nullableInt(rs.PID)
		slot.HeldSeconds = nullableInt(rs.HeldSeconds)
		slot.Label = nullableString(rs.Label)
		slot.Cwd = nullableString(rs.Cwd)
		g.Slot = append(g.Slot, slot)
	}

	return g, true
}

func nullableInt(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var v int
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0
	}
	return v
}

func nullableString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	return v
}

type rawEventJSON struct {
	TS     string          `json:"ts"`
	Event  string          `json:"event"`
	Gate   string          `json:"gate"`
	PID    int             `json:"pid"`
	Slot   json.RawMessage `json:"slot"`
	Label  string          `json:"label"`
	Cwd    string          `json:"cwd"`
	Waited json.RawMessage `json:"waited"`
	Ran    json.RawMessage `json:"ran"`
	RC     json.RawMessage `json:"rc"`
	Reason string          `json:"reason"`
}

func parseEventLine(line []byte) (GateEvent, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return GateEvent{}, false
	}

	var raw rawEventJSON
	if err := json.Unmarshal(line, &raw); err != nil {
		return GateEvent{}, false
	}

	ts, err := time.Parse(time.RFC3339, raw.TS)
	if err != nil {
		ts, err = time.Parse(time.RFC3339Nano, raw.TS)
		if err != nil {
			ts = time.Time{}
		}
	}

	ev := GateEvent{
		TS:     ts,
		Event:  raw.Event,
		Gate:   raw.Gate,
		PID:    raw.PID,
		Slot:   nullableIntOrNeg(raw.Slot),
		Label:  raw.Label,
		Cwd:    raw.Cwd,
		Waited: nullableIntOrNeg(raw.Waited),
		Ran:    nullableIntOrNeg(raw.Ran),
		RC:     nullableIntOrNeg(raw.RC),
		Reason: raw.Reason,
	}
	return ev, true
}

func nullableIntOrNeg(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return -1
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return -1
	}
	return int(f)
}

const maxTailBytes = 4 * 1024 * 1024

func readTailEvents(path string, n int) []GateEvent {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil
	}
	size := info.Size()
	if size == 0 {
		return nil
	}

	readSize := int64(maxTailBytes)
	if size < readSize {
		readSize = size
	}
	offset := size - readSize
	if _, err := f.Seek(offset, 0); err != nil {
		return nil
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 256*1024)
	var lines [][]byte
	for scanner.Scan() {
		b := scanner.Bytes()
		if len(b) > 0 {
			cp := make([]byte, len(b))
			copy(cp, b)
			lines = append(lines, cp)
		}
	}

	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	events := make([]GateEvent, 0, len(lines))
	for _, l := range lines {
		ev, ok := parseEventLine(l)
		if ok {
			events = append(events, ev)
		}
	}

	return events
}
