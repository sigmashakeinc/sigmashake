package usage

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"time"
)

type Tokens struct {
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite5m int64
	CacheWrite1h int64
}

func (t Tokens) Total() int64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
}

func (t Tokens) Context() int64 {
	return t.Input + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
}

const (
	HarnessClaude = "claude-code"
	HarnessCodex  = "codex"
)

const (
	RoleMain     = "main"
	RoleSubagent = "subagent"
)

type event struct {
	harness   string
	project   string
	role      string
	sessionID string
	model     string
	key       string
	at        time.Time
	tok       Tokens
	sidechain bool
}

func hashKey(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func clamp0(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

type claudeLine struct {
	Type        string          `json:"type"`
	UUID        string          `json:"uuid"`
	RequestID   string          `json:"requestId"`
	SessionID   string          `json:"sessionId"`
	Timestamp   string          `json:"timestamp"`
	IsSidechain bool            `json:"isSidechain"`
	Message     json.RawMessage `json:"message"`
}

type claudeMessage struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	Usage *struct {
		Input         int64 `json:"input_tokens"`
		Output        int64 `json:"output_tokens"`
		CacheRead     int64 `json:"cache_read_input_tokens"`
		CacheCreation int64 `json:"cache_creation_input_tokens"`
		Split         *struct {
			E5m int64 `json:"ephemeral_5m_input_tokens"`
			E1h int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	} `json:"usage"`
}

func parseClaude(line []byte) (event, bool, error) {
	var l claudeLine
	if err := json.Unmarshal(line, &l); err != nil {
		return event{}, false, err
	}
	m, ok, err := claudeUsageMessage(&l)
	if err != nil || !ok {
		return event{}, false, err
	}
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return event{}, false, fmt.Errorf("bad timestamp: %w", err)
	}
	t := claudeTokens(&m)
	if t.Total() == 0 {
		return event{}, false, nil
	}
	return event{
		harness:   HarnessClaude,
		sessionID: l.SessionID,
		model:     m.Model,
		key:       claudeEventKey(&m, &l),
		at:        at,
		tok:       t,
		sidechain: l.IsSidechain,
	}, true, nil
}

func claudeUsageMessage(l *claudeLine) (m claudeMessage, ok bool, err error) {
	if l.Type != "" && l.Type != "assistant" {
		return m, false, nil
	}
	if len(l.Message) == 0 || l.Message[0] != '{' {
		return m, false, nil
	}
	if err := json.Unmarshal(l.Message, &m); err != nil {
		return m, false, err
	}
	if m.Usage == nil || m.Model == "<synthetic>" {
		return m, false, nil
	}
	return m, true, nil
}

func claudeTokens(m *claudeMessage) Tokens {
	u := m.Usage
	t := Tokens{
		Input:     clamp0(u.Input),
		Output:    clamp0(u.Output),
		CacheRead: clamp0(u.CacheRead),
	}
	create := clamp0(u.CacheCreation)
	if u.Split != nil {
		t.CacheWrite5m = clamp0(u.Split.E5m)
		t.CacheWrite1h = clamp0(u.Split.E1h)
		if rest := create - t.CacheWrite5m - t.CacheWrite1h; rest > 0 {
			t.CacheWrite5m += rest
		}
	} else {
		t.CacheWrite5m = create
	}
	return t
}

func claudeEventKey(m *claudeMessage, l *claudeLine) string {
	switch {
	case m.ID != "":
		return "m:" + m.ID
	case l.RequestID != "":
		return "r:" + l.RequestID
	case l.UUID != "":
		return "u:" + l.UUID
	}
	return ""
}

type codexState struct {
	SessionID string   `json:"sessionId,omitempty"`
	Model     string   `json:"model,omitempty"`
	Cwd       string   `json:"cwd,omitempty"`
	HasPrev   bool     `json:"hasPrev,omitempty"`
	Prev      [3]int64 `json:"prev,omitempty"`
}

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexUsage struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Output int64 `json:"output_tokens"`
}

type codexPayload struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Model string `json:"model"`
	Cwd   string `json:"cwd"`
	Info  *struct {
		Last  *codexUsage `json:"last_token_usage"`
		Total *codexUsage `json:"total_token_usage"`
	} `json:"info"`
}

func codexProject(cwd string) string {
	c := strings.TrimSpace(cwd)
	if c == "" {
		return "codex"
	}
	c = strings.TrimLeft(c, "/")
	c = strings.NewReplacer("/", "-", "\\", "-").Replace(c)
	return "-" + c
}

func parseCodex(line []byte, st *codexState, fallback time.Time) (event, bool, error) {
	var l codexLine
	if err := json.Unmarshal(line, &l); err != nil {
		return event{}, false, err
	}
	if len(l.Payload) == 0 || l.Payload[0] != '{' {
		return event{}, false, nil
	}
	var p codexPayload
	if err := json.Unmarshal(l.Payload, &p); err != nil {
		return event{}, false, err
	}
	if codexApplyMeta(&l, &p, st) {
		return event{}, false, nil
	}
	if p.Type != "token_count" || p.Info == nil {
		return event{}, false, nil
	}
	last, tot, ok := codexLastUsage(p.Info.Last, p.Info.Total, st)
	if !ok {
		return event{}, false, nil
	}
	ev, ok := codexEvent(&l, st, last, tot, fallback)
	return ev, ok, nil
}

func codexApplyMeta(l *codexLine, p *codexPayload, st *codexState) bool {
	switch l.Type {
	case "session_meta", "turn_context":
		if l.Type == "session_meta" && p.ID != "" {
			st.SessionID = p.ID
		}
		if p.Model != "" {
			st.Model = p.Model
		}
		if p.Cwd != "" {
			st.Cwd = p.Cwd
		}
		return true
	}
	return false
}

func codexLastUsage(last, total *codexUsage, st *codexState) (_ *codexUsage, tot codexUsage, ok bool) {
	if total != nil {
		cur := [3]int64{total.Input, total.Cached, total.Output}
		if st.HasPrev && cur == st.Prev {
			return nil, tot, false
		}
		prev := [3]int64{}
		if st.HasPrev {
			prev = st.Prev
		}
		st.Prev, st.HasPrev = cur, true
		tot = *total
		if last == nil {
			d := codexUsage{Input: cur[0] - prev[0], Cached: cur[1] - prev[1], Output: cur[2] - prev[2]}
			if d.Input < 0 || d.Cached < 0 || d.Output < 0 {
				return nil, tot, false
			}
			last = &d
		}
	}
	if last == nil {
		return nil, tot, false
	}
	return last, tot, true
}

func codexEvent(l *codexLine, st *codexState, last *codexUsage, tot codexUsage, fallback time.Time) (event, bool) {
	in := clamp0(last.Input)
	cached := min(clamp0(last.Cached), in)
	t := Tokens{Input: in - cached, Output: clamp0(last.Output), CacheRead: cached}
	if t.Total() == 0 {
		return event{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		at = fallback
	}
	model := st.Model
	if model == "" {
		model = "unknown"
	}
	key := fmt.Sprintf("x:%s|%d|%d|%d|%d|%d|%d", l.Timestamp, in, cached, last.Output, tot.Input, tot.Cached, tot.Output)
	return event{
		harness:   HarnessCodex,
		project:   codexProject(st.Cwd),
		role:      RoleMain,
		sessionID: st.SessionID,
		model:     model,
		key:       key,
		at:        at,
		tok:       t,
	}, true
}
