package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

const MaxRequestBytes = 1 << 20

type Request struct {
	Tool              string          `json:"tool"`
	Input             json.RawMessage `json:"input"`
	PID               int             `json:"pid,omitempty"`
	Client            string          `json:"client,omitempty"`
	SessionID         string          `json:"session_id,omitempty"`
	ToolUseID         string          `json:"tool_use_id,omitempty"`
	AskMode           string          `json:"ask_mode,omitempty"`
	Adapter           string          `json:"adapter,omitempty"`
	TerminalSessionID string          `json:"terminal_session_id,omitempty"`

	AgentID      string `json:"agent_id,omitempty"`
	AgentType    string `json:"agent_type,omitempty"`
	SeatRole     string `json:"seat_role,omitempty"`
	SeatID       string `json:"seat_id,omitempty"`
	SeatResolved bool   `json:"-"`
	Cwd          string `json:"cwd,omitempty"`

	ClientBuild *ClientBuild `json:"client_build,omitempty"`
}

type ClientBuild struct {
	Version    string `json:"version"`
	CommitUnix int64  `json:"commit_unix"`
}

type DaemonBuild struct {
	Version    string `json:"version"`
	CommitUnix int64  `json:"commit_unix"`
	BuildID    string `json:"build_id,omitempty"`
	ImageStale bool   `json:"image_stale,omitempty"`
}

const (
	AdapterCodex       = "codex"
	AdapterCursor      = "cursor"
	AdapterCopilot     = "copilot"
	AdapterOpencode    = "opencode"
	AdapterAntigravity = "antigravity"
	AdapterGrok        = "grok"
)

func AdapterOrigin(id string) string {
	switch id {
	case AdapterCodex, AdapterCursor, AdapterCopilot, AdapterOpencode, AdapterAntigravity, AdapterGrok:
		return id
	}
	return ""
}

const ErrStaleImage = "stale_image"

//goperf:ignore GP001 wire key order
type EvalResult struct {
	Error          string       `json:"error,omitempty"`
	Decision       string       `json:"decision"`
	RuleID         string       `json:"rule_id,omitempty"`
	Reason         string       `json:"reason,omitempty"`
	MatchedPattern string       `json:"matched_pattern,omitempty"`
	Suggestion     string       `json:"suggestion,omitempty"`
	Substitute     string       `json:"substitute,omitempty"`
	Run            string       `json:"run,omitempty"`
	Webhook        string       `json:"webhook,omitempty"`
	Context        string       `json:"context,omitempty"`
	DurationNs     int64        `json:"duration_ns,omitempty"`
	SourceFile     string       `json:"source_file,omitempty"`
	DaemonBuild    *DaemonBuild `json:"daemon_build,omitempty"`
	SessionRuleset string       `json:"session_ruleset,omitempty"`
	Degraded       bool         `json:"degraded,omitempty"`
	DegradedReason string       `json:"degraded_reason,omitempty"`
	AskRecorded    bool         `json:"ask_recorded,omitempty"`
	DegradedKnown  bool         `json:"-"`
}

const AskUnrecordedMarker = "(ssg: ask row not recorded) "

func MarkAskUnrecorded(reason string) string {
	if strings.HasPrefix(reason, AskUnrecordedMarker) {
		return reason
	}
	return AskUnrecordedMarker + reason
}

const (
	ReasonRuleLoadTransient    = "rule_load_transient"
	ReasonRuleLoadFailed       = "rule_load_failed"
	ReasonRulesCorrupt         = "rules_corrupt"
	ReasonZeroRules            = "zero_rules"
	ReasonIncompleteCoverage   = "incomplete_coverage"
	ReasonEvaluatorUnavailable = "evaluator_unavailable"
	ReasonSourceIncomplete     = "source_incomplete"
)

func (r *EvalResult) UnmarshalJSON(data []byte) error {
	type plainEvalResult EvalResult
	var decoded plainEvalResult
	aux := struct {
		*plainEvalResult
		Degraded *bool `json:"degraded"`
	}{plainEvalResult: &decoded}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*r = EvalResult(decoded)
	if aux.Degraded != nil {
		r.Degraded = *aux.Degraded
		r.DegradedKnown = true
	}
	return nil
}

const (
	Allow  = "allow"
	Block  = "block"
	Log    = "log"
	Shadow = "shadow"
	Ask    = "ask"
	Force  = "force"
)

func Strictness(decision string) int {
	switch decision {
	case Block:
		return 4
	case Ask:
		return 3
	case Force:
		return 2
	case Log, Shadow:
		return 1
	default:
		return 0
	}
}

func Normalize(raw []byte) (*Request, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}

	req := &Request{}
	if tn, ok := m["tool_name"]; ok {
		req.Tool = asString(tn)
		req.Input = m["tool_input"]
	} else if tn, ok := m["toolName"]; ok {
		req.Tool = asString(tn)
		req.Input = m["toolInput"]
	} else {
		req.Tool = asString(m["tool"])
		req.Input = m["input"]
	}
	if req.Tool == "" {
		return nil, errors.New("wire: missing tool / tool_name")
	}
	if len(req.Input) == 0 {
		req.Input = json.RawMessage("{}")
	}

	req.SessionID = firstString(m, "session_id", "sessionId")
	req.ToolUseID = firstString(m, "tool_use_id", "toolUseId")
	req.AgentID = clampAgentField(firstString(m, "agent_id", "agentId"))
	req.AgentType = clampAgentField(firstString(m, "agent_type", "agentType"))
	req.Cwd = firstString(m, "cwd")
	return req, nil
}

func ExitCode(decision string) int {
	switch decision {
	case Block, Force:
		return 2
	default:
		return 0
	}
}

func asString(r json.RawMessage) string {
	if len(r) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		return ""
	}
	return s
}

func firstString(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := asString(v); s != "" {
				return s
			}
		}
	}
	return ""
}

const maxAgentFieldBytes = 256

const (
	FieldAgentID    = "ssg_agent_id"
	FieldAgentType  = "ssg_agent_type"
	FieldSeatRole   = "ssg_seat_role"
	FieldSeatID     = "ssg_seat_id"
	FieldStreamLive = "ssg_stream_live"
)

type AgentContext struct {
	AgentID    string
	AgentType  string
	SeatRole   string
	SeatID     string
	StreamLive bool
}

func SeatFromEnv(getenv func(string) string) (role, id string) {
	return clampAgentField(getenv("SSG_SEAT_ROLE")), clampAgentField(getenv("SSG_SEAT_ID"))
}

func (r *Request) Context() AgentContext {
	return AgentContext{AgentID: r.AgentID, AgentType: r.AgentType, SeatRole: r.SeatRole, SeatID: r.SeatID}
}

func clampAgentField(s string) string {
	if len(s) > maxAgentFieldBytes {
		return s[:maxAgentFieldBytes]
	}
	return s
}

func InjectAgentContext(input json.RawMessage, c AgentContext) json.RawMessage {
	empty := c == AgentContext{}
	if empty && !mayHoldAgentKeys(input) {
		return input
	}
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return input
	}
	if c == (AgentContext{StreamLive: true}) && !mayHoldAgentKeys(input) {
		return spliceStreamLive(trimmed, input)
	}
	return rewriteAgentKeys(trimmed, input, c)
}

func rewriteAgentKeys(trimmed, orig json.RawMessage, c AgentContext) json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return orig
	}
	had := dropAgentKeys(m)
	if c == (AgentContext{}) && !had {
		return orig
	}
	setAgentKeys(m, c)
	out, err := encodeNoHTMLEscape(m)
	if err != nil {
		return orig
	}
	return out
}

func spliceStreamLive(trimmed, orig json.RawMessage) json.RawMessage {
	const key = `"` + FieldStreamLive + `":"true"`
	rest := bytes.TrimLeft(trimmed[1:], " \t\r\n")
	if len(rest) == 0 {
		return orig
	}
	sep := ","
	if rest[0] == '}' {
		sep = ""
	}
	out := make([]byte, 0, 1+len(key)+len(sep)+len(rest))
	out = append(out, '{')
	out = append(out, key...)
	out = append(out, sep...)
	out = append(out, rest...)
	return out
}

func mayHoldAgentKeys(input json.RawMessage) bool {
	return bytes.Contains(input, []byte(`"ssg_`)) || bytes.Contains(input, []byte(`\u`))
}

func dropAgentKeys(m map[string]json.RawMessage) bool {
	had := false
	for _, k := range [...]string{FieldAgentID, FieldAgentType, FieldSeatRole, FieldSeatID, FieldStreamLive} {
		if _, ok := m[k]; ok {
			had = true
			delete(m, k)
		}
	}
	return had
}

func setAgentKeys(m map[string]json.RawMessage, c AgentContext) {
	set := func(k, v string) {
		if v == "" {
			return
		}
		if b, err := encodeNoHTMLEscape(v); err == nil {
			m[k] = b
		}
	}
	set(FieldAgentID, c.AgentID)
	set(FieldAgentType, c.AgentType)
	set(FieldSeatRole, c.SeatRole)
	set(FieldSeatID, c.SeatID)
	if c.StreamLive {
		set(FieldStreamLive, "true")
	}
}

func encodeNoHTMLEscape(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
