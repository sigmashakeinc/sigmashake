package server

import (
	"bytes"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const terminalContextPctTTLDefault = 2 * time.Second

var terminalContextPctTTL = terminalContextPctTTLDefault

const contextPctMemoPruneAbove = 4 * tokenstore.SessionUsageMaxIDs

var terminalContextPctNow = time.Now

var terminalDetectAgents = terminal.DetectAgents

func lazyAgentStatuses() func() []terminal.AgentStatus {
	var (
		once     sync.Once
		statuses []terminal.AgentStatus
	)
	return func() []terminal.AgentStatus {
		once.Do(func() { statuses = terminalDetectAgents() })
		return statuses
	}
}

type contextPctMemoEntry struct {
	pct float64
	has bool
	at  time.Time
}

type contextPctMemo struct {
	mu sync.Mutex
	m  map[string]contextPctMemoEntry
}

var listContextMemo = &contextPctMemo{}

func (c *contextPctMemo) split(ids []string, now time.Time, ttl time.Duration) (map[string]float64, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := make(map[string]float64, len(ids))
	var miss []string
	for _, id := range ids {
		e, ok := c.m[id]
		if !ok || now.Sub(e.at) >= ttl {
			miss = append(miss, id)
			continue
		}
		if e.has {
			known[id] = e.pct
		}
	}
	return known, miss
}

func (c *contextPctMemo) store(asked []string, got map[string]float64, now time.Time, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]contextPctMemoEntry{}
	}
	if len(c.m) > contextPctMemoPruneAbove {
		for id, e := range c.m {
			if now.Sub(e.at) >= ttl {
				delete(c.m, id)
			}
		}
	}
	for _, id := range asked {
		pct, has := got[id]
		c.m[id] = contextPctMemoEntry{pct: pct, has: has, at: now}
	}
}

func fillSessionContextPctMemo(rows []terminalSessionJSON) {
	ttl := terminalContextPctTTL
	if ttl <= 0 {
		fillSessionContextPct(rows)
		return
	}
	ids, byID := contextPctTargets(rows)
	if len(ids) == 0 {
		return
	}
	now := terminalContextPctNow()
	known, miss := listContextMemo.split(ids, now, ttl)
	if len(miss) > 0 {
		if got, err := lookupContextPct(miss); err == nil {
			listContextMemo.store(miss, got, now, ttl)
			for id, pct := range got {
				known[id] = pct
			}
		}
	}
	setContextPct(rows, byID, known)
}

type terminalSlimRowJSON struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
	Dormant   bool   `json:"dormant"`
	ScrollRev string `json:"scrollRev,omitempty"`
	PreviewOf string `json:"previewOf,omitempty"`
}

type terminalSlimEnvelope struct {
	Sessions    []terminalSlimRowJSON `json:"sessions"`
	SessionsRev int64                 `json:"sessionsRev"`
	Epoch       string                `json:"epoch"`
}

func (r *Router) writeTerminalListSlim(w http.ResponseWriter, req *http.Request, output, envelope bool) {
	_, bridgeRev := r.chatbridge.bridgeView()
	rev := r.termHub.Rev() + bridgeRev
	sessions := r.termHub.List()
	rows := make([]terminalSlimRowJSON, 0, len(sessions))
	for _, s := range sessions {
		row := terminalSlimRowJSON{
			ID:        s.ID,
			Title:     s.TitleSnapshot(),
			Cols:      s.Cols,
			Rows:      s.Rows,
			Dormant:   s.IsDormant(),
			PreviewOf: s.PreviewOf(),
		}
		if output && !row.Dormant {
			if sr, ok := s.ScrollRev(); ok {
				row.ScrollRev = sr
			}
		}
		rows = append(rows, row)
	}
	w.Header().Set("X-Sessions-Rev", strconv.FormatInt(rev, 10))
	if envelope {
		writeJSONTagged(w, req, terminalSlimEnvelope{Sessions: rows, SessionsRev: rev, Epoch: terminalSessionsEpoch}, nil)
		return
	}
	writeJSONTagged(w, req, rows, nil)
}

var (
	tagKeyHookClock = []byte(`"hookLastEventAt":`)
	tagKeyPct       = []byte(`"contextPct":`)
)

func terminalListTagBody(body []byte) []byte {
	out := make([]byte, 0, len(body))
	pos := 0
	for {
		at := bytes.Index(body[pos:], tagKeyPct)
		if at < 0 {
			break
		}
		at += pos
		out = appendWithoutHookClock(out, body[pos:at])
		start := at + len(tagKeyPct)
		end := start
		for end < len(body) && body[end] != ',' && body[end] != '}' {
			end++
		}
		out = append(out, tagKeyPct...)
		out = appendPctBucket(out, body[start:end])
		pos = end
	}
	return appendWithoutHookClock(out, body[pos:])
}

func appendWithoutHookClock(dst, seg []byte) []byte {
	for {
		at := bytes.Index(seg, tagKeyHookClock)
		if at < 0 {
			return append(dst, seg...)
		}
		start := at + len(tagKeyHookClock)
		end := etagDigitsEnd(seg, start)
		if end == start || end >= len(seg) || seg[end] != ',' {
			return append(dst, seg...)
		}
		dst = append(dst, seg[:at]...)
		seg = seg[end+1:]
	}
}

func appendPctBucket(dst, v []byte) []byte {
	f, err := strconv.ParseFloat(string(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return append(dst, v...)
	}
	b := math.Floor(f/terminalContextPctBucket) * terminalContextPctBucket
	return strconv.AppendFloat(dst, b, 'f', -1, 64)
}

func rowDisplayTitle(titles map[string]string, id string) string {
	t := titles[id]
	if t == terminalDefaultTitle {
		return ""
	}
	return t
}
