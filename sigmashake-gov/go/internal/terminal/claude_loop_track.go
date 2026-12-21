package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
)

const (
	claudeLoopModeFixed   = "fixed"
	claudeLoopModeDynamic = "dynamic"

	claudeLoopLineMax       = 4 << 20
	claudeLoopChunk         = 256 << 10
	claudeLoopMaxPending    = 64
	claudeLoopMaxFires      = 8192
	claudeLoopMaxID         = 128
	claudeLoopScheduleMax   = 64
	claudeLoopOverdueMs     = int64(45 * time.Minute / time.Millisecond)
	claudeLoopRescheduleMs  = int64(6 * time.Hour / time.Millisecond)
	claudeLoopFixedMaxAgeMs = int64(7 * 24 * time.Hour / time.Millisecond)
	claudeLoopSlashGraceMs  = int64(10 * time.Minute / time.Millisecond)
	claudeLoopMaxText       = 128
)

type claudeLoopRun struct {
	mode           string
	intervalSec    int64
	schedule       string
	iterations     int
	nextAt         int64
	startedAt      int64
	lastFireAt     int64
	lastScheduleAt int64
	wakeups        int
	slash          bool
	jobID          string
}

func (r *claudeLoopRun) expired(now int64) bool {
	if r.mode == claudeLoopModeFixed {
		return now-r.startedAt > claudeLoopFixedMaxAgeMs
	}
	if r.nextAt > 0 {
		return now > r.nextAt+claudeLoopOverdueMs && r.lastFireAt < r.nextAt
	}
	return now > max(r.lastFireAt, r.startedAt)+claudeLoopRescheduleMs
}

func (r *claudeLoopRun) endedByHook(known bool, count int, reportMs, readAtMs int64) bool {
	if r.mode != claudeLoopModeFixed || !known || count != 0 || reportMs <= r.lastScheduleAt || readAtMs < reportMs {
		return false
	}
	return r.jobID != "" || reportMs-r.lastScheduleAt >= claudeLoopSlashGraceMs
}

const (
	claudeLoopPendCron = iota
	claudeLoopPendWake
	claudeLoopPendStop
	claudeLoopPendDelete
)

type claudeLoopPending struct {
	id        []byte
	kind      int
	recurring bool
	cron      string
	delay     int64
	deleteID  string
}

type claudeLoopTracker struct {
	sid      string
	fi       os.FileInfo
	off      int64
	partial  []byte
	skipping bool
	run      *claudeLoopRun
	fires    map[string]struct{}
	cronIDs  map[string]struct{}
	pending  []claudeLoopPending
}

func newClaudeLoopTracker(sid string) *claudeLoopTracker {
	return &claudeLoopTracker{sid: sid, fires: map[string]struct{}{}, cronIDs: map[string]struct{}{}}
}

func (t *claudeLoopTracker) reset() {
	t.fi, t.off, t.partial, t.skipping = nil, 0, nil, false
	t.run, t.pending = nil, nil
	t.fires, t.cronIDs = map[string]struct{}{}, map[string]struct{}{}
}

func (t *claudeLoopTracker) endByHook(known bool, count int, reportMs, readAtMs int64) {
	if t.run != nil && t.run.endedByHook(known, count, reportMs, readAtMs) {
		t.run = nil
	}
}

func (t *claudeLoopTracker) syncFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	if t.fi == nil || !os.SameFile(t.fi, fi) || fi.Size() < t.off {
		t.reset()
	}
	t.fi = fi
	buf := make([]byte, min(claudeLoopChunk, max(fi.Size()-t.off, 1)))
	for {
		n, err := f.ReadAt(buf, t.off)
		if n > 0 {
			t.off += int64(n)
			t.feed(buf[:n])
		}
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func (t *claudeLoopTracker) feed(data []byte) {
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			t.stash(data)
			return
		}
		piece := data[:i]
		data = data[i+1:]
		t.endLine(piece)
	}
}

func (t *claudeLoopTracker) stash(b []byte) {
	if t.skipping {
		return
	}
	if len(t.partial)+len(b) > claudeLoopLineMax {
		t.skipping, t.partial = true, nil
		return
	}
	t.partial = append(t.partial, b...)
}

func (t *claudeLoopTracker) endLine(piece []byte) {
	if t.skipping {
		t.skipping, t.partial = false, nil
		return
	}
	line := piece
	if len(t.partial) > 0 {
		if len(t.partial)+len(piece) > claudeLoopLineMax {
			t.partial = nil
			return
		}
		t.partial = append(t.partial, piece...)
		line = t.partial
	} else if len(piece) > claudeLoopLineMax {
		return
	}
	t.processLine(bytes.TrimSuffix(line, []byte{'\r'}))
	t.partial = t.partial[:0]
	if cap(t.partial) > 64<<10 {
		t.partial = nil
	}
}

var claudeLoopMarkers = [][]byte{
	[]byte(`"scheduledFireId"`), []byte(`command-name`),
	[]byte(`"CronCreate"`), []byte(`"ScheduleWakeup"`), []byte(`"CronDelete"`),
}

func (t *claudeLoopTracker) wanted(line []byte) bool {
	for _, m := range claudeLoopMarkers {
		if bytes.Contains(line, m) {
			return true
		}
	}
	for _, p := range t.pending {
		if bytes.Contains(line, p.id) {
			return true
		}
	}
	return false
}

type claudeLoopLine struct {
	typ, ts, fireID, taskID string
	companion               bool
	message, result         []byte
}

func (l *claudeLoopLine) take(key string, val []byte) {
	switch key {
	case "type":
		_ = json.Unmarshal(val, &l.typ)
	case "timestamp":
		_ = json.Unmarshal(val, &l.ts)
	case "scheduledFireId":
		_ = json.Unmarshal(val, &l.fireID)
	case "scheduledTaskId":
		_ = json.Unmarshal(val, &l.taskID)
	case "turnCompanion":
		l.companion = true
	case "message":
		l.message = val
	case "toolUseResult":
		l.result = val
	}
}

func (t *claudeLoopTracker) processLine(line []byte) {
	if !t.wanted(line) {
		return
	}
	var l claudeLoopLine
	if !claudeJSONTopFields(line, l.take) || !l.isEntry() {
		return
	}
	t.route(&l, claudeLoopParseTs(l.ts))
}

func (l *claudeLoopLine) isEntry() bool {
	return !l.companion && (l.typ == "user" || l.typ == "assistant")
}

func (t *claudeLoopTracker) route(l *claudeLoopLine, ts int64) {
	switch {
	case l.fireID != "":
		if l.typ == "user" {
			t.onFire(l.fireID, l.taskID, ts)
		}
	case l.typ == "assistant":
		t.onAssistant(l.message)
	case len(l.result) > 0 && t.onResults(l.message, ts, l.result):
	default:
		t.onSlash(l.message, ts)
	}
}

func claudeLoopParseTs(s string) int64 {
	if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return at.UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (t *claudeLoopTracker) startRun(r claudeLoopRun) {
	t.run = &r
	t.fires = map[string]struct{}{}
}

func (t *claudeLoopTracker) onSlash(message []byte, ts int64) {
	args, ok := claudeLoopSlashArgs(message)
	if !ok {
		return
	}
	r := claudeLoopRun{mode: claudeLoopModeDynamic, iterations: 1, startedAt: ts, lastScheduleAt: ts, slash: true}
	if sec, ok := claudeLoopIntervalWord(args); ok {
		r.mode, r.intervalSec = claudeLoopModeFixed, sec
	}
	t.startRun(r)
}

func claudeLoopSlashArgs(message []byte) (args string, ok bool) {
	if !bytes.Contains(message, []byte("/loop")) {
		return "", false
	}
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(message, &m) != nil {
		return "", false
	}
	text := claudeLoopContentText(m.Content)
	if !strings.HasPrefix(strings.TrimSpace(text), "<command-") {
		return "", false
	}
	name, ok := claudeLoopBetween(text, "<command-name>", "</command-name>")
	if !ok || strings.TrimSpace(name) != "/loop" {
		return "", false
	}
	args, _ = claudeLoopBetween(text, "<command-args>", "</command-args>")
	return args, true
}

func claudeLoopContentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Type == "text" {
			b.WriteString(bl.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func claudeLoopBetween(s, open, closing string) (string, bool) {
	_, rest, ok := strings.Cut(s, open)
	if !ok {
		return "", false
	}
	mid, _, ok := strings.Cut(rest, closing)
	return mid, ok
}

func claudeLoopIntervalWord(args string) (int64, bool) {
	f := strings.Fields(args)
	if len(f) == 0 || len(f[0]) < 2 || len(f[0]) > 10 {
		return 0, false
	}
	word := f[0]
	var unit int64
	switch word[len(word)-1] {
	case 's':
		unit = 1
	case 'm':
		unit = 60
	case 'h':
		unit = 3600
	case 'd':
		unit = 86400
	default:
		return 0, false
	}
	n, ok := claudeLoopDigits(word[:len(word)-1])
	return n * unit, ok
}

func claudeLoopDigits(s string) (int64, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, true
}

func claudeLoopCronInterval(cron string) int64 {
	f := strings.Fields(cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" || f[4] != "*" {
		return 0
	}
	minute, hour := f[0], f[1]
	if minute == "*" && hour == "*" {
		return 60
	}
	if hour == "*" {
		return claudeLoopCronEveryHour(minute)
	}
	return claudeLoopCronFixedMinute(minute, hour)
}

func claudeLoopCronEveryHour(minute string) int64 {
	if n, ok := claudeLoopStep(minute); ok {
		return n * 60
	}
	if _, ok := claudeLoopDigits(minute); ok {
		return 3600
	}
	return 0
}

func claudeLoopCronFixedMinute(minute, hour string) int64 {
	if _, ok := claudeLoopDigits(minute); !ok {
		return 0
	}
	if n, ok := claudeLoopStep(hour); ok {
		return n * 3600
	}
	if _, ok := claudeLoopDigits(hour); ok {
		return 86400
	}
	return 0
}

func claudeLoopStep(field string) (int64, bool) {
	rest, ok := strings.CutPrefix(field, "*/")
	if !ok {
		return 0, false
	}
	n, ok := claudeLoopDigits(rest)
	return n, ok && n > 0
}

func claudeLoopCleanSchedule(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > claudeLoopScheduleMax {
		s = string(r[:claudeLoopScheduleMax])
	}
	return s
}

type claudeLoopBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (t *claudeLoopTracker) onAssistant(message []byte) {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	var blocks []claudeLoopBlock
	if json.Unmarshal(message, &m) != nil || json.Unmarshal(m.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		if b.Type != "tool_use" || b.ID == "" || len(b.ID) > claudeLoopMaxID {
			continue
		}
		if p, ok := claudeLoopPendingOf(b); ok {
			t.addPending(p)
		}
	}
}

func claudeLoopPendingOf(b claudeLoopBlock) (claudeLoopPending, bool) {
	p := claudeLoopPending{id: []byte(b.ID)}
	ok := false
	switch b.Name {
	case "CronCreate":
		ok = claudeLoopFillCron(&p, b.Input)
	case "ScheduleWakeup":
		ok = claudeLoopFillWake(&p, b.Input)
	case "CronDelete":
		ok = claudeLoopFillDelete(&p, b.Input)
	}
	return p, ok
}

func claudeLoopFillCron(p *claudeLoopPending, input json.RawMessage) bool {
	in := struct {
		Cron      string `json:"cron"`
		Recurring *bool  `json:"recurring"`
	}{}
	if json.Unmarshal(input, &in) != nil || len(in.Cron) > claudeLoopMaxText {
		return false
	}
	p.kind, p.cron, p.recurring = claudeLoopPendCron, in.Cron, in.Recurring == nil || *in.Recurring
	return true
}

func claudeLoopFillWake(p *claudeLoopPending, input json.RawMessage) bool {
	in := struct {
		Stop         bool    `json:"stop"`
		DelaySeconds float64 `json:"delaySeconds"`
	}{}
	if json.Unmarshal(input, &in) != nil {
		return false
	}
	p.kind, p.delay = claudeLoopPendWake, int64(in.DelaySeconds)
	if in.Stop {
		p.kind = claudeLoopPendStop
	}
	return true
}

func claudeLoopFillDelete(p *claudeLoopPending, input json.RawMessage) bool {
	in := struct {
		ID string `json:"id"`
	}{}
	if json.Unmarshal(input, &in) != nil || len(in.ID) > claudeLoopMaxID {
		return false
	}
	p.kind, p.deleteID = claudeLoopPendDelete, in.ID
	return true
}

func (t *claudeLoopTracker) addPending(p claudeLoopPending) {
	for i := range t.pending {
		if bytes.Equal(t.pending[i].id, p.id) {
			t.pending[i] = p
			return
		}
	}
	if len(t.pending) >= claudeLoopMaxPending {
		t.pending = t.pending[1:]
	}
	t.pending = append(t.pending, p)
}

type claudeLoopResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
}

func (t *claudeLoopTracker) onResults(message []byte, ts int64, result []byte) bool {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	var blocks []claudeLoopResultBlock
	if json.Unmarshal(message, &m) != nil || json.Unmarshal(m.Content, &blocks) != nil {
		return false
	}
	closed := false
	for _, b := range blocks {
		i := t.pendingIndex(b)
		if i < 0 {
			continue
		}
		p := t.pending[i]
		t.pending = append(t.pending[:i], t.pending[i+1:]...)
		closed = true
		if !b.IsError {
			t.applyResult(p, ts, result)
		}
	}
	return closed
}

func (t *claudeLoopTracker) pendingIndex(b claudeLoopResultBlock) int {
	if b.Type != "tool_result" {
		return -1
	}
	for i := range t.pending {
		if string(t.pending[i].id) == b.ToolUseID {
			return i
		}
	}
	return -1
}

func (t *claudeLoopTracker) applyResult(p claudeLoopPending, ts int64, result []byte) {
	switch p.kind {
	case claudeLoopPendCron:
		t.onCronResult(p, ts, result)
	case claudeLoopPendWake:
		t.onWakeResult(p, ts, result)
	case claudeLoopPendStop:
		if t.run != nil && t.run.mode == claudeLoopModeDynamic {
			t.run = nil
		}
	case claudeLoopPendDelete:
		if t.run != nil && t.run.jobID != "" && p.deleteID == t.run.jobID {
			t.run = nil
		}
	}
}

func (t *claudeLoopTracker) onCronResult(p claudeLoopPending, ts int64, result []byte) {
	var res claudeLoopCronRes
	if json.Unmarshal(result, &res) != nil {
		return
	}
	id := res.ID
	if len(id) > claudeLoopMaxID {
		id = ""
	}
	t.noteCronID(id)
	recurring := p.recurring
	if res.Recurring != nil {
		recurring = *res.Recurring
	}
	if !recurring {
		return
	}
	interval := claudeLoopCronInterval(p.cron)
	r := t.cronRunFor(ts, id, interval)
	if r == nil {
		return
	}
	r.jobID, r.schedule, r.lastScheduleAt = id, claudeLoopCleanSchedule(res.HumanSchedule), ts
	if r.intervalSec == 0 {
		r.intervalSec = interval
	}
	if res.NextFireAt > 0 {
		r.nextAt = int64(res.NextFireAt)
	}
}

type claudeLoopCronRes struct {
	ID            string  `json:"id"`
	HumanSchedule string  `json:"humanSchedule"`
	Recurring     *bool   `json:"recurring"`
	NextFireAt    float64 `json:"nextFireAt"`
}

func (r *claudeLoopRun) replacedByJob(id string) bool {
	return r.mode == claudeLoopModeFixed && r.jobID != "" && id != "" && id != r.jobID
}

func (t *claudeLoopTracker) cronRunFor(ts int64, id string, interval int64) *claudeLoopRun {
	r := t.run
	switch {
	case r == nil || r.expired(ts) || r.replacedByJob(id):
		t.startRun(claudeLoopRun{
			mode: claudeLoopModeFixed, intervalSec: interval, iterations: 1,
			startedAt: ts, lastScheduleAt: ts,
		})
		return t.run
	case r.mode == claudeLoopModeFixed && r.jobID == "":
		return r
	case r.mode == claudeLoopModeDynamic && r.wakeups == 0:
		r.mode = claudeLoopModeFixed
		return r
	}
	return nil
}

func (t *claudeLoopTracker) noteCronID(id string) {
	if id == "" {
		return
	}
	if len(t.cronIDs) >= claudeLoopMaxFires {
		t.cronIDs = map[string]struct{}{}
	}
	t.cronIDs[id] = struct{}{}
}

func (t *claudeLoopTracker) onWakeResult(p claudeLoopPending, ts int64, result []byte) {
	var res struct {
		ScheduledFor        float64 `json:"scheduledFor"`
		ClampedDelaySeconds float64 `json:"clampedDelaySeconds"`
	}
	_ = json.Unmarshal(result, &res)
	delay := int64(res.ClampedDelaySeconds)
	if delay <= 0 {
		delay = p.delay
	}
	next := int64(res.ScheduledFor)
	if next <= 0 && delay > 0 {
		next = ts + delay*1000
	}
	r := t.run
	if r == nil || r.expired(ts) {
		t.startRun(claudeLoopRun{mode: claudeLoopModeDynamic, iterations: 1, startedAt: ts})
		r = t.run
	} else if r.mode != claudeLoopModeDynamic {
		return
	}
	r.wakeups++
	r.intervalSec, r.nextAt, r.lastScheduleAt = delay, next, ts
}

func (t *claudeLoopTracker) onFire(fireID, taskID string, ts int64) {
	r := t.run
	if r == nil || len(fireID) > claudeLoopMaxID || !t.fireCounts(r, fireID, taskID) {
		return
	}
	if len(t.fires) >= claudeLoopMaxFires {
		t.fires = map[string]struct{}{}
	}
	t.fires[fireID] = struct{}{}
	r.iterations++
	r.lastFireAt = ts
	r.advanceNext(ts)
}

func (t *claudeLoopTracker) fireCounts(r *claudeLoopRun, fireID, taskID string) bool {
	if _, dup := t.fires[fireID]; dup {
		return false
	}
	if r.mode == claudeLoopModeFixed && r.jobID != "" && taskID != r.jobID {
		return false
	}
	_, cron := t.cronIDs[taskID]
	return !(cron && r.mode == claudeLoopModeDynamic)
}

func (r *claudeLoopRun) advanceNext(ts int64) {
	switch step := r.intervalSec * 1000; {
	case r.mode == claudeLoopModeDynamic:
		r.nextAt = 0
	case step <= 0:
	case r.nextAt <= 0:
		r.nextAt = ts + step
	case r.nextAt <= ts:
		r.nextAt += ((ts-r.nextAt)/step + 1) * step
	}
}

func (t *claudeLoopTracker) snapshot() *claudeLoopRun {
	if t.run == nil {
		return nil
	}
	c := *t.run
	return &c
}
