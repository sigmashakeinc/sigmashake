package agentthreads

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	cloudLaunched        = "launched"
	cloudSent            = "sent"
	cloudWaiting         = "waiting"
	cloudReady           = "ready"
	cloudCollected       = "collected"
	cloudLanded          = "landed"
	cloudLandFailed      = "land_failed"
	cloudFailed          = "failed"
	cloudDiscovered      = "discovered"
	cloudBlocked         = "blocked"
	cloudReserving       = "reserving"
	cloudResultCollected = "result_collected"
	cloudHedgeOver       = "hedge_over"
	cloudTriedStale      = "tried_stale"
	cloudUnknown         = "unknown"
)

const (
	cloudKindTry   = "try"
	cloudKindHedge = "hedge"
)

const (
	cloudResultMax      = 1500
	cloudCutMarker      = "… (result cut)"
	cloudResultCursor   = "cloud-result:"
	cloudTaskRawMax     = 1 << 16
	cloudErrorMax       = 300
	cloudDefaultProject = "sigmashake-mono"
	cloudStartText      = "cloud agent launched"
)

var errNoCloudRegistry = errors.New("cloud registry path unknown: no home directory")

const CloudRegistryMax = 8 << 20

const CloudRegistryMaxRecords = 50_000

var cloudPollerKeys = map[string]struct{}{
	"id": {}, "url": {}, "seat": {}, "branch": {}, "slug": {}, "task": {},
	"project": {}, "launchedAt": {}, "updatedAt": {}, "status": {}, "result": {},
	"landedSha": {}, "error": {}, "attachedTerminal": {}, "kind": {}, "until": {},
	"blockedReason": {},
}

var CloudServerKeys = map[string]struct{}{
	"id": {}, "seat": {}, "title": {}, "slug": {}, "status": {}, "branch": {},
	"createdAt": {}, "launchedAt": {}, "updatedAt": {},
}

var errNotCloudArray = errors.New("cloud-sessions registry is not a JSON array")

var errCloudRegistryTooLarge = errors.New("cloud-sessions registry is too large")

type CloudPoller struct {
	Path     string
	Store    *Store
	Lookback time.Duration
	Now      func() time.Time
	Report   func(error)
	Redact   func(string) string

	prev       map[string]string
	resultSent map[string]bool
	badSig     string
}

func (p *CloudPoller) Name() string { return "cloud" }

type cloudRec struct {
	ID, URL, Seat, Branch, Slug, Task, Project string
	LaunchedAt, UpdatedAt, Status              string
	Result, LandedSHA, Error                   string
	AttachedTerminal                           string
	Kind, Until                                string
}

func parseCloudRec(m map[string]any) cloudRec {
	s := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	r := cloudRec{
		ID: s("id"), URL: s("url"), Seat: s("seat"), Branch: s("branch"), Slug: s("slug"),
		Task: s("task"), Project: s("project"), LaunchedAt: s("launchedAt"), UpdatedAt: s("updatedAt"),
		Status: s("status"), Result: s("result"), LandedSHA: s("landedSha"), Error: s("error"),
		AttachedTerminal: s("attachedTerminal"), Kind: s("kind"), Until: s("until"),
	}
	if r.Status == cloudBlocked {
		r.Status, r.Error = cloudLandFailed, s("blockedReason", "error")
	}
	return r
}

func (p *CloudPoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *CloudPoller) load() ([]cloudRec, error) {
	if p.Path == "" {
		return nil, errNoCloudRegistry
	}
	raw, missing, err := readCloudRegistry(p.Path)
	if missing || err != nil {
		return nil, err
	}
	return p.decodeCloudRecords(raw)
}

func readCloudRegistry(path string) (raw []byte, missing bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	raw, err = io.ReadAll(io.LimitReader(f, CloudRegistryMax+1))
	if err != nil {
		return nil, false, err
	}
	if len(raw) > CloudRegistryMax {
		return nil, false, errCloudRegistryTooLarge
	}
	return raw, false, nil
}

func (p *CloudPoller) decodeCloudRecords(raw []byte) ([]cloudRec, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, errNotCloudArray
	}
	var out []cloudRec
	for n := 0; dec.More(); n++ {
		if n >= CloudRegistryMaxRecords {
			return nil, errCloudRegistryTooLarge
		}
		var item json.RawMessage
		if err := dec.Decode(&item); err != nil {
			return nil, fmt.Errorf("cloud-sessions registry is not a JSON array: %w", err)
		}
		m, isObject := CloudRecordStrings(item, cloudPollerKeys)
		if !isObject {
			continue
		}
		if r := parseCloudRec(m); r.ID != "" && r.Status != cloudReserving {
			out = append(out, p.settle(r))
		}
	}
	if err := cloudRegistryEnd(dec); err != nil {
		return nil, err
	}
	return out, nil
}

func cloudRegistryEnd(dec *json.Decoder) error {
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("cloud-sessions registry is not a JSON array: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errNotCloudArray
	}
	return nil
}

func (p *CloudPoller) settle(r cloudRec) cloudRec {
	if r.Status != "" && cloudState(r.Status) == cloudUnknown {
		r.Status = cloudUnknown
	}
	if r.Kind == cloudKindTry || r.Kind == cloudKindHedge {
		r.Status = p.advisoryStatus(r)
	}
	return r
}

func (p *CloudPoller) advisoryStatus(r cloudRec) string {
	switch r.Status {
	case cloudCollected:
		return cloudResultCollected
	case cloudLanded, cloudLandFailed, cloudFailed:
		return r.Status
	}
	over, _ := p.ageOver(r)
	if r.Kind == cloudKindTry {
		if over {
			return cloudTriedStale
		}
		return r.Status
	}
	if t, err := time.Parse(time.RFC3339, r.Until); err == nil {
		over = !p.now().Before(t)
	}
	if over {
		return cloudHedgeOver
	}
	return r.Status
}

func (p *CloudPoller) report(err error) {
	sig := err.Error()
	if st, serr := os.Stat(p.Path); serr == nil {
		sig = fmt.Sprintf("%d/%d", st.Size(), st.ModTime().UnixNano())
	}
	if sig == p.badSig {
		return
	}
	p.badSig = sig
	if p.Report != nil {
		p.Report(err)
	}
}

func (p *CloudPoller) Poll() []Update {
	if p.prev == nil {
		p.prev, p.resultSent = map[string]string{}, map[string]bool{}
	}
	recs, err := p.load()
	if err != nil {
		p.report(err)
		return nil
	}
	p.badSig = ""
	var out []Update
	if len(recs) > 0 {
		out = make([]Update, 0, len(recs))
	}
	for _, r := range recs {
		out = append(out, p.record(r)...)
	}
	return out
}

func (p *CloudPoller) cloudStale(r cloudRec) bool {
	if past, timed := p.ageOver(r); timed {
		return past
	}
	return endedState(cloudState(r.Status))
}

func (p *CloudPoller) ageOver(r cloudRec) (past, timed bool) {
	for _, v := range []string{r.UpdatedAt, r.LaunchedAt} {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return p.Lookback > 0 && p.now().Sub(t) > p.Lookback, true
		}
	}
	return false, false
}

func (p *CloudPoller) firstSight(r cloudRec) (old string, fresh, skip bool) {
	if p.Store != nil {
		if ref, ok := p.Store.Get("cloud:" + r.ID); ok {
			return p.storedSight(ref, r), false, false
		}
	}
	return "", true, p.cloudStale(r)
}

func (p *CloudPoller) storedSight(ref ThreadRef, r cloudRec) string {
	ended := ref.Ended || ref.Archived || endedState(ref.State)
	staleEnd := ref.State == StateExited && staleEndStatus(r.Status)
	p.resultSent[r.ID] = p.Store.Cursor(cloudResultCursor+r.ID) > 0 || (ended && !staleEnd)
	if staleEnd && r.Status == cloudResultCollected {
		if r.Kind == cloudKindHedge {
			return cloudHedgeOver
		}
		return cloudTriedStale
	}
	if ref.State == cloudState(r.Status) {
		return r.Status
	}
	return "(earlier)"
}

func staleEndStatus(status string) bool {
	return status == cloudResultCollected || status == cloudHedgeOver || status == cloudTriedStale
}

func (p *CloudPoller) record(r cloudRec) []Update {
	old, seen := p.prev[r.ID]
	fresh := false
	if !seen {
		var skip bool
		if old, fresh, skip = p.firstSight(r); skip {
			p.prev[r.ID], p.resultSent[r.ID] = r.Status, true
			return nil
		}
	}
	p.prev[r.ID] = r.Status
	e, now := p.entity(r), p.now()
	var out []Update
	switch {
	case fresh:
		out = append(out, Update{Entity: e, At: now, MilestoneKind: MsStart, State: cloudState(r.Status),
			Text: cloudStartLine(r.URL)})
	case old != r.Status:
		out = append(out, Update{Entity: e, At: now, MilestoneKind: cloudKind(r.Status), State: cloudState(r.Status),
			Text: "status: " + orStr(r.Status, cloudUnknown), Archive: lateResult(old, r.Status)})
	}
	if p.wantResult(r) {
		p.resultSent[r.ID] = true
		out = append(out, Update{Entity: e, At: now, Cursor: &Cursor{Name: cloudResultCursor + r.ID, Value: 1},
			Post: "📄 result\n" + cutFenced(strings.TrimSpace(p.redact(StripEscapes(r.Result))), cloudResultMax, cloudCutMarker)})
	}
	if endedState(cloudState(r.Status)) && old != r.Status && !lateResult(old, r.Status) {
		out = append(out, Update{Entity: e, At: now, Post: p.cloudEndLine(r), Archive: true,
			Cursor: &Cursor{Name: cloudResultCursor + r.ID, Value: -1}})
	}
	return out
}

func lateResult(old, status string) bool {
	return (old == cloudHedgeOver || old == cloudTriedStale) && status == cloudResultCollected
}

func (p *CloudPoller) redact(s string) string {
	if p.Redact != nil {
		return p.Redact(s)
	}
	return Redact(s)
}

func cloudStartLine(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return cloudStartText
	}
	return cloudStartText + " · https://" + u.Host + u.EscapedPath()
}

func (p *CloudPoller) wantResult(r cloudRec) bool {
	if r.Result == "" || p.resultSent[r.ID] {
		return false
	}
	switch r.Status {
	case cloudCollected, cloudResultCollected, cloudLanded, cloudLandFailed:
		return true
	}
	return false
}

func (p *CloudPoller) entity(r cloudRec) Entity {
	task := StripEscapes(r.Task)
	what := orStr(oneLine(task, cloudTaskRawMax), orStr(r.Slug, r.ID))
	e := Entity{
		Kind: KindCloud, ID: r.ID, Project: orStr(r.Project, cloudDefaultProject), Title: "cloud: " + what,
		Prompt: task, Account: r.Seat, Harness: "cloud", SessionID: r.ID, AttachedTerminal: r.AttachedTerminal,
	}
	if t, err := time.Parse(time.RFC3339, r.LaunchedAt); err == nil {
		e.StartedAt = t
	}
	return e
}

func cloudState(status string) string {
	switch status {
	case cloudLaunched, cloudSent, cloudCollected, cloudReady, cloudDiscovered, "":
		return StateActive
	case cloudWaiting:
		return StateWaiting
	case cloudLanded, cloudResultCollected:
		return StateDone
	case cloudFailed, cloudLandFailed:
		return StateFailed
	case cloudHedgeOver, cloudTriedStale:
		return StateExited
	}
	return cloudUnknown
}

func cloudKind(status string) string {
	switch status {
	case cloudLanded, cloudResultCollected:
		return MsDone
	case cloudFailed, cloudLandFailed:
		return MsError
	case cloudHedgeOver, cloudTriedStale:
		return MsExit
	}
	return MsProgress
}

func (p *CloudPoller) cloudEndLine(r cloudRec) string {
	r.Error = p.redact(StripEscapes(r.Error))
	switch r.Status {
	case cloudLanded:
		if sha := []rune(r.LandedSHA); len(sha) > 0 {
			return "✅ landed · " + string(sha[:min(len(sha), 12)])
		}
		return "✅ landed"
	case cloudLandFailed:
		return withError("❌ land failed", r.Error)
	case cloudResultCollected:
		return "✅ result collected · this run never lands"
	case cloudHedgeOver:
		return "⏹ hedge ended · no final result in the registry"
	case cloudTriedStale:
		return "⏹ try ended · no result was collected"
	}
	return withError("❌ failed", r.Error)
}

func withError(head, errText string) string {
	if errText = oneLine(Redact(StripEscapes(errText)), cloudErrorMax); errText != "" {
		return head + " · " + errText
	}
	return head
}
