package server

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"
	"unicode/utf8"
)

const decisionsLabelMax = 200

var decisionsGates = [...]string{"build", "test", "push"}

type decisionsStage struct {
	State    string  `json:"state"`
	Since    float64 `json:"since"`
	Ms       float64 `json:"ms"`
	QueuePos *int    `json:"queuePos,omitempty"`
	Label    string  `json:"label,omitempty"`
}

type decisionsBrainOwned struct {
	Since   int64 `json:"since"`
	CloseAt int64 `json:"closeAt"`
}

type decisionsBrainState struct {
	ok    bool
	owned map[string]decisionsBrainOwned
}

func (r *Router) decisionsSessionIDs() map[string]bool {
	ids := map[string]bool{}
	if r.termHub == nil {
		return ids
	}
	for _, s := range r.termHub.List() {
		ids[s.ID] = true
	}
	return ids
}

const decisionsGatesMaxStale = 30 * time.Second

type decisionsGateMemo struct {
	sync.Mutex
	base  string
	at    int64
	gates map[string]map[string]decisionsStage
}

func (r *Router) decisionsGatesFor(ctx context.Context, base string, ids map[string]bool, nowMs int64) (gates map[string]map[string]decisionsStage, at int64, stale bool) {
	fresh, ok := decisionsFetchGatesOK(ctx, base, ids)
	m := &r.decisionsGates
	m.Lock()
	defer m.Unlock()
	if ok {
		m.base, m.at, m.gates = base, nowMs, fresh
		return fresh, nowMs, false
	}
	if m.base != base || m.gates == nil {
		return fresh, 0, true
	}
	kept := map[string]map[string]decisionsStage{}
	if nowMs-m.at > decisionsGatesMaxStale.Milliseconds() {
		return kept, m.at, true
	}
	for id, stages := range m.gates {
		if ids[id] {
			kept[id] = stages
		}
	}
	return kept, m.at, true
}

func decisionsFetchGates(ctx context.Context, base string, ids map[string]bool) map[string]map[string]decisionsStage {
	out, _ := decisionsFetchGatesOK(ctx, base, ids)
	return out
}

func decisionsFetchGatesOK(ctx context.Context, base string, ids map[string]bool) (map[string]map[string]decisionsStage, bool) {
	out := map[string]map[string]decisionsStage{}
	var body struct {
		Terms map[string]json.RawMessage `json:"terms"`
	}
	if len(ids) == 0 {
		return out, true
	}
	if !decisionsGetJSON(ctx, base, "/api/terms", &body) {
		return out, false
	}
	for id, raw := range body.Terms {
		if !ids[id] {
			continue
		}
		var gates map[string]json.RawMessage
		if json.Unmarshal(raw, &gates) != nil {
			continue
		}
		stages := map[string]decisionsStage{}
		for _, g := range decisionsGates {
			if st, ok := decisionsParseStage(gates[g]); ok {
				stages[g] = st
			}
		}
		if len(stages) > 0 {
			out[id] = stages
		}
	}
	return out, true
}

func decisionsParseStage(raw json.RawMessage) (decisionsStage, bool) {
	if len(raw) == 0 {
		return decisionsStage{}, false
	}
	var in decisionsStageIn
	if json.Unmarshal(raw, &in) != nil || in.Since == nil || !decisionsNonNegative(*in.Since) {
		return decisionsStage{}, false
	}
	if !decisionsKnownState(in.State) {
		return decisionsStage{}, false
	}
	st := decisionsStage{State: in.State, Since: *in.Since}
	if !in.applyOptional(&st) {
		return decisionsStage{}, false
	}
	return st, true
}

type decisionsStageIn struct {
	State    string   `json:"state"`
	Since    *float64 `json:"since"`
	Ms       *float64 `json:"ms"`
	QueuePos *float64 `json:"queuePos"`
	Label    *string  `json:"label"`
}

func decisionsKnownState(state string) bool {
	switch state {
	case "queued", "running", "done", "failed":
		return true
	}
	return false
}

func (in decisionsStageIn) applyOptional(st *decisionsStage) bool {
	if in.Ms != nil {
		if !decisionsNonNegative(*in.Ms) {
			return false
		}
		st.Ms = *in.Ms
	}
	if in.QueuePos != nil {
		n, ok := decisionsQueuePos(*in.QueuePos)
		if !ok {
			return false
		}
		st.QueuePos = &n
	}
	if in.Label != nil {
		st.Label = decisionsCapRunes(*in.Label, decisionsLabelMax)
	}
	return true
}

func decisionsQueuePos(q float64) (int, bool) {
	if !decisionsNonNegative(q) || q != math.Trunc(q) || q > math.MaxInt32 {
		return 0, false
	}
	return int(q), true
}

func decisionsNonNegative(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

func decisionsCapRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func decisionsBrainLedger(raw json.RawMessage) decisionsBrainState {
	st := decisionsBrainState{ok: true, owned: map[string]decisionsBrainOwned{}}
	if len(raw) == 0 || string(raw) == "null" {
		return st
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil {
		return decisionsBrainState{owned: map[string]decisionsBrainOwned{}}
	}
	for _, rr := range rows {
		id, since, ok := decisionsLiveRow(rr)
		if !ok {
			continue
		}
		if cur, dup := st.owned[id]; dup && cur.Since >= since {
			continue
		}
		st.owned[id] = decisionsBrainOwned{Since: since}
	}
	return st
}

func decisionsLiveRow(rr json.RawMessage) (string, int64, bool) {
	var row struct {
		SessionID string  `json:"session_id"`
		State     string  `json:"state"`
		SpawnedAt float64 `json:"spawned_at"`
	}
	if json.Unmarshal(rr, &row) != nil || row.State != "live" || row.SessionID == "" || !decisionsNonNegative(row.SpawnedAt) {
		return "", 0, false
	}
	return row.SessionID, int64(row.SpawnedAt), true
}
