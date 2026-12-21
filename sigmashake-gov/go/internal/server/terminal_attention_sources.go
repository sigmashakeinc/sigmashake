package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	attentionSummaryMax   = 120
	attentionLabelMax     = 64
	attentionMaxResolved  = 5
	attentionSourceTTL    = 2 * time.Second
	attentionBrainTTL     = 5 * time.Second
	attentionTailInitial  = 256 << 10
	attentionTailChunk    = 1 << 20
	attentionTailKeep     = 400
	attentionAskLogMax    = 256
	attentionAcceptLogRel = "accept-log.jsonl"
)

var attentionNow = time.Now

const (
	byUser       = "user"
	byAutoAccept = "auto-accept"
	byAcceptAuto = "accept-auto"
	byBrain      = "brain"
	byNetdomain  = "netdomain"
	byUnknown    = "unknown"
)

type attentionResolution struct {
	At     int64   `json:"at"`
	By     string  `json:"by"`
	Device *string `json:"device"`
	Result string  `json:"result"`
	Label  string  `json:"label"`
}

type attentionLogRow struct {
	sessionID string
	res       attentionResolution
}

type attentionCache[T any] struct {
	mu  sync.Mutex
	key string
	at  time.Time
	val T
}

func (c *attentionCache[T]) get(ctx context.Context, key string, ttl time.Duration, fetch func() T) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := attentionNow()
	if c.key == key && !c.at.IsZero() && now.Sub(c.at) < ttl {
		return c.val
	}
	v := fetch()
	if ctx.Err() == nil {
		c.key, c.at, c.val = key, now, v
	}
	return v
}

func attentionClean(s string, n int) string {
	s = agentthreads.Redact(agentthreads.StripControl(s))
	s = terminal.RedactClaudeHookText(s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n-1]) + "…"
	}
	return s
}

var attentionSummaryKeys = []string{"command", "file_path", "path", "url", "pattern", "query", "description", "prompt"}

func attentionAskSummary(tool string, input map[string]any) string {
	text := tool
	for _, k := range attentionSummaryKeys {
		if v, ok := input[k].(string); ok && strings.TrimSpace(v) != "" {
			text = tool + ": " + v
			break
		}
	}
	return attentionClean(text, attentionSummaryMax)
}

func (r *Router) attentionAskView(p *PendingApproval) *attentionAsk {
	_, waiting := r.store.GetDecisionChannel(p.ID)
	return &attentionAsk{
		ID:         p.ID,
		RuleID:     attentionClean(p.RuleID, attentionLabelMax*2),
		Tool:       attentionClean(p.Tool, attentionLabelMax),
		Summary:    attentionAskSummary(p.Tool, p.Input),
		Actionable: waiting,
		CreatedAt:  p.CreatedAt,
	}
}

func (r *Router) attentionAsksByPane(place func(*PendingApproval) string, now time.Time) (map[string]*attentionAsk, *attentionAsk) {
	out := map[string]*attentionAsk{}
	if r.store == nil {
		return out, nil
	}
	list := r.store.ListPending()
	sort.SliceStable(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	cutoff := now.UnixMilli() - approvalsPendingMaxAgeMs
	var host *attentionAsk
	for _, p := range list {
		if p.CreatedAt < cutoff {
			continue
		}
		pane := place(p)
		switch {
		case pane == "" && host == nil:
			if v := r.attentionAskView(p); v.Actionable {
				host = v
			}
		case pane == "":
		default:
			if _, taken := out[pane]; !taken {
				out[pane] = r.attentionAskView(p)
			}
		}
	}
	return out, host
}

type attentionPaneFact struct {
	pane string
	conv string
	slot string
	cwd  func() string
}

var attentionPaneCwd = func(s *terminal.Session) string { return s.Cwd() }

func attentionPaneFacts(sessions []*terminal.Session, hooks map[string]terminal.ClaudeHookStateView) []attentionPaneFact {
	var out []attentionPaneFact
	for _, s := range sessions {
		if h, ok := hooks[s.ID]; ok && h.SessionID != "" {
			out = append(out, attentionPaneFact{
				pane: s.ID, conv: strings.ToLower(h.SessionID), slot: h.Slot,
				cwd: func() string { return attentionPaneCwd(s) },
			})
		}
	}
	return out
}

type attentionClaudeDir struct {
	path string
	slot string
}

var attentionClaudeDirs = func() []attentionClaudeDir {
	if testing.Testing() && os.Getenv("SIGMASHAKE_TEST_DIR") == "" {
		return nil
	}
	var out []attentionClaudeDir
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, attentionClaudeDir{path: filepath.Join(home, ".claude")})
	}
	for _, d := range terminal.ClaudeJudgeConfigDirs() {
		if d != "" {
			out = append(out, attentionClaudeDir{path: d, slot: filepath.Base(filepath.Clean(d))})
		}
	}
	return out
}

type attentionTranscript struct {
	slot    string
	project string
}

var attentionTranscriptCache struct {
	mu sync.Mutex
	m  map[string]attentionTranscriptHit
}

type attentionTranscriptHit struct {
	tr attentionTranscript
	ok bool
	at time.Time
}

const (
	attentionTranscriptTTL = 30 * time.Second
	attentionTranscriptMax = 64
)

func attentionTranscriptReset() {
	attentionTranscriptCache.mu.Lock()
	attentionTranscriptCache.m = nil
	attentionTranscriptCache.mu.Unlock()
}

func attentionTranscriptOf(conv string) (attentionTranscript, bool) {
	now := attentionNow()
	c := &attentionTranscriptCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if h, ok := c.m[conv]; ok && now.Sub(h.at) < attentionTranscriptTTL {
		return h.tr, h.ok
	}
	tr, ok := attentionTranscriptScan(conv)
	if c.m == nil || len(c.m) >= attentionTranscriptMax {
		c.m = map[string]attentionTranscriptHit{}
	}
	c.m[conv] = attentionTranscriptHit{tr, ok, now}
	return tr, ok
}

func attentionTranscriptScan(conv string) (attentionTranscript, bool) {
	if !terminal.ValidAgentSessionID(conv) {
		return attentionTranscript{}, false
	}
	var found []attentionTranscript
	for _, d := range attentionClaudeDirs() {
		projects := filepath.Join(d.path, "projects")
		entries, err := os.ReadDir(projects)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if fi, err := os.Stat(filepath.Join(projects, e.Name(), conv+".jsonl")); err == nil && fi.Mode().IsRegular() {
				found = append(found, attentionTranscript{slot: d.slot, project: e.Name()})
			}
		}
	}
	if len(found) != 1 {
		return attentionTranscript{}, false
	}
	return found[0], true
}

func attentionProjectName(cwd string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
}

func attentionNarrow(conv string, cands []attentionPaneFact) string {
	tr, ok := attentionTranscriptOf(conv)
	if !ok {
		return ""
	}
	var bySlot []attentionPaneFact
	for _, c := range cands {
		if c.slot == tr.slot {
			bySlot = append(bySlot, c)
		}
	}
	if len(bySlot) == 1 {
		return bySlot[0].pane
	}
	pane, n := "", 0
	for _, c := range bySlot {
		if cwd := c.cwd(); cwd != "" && attentionProjectName(cwd) == tr.project {
			pane, n = c.pane, n+1
		}
	}
	if n == 1 {
		return pane
	}
	return ""
}

func attentionPlacer(panes []attentionPaneFact) func(*PendingApproval) string {
	byConv := map[string][]attentionPaneFact{}
	for _, f := range panes {
		byConv[f.conv] = append(byConv[f.conv], f)
	}
	return func(p *PendingApproval) string {
		conv := strings.ToLower(p.SessionID)
		switch cands := byConv[conv]; len(cands) {
		case 0:
			return ""
		case 1:
			return cands[0].pane
		default:
			return attentionNarrow(conv, cands)
		}
	}
}

var attentionAskLog struct {
	mu    sync.Mutex
	m     map[string][]attentionResolution
	order []string
}

func attentionDeviceOf(decidedBy string) *string {
	switch {
	case strings.HasPrefix(decidedBy, remoteIOSOrigin):
		return strPtr(decidedBy)
	case decidedBy == "" || decidedBy == "dashboard":
		return strPtr("host")
	}
	return nil
}

func attentionNoteAskResolved(p *PendingApproval, wireDecision, decidedBy string) {
	if p == nil || p.SessionID == "" {
		return
	}
	result := "denied"
	if wireDecision == "allow" {
		result = "allowed"
	}
	res := attentionResolution{
		At: attentionNow().UnixMilli(), By: byUser, Device: attentionDeviceOf(decidedBy),
		Result: result, Label: attentionClean(p.Tool, attentionLabelMax),
	}
	key := strings.ToLower(p.SessionID)
	attentionAskLog.mu.Lock()
	defer attentionAskLog.mu.Unlock()
	if attentionAskLog.m == nil {
		attentionAskLog.m = map[string][]attentionResolution{}
	}
	if _, ok := attentionAskLog.m[key]; !ok {
		attentionAskLog.order = append(attentionAskLog.order, key)
		if len(attentionAskLog.order) > attentionAskLogMax {
			delete(attentionAskLog.m, attentionAskLog.order[0])
			attentionAskLog.order = attentionAskLog.order[1:]
		}
	}
	list := append([]attentionResolution{res}, attentionAskLog.m[key]...)
	if len(list) > attentionMaxResolved {
		list = list[:attentionMaxResolved]
	}
	attentionAskLog.m[key] = list
}

func attentionAskResolutions(conversationID string) []attentionResolution {
	attentionAskLog.mu.Lock()
	defer attentionAskLog.mu.Unlock()
	return append([]attentionResolution(nil), attentionAskLog.m[strings.ToLower(conversationID)]...)
}

var attentionAcceptLogPath = func(r *Router) string {
	if r.acceptEngine == nil || r.acceptEngine.Store() == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(r.acceptEngine.Store().Path()), attentionAcceptLogRel)
}

var attentionTail attentionTailState

type attentionTailState struct {
	mu      sync.Mutex
	path    string
	off     int64
	checked time.Time
	rows    []attentionLogRow
}

func attentionEventRow(ev accept.Event) (attentionLogRow, bool) {
	if ev.SessionID == "" {
		return attentionLogRow{}, false
	}
	at := ev.At.UnixMilli()
	label := attentionClean(ev.Label, attentionLabelMax)
	switch {
	case ev.Result == accept.ResultAccepted:
		by := byAutoAccept
		switch ev.Source {
		case "":
		case accept.SourceNetDomain:
			by = byNetdomain
		default:
			return attentionLogRow{}, false
		}
		return attentionLogRow{ev.SessionID, attentionResolution{At: at, By: by, Result: "allowed", Label: label}}, true
	case ev.Result == accept.ResultAnswered:
		result := "allowed"
		switch ev.Kind {
		case accept.KindBrainApprove, accept.KindBrainChoose:
		case accept.KindBrainDecline:
			result = "denied"
		default:
			return attentionLogRow{}, false
		}
		res := attentionResolution{At: at, By: byBrain, Result: result, Label: label}
		if strings.HasPrefix(ev.Origin, remoteIOSOrigin) {
			res.By, res.Device = byUser, strPtr(attentionClean(ev.Origin, attentionLabelMax))
		}
		return attentionLogRow{ev.SessionID, res}, true
	}
	return attentionLogRow{}, false
}

func attentionTailSnapshot(t *attentionTailState) []attentionLogRow {
	return append([]attentionLogRow(nil), t.rows...)
}

func attentionTailChunkOf(t *attentionTailState, f *os.File, size int64) ([]byte, bool) {
	if size < t.off {
		t.off, t.rows = 0, nil
	}
	skipFirst := false
	if t.off == 0 && size > attentionTailInitial {
		t.off, skipFirst = size-attentionTailInitial, true
	}
	n := size - t.off
	if n > attentionTailChunk {
		n = attentionTailChunk
	}
	if n <= 0 {
		return nil, skipFirst
	}
	buf := make([]byte, n)
	got, _ := f.ReadAt(buf, t.off)
	return buf[:got], skipFirst
}

func attentionTailAppend(t *attentionTailState, buf []byte, skipFirst bool) {
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		if skipFirst {
			t.off += int64(len(buf))
		}
		return
	}
	t.off += int64(end + 1)
	lines := strings.Split(string(buf[:end]), "\n")
	if skipFirst && len(lines) > 0 {
		lines = lines[1:]
	}
	for _, line := range lines {
		var ev accept.Event
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if row, ok := attentionEventRow(ev); ok {
			t.rows = append(t.rows, row)
		}
	}
	if len(t.rows) > attentionTailKeep {
		t.rows = append([]attentionLogRow(nil), t.rows[len(t.rows)-attentionTailKeep:]...)
	}
}

func attentionTailRows(path string, now time.Time) []attentionLogRow {
	attentionTail.mu.Lock()
	defer attentionTail.mu.Unlock()
	t := &attentionTail
	if t.path != path {
		t.path, t.off, t.rows, t.checked = path, 0, nil, time.Time{}
	}
	if path == "" {
		return nil
	}
	if !t.checked.IsZero() && now.Sub(t.checked) < attentionSourceTTL {
		return attentionTailSnapshot(t)
	}
	t.checked = now
	f, err := os.Open(path)
	if err != nil {
		t.off, t.rows = 0, nil
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return attentionTailSnapshot(t)
	}
	buf, skipFirst := attentionTailChunkOf(t, f, fi.Size())
	attentionTailAppend(t, buf, skipFirst)
	return attentionTailSnapshot(t)
}

var attentionAcceptSvcCache attentionCache[attentionSvcResult]

type attentionSvcResult struct {
	rows []attentionLogRow
	ok   bool
}

func attentionParseMs(raw json.RawMessage) int64 {
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		if f < 1e11 {
			f *= 1000
		}
		return int64(f)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func attentionSvcRow(item json.RawMessage) (attentionLogRow, bool) {
	var e struct {
		SessionID string `json:"sessionId"`
		Session   struct {
			ID string `json:"id"`
		} `json:"session"`
		Who    string          `json:"who"`
		At     json.RawMessage `json:"at"`
		Label  string          `json:"label"`
		Result string          `json:"result"`
	}
	if json.Unmarshal(item, &e) != nil {
		return attentionLogRow{}, false
	}
	id := e.SessionID
	if id == "" {
		id = e.Session.ID
	}
	if id == "" {
		return attentionLogRow{}, false
	}
	res := attentionResolution{At: attentionParseMs(e.At), Result: "answered", Label: attentionClean(e.Label, attentionLabelMax)}
	if e.Result != "" {
		res.Result = attentionClean(e.Result, attentionLabelMax)
	}
	switch e.Who {
	case "auto":
		res.By = byAcceptAuto
	case "operator-web":
		res.By, res.Device = byUser, strPtr("host")
	case "operator-cli":
		res.By, res.Device = byUser, strPtr("cli")
	default:
		res.By = byUnknown
	}
	return attentionLogRow{id, res}, true
}

func attentionAcceptSvc(ctx context.Context) attentionSvcResult {
	base := decisionsEnv("ACCEPT_URL", decisionsAcceptDefault)
	return attentionAcceptSvcCache.get(ctx, base, attentionSourceTTL, func() attentionSvcResult {
		var raw json.RawMessage
		if !decisionsGetJSON(ctx, base, "/api/inbox", &raw) {
			return attentionSvcResult{}
		}
		out := attentionSvcResult{ok: true}
		var obj struct {
			Answered []json.RawMessage `json:"answered"`
		}
		if json.Unmarshal(raw, &obj) != nil {
			return out
		}
		for _, item := range obj.Answered {
			if row, ok := attentionSvcRow(item); ok {
				out.rows = append(out.rows, row)
			}
		}
		return out
	})
}

var attentionBrainCache attentionCache[attentionBrainResult]

type attentionBrainResult struct {
	owned map[string]decisionsBrainOwned
	ok    bool
}

func attentionBrain(ctx context.Context) attentionBrainResult {
	base := decisionsEnv("BRAIN_URL", decisionsBrainDefault)
	return attentionBrainCache.get(ctx, base, attentionBrainTTL, func() attentionBrainResult {
		b, state := decisionsReadBrain(ctx, base)
		return attentionBrainResult{owned: state.owned, ok: b.Available && state.ok}
	})
}
