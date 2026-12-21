package transcriptscan

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

const (
	LocUserPrompt    = "user prompt"
	LocToolInput     = "tool input"
	LocToolResult    = "tool result"
	LocAssistantText = "assistant text"
	LocAttachment    = "attachment"
	LocCompaction    = "compaction summary"
	LocInstructions  = "user instructions"
	LocOther         = "other"
)

const (
	AgentClaude  = "claude-code"
	AgentCodex   = "codex"
	AgentUnknown = "unknown"
)

func sentToProvider(loc string) bool {
	return loc == LocUserPrompt || loc == LocToolResult || loc == LocAttachment || loc == LocCompaction || loc == LocInstructions
}

type span struct {
	loc    string
	tool   string
	text   string
	target string
	callID string
	echo   bool
}

type toolUse struct {
	name   string
	target string
}

type fileState struct {
	agent     string
	sessionID string
	time      string
	tools     map[string]toolUse
}

const maxTools = 50_000

const maxTarget = 400

type rawLine struct {
	Type       string          `json:"type"`
	SessionID  string          `json:"sessionId"`
	Timestamp  string          `json:"timestamp"`
	Message    *rawMessage     `json:"message"`
	Payload    json.RawMessage `json:"payload"`
	Attachment json.RawMessage `json:"attachment"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	rawItem
}

type rawMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type rawItem struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
	Input     json.RawMessage `json:"input"`
	Action    json.RawMessage `json:"action"`
	Summary   json.RawMessage `json:"summary"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

var disableLineFilter bool

func normalizeTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

var sessionMetaMarker = []byte(`"session_meta"`)

var toolMarkers = [][]byte{
	[]byte(`"tool_use"`), []byte(`"function_call"`), []byte(`"custom_tool_call"`),
	[]byte(`"local_shell_call"`),
}

func needsParse(line []byte) bool {
	if disableLineFilter {
		return true
	}
	return lineMayMatch(line) || bytes.Contains(line, sessionMetaMarker)
}

func hasToolMarker(line []byte) bool {
	for _, m := range toolMarkers {
		if bytes.Contains(line, m) {
			return true
		}
	}
	return false
}

func mentionsAny(line []byte, ids [][]byte) bool {
	for _, id := range ids {
		if bytes.Contains(line, id) {
			return true
		}
	}
	return false
}

func (st *fileState) parseLine(line []byte) []span {
	var rl rawLine
	if json.Unmarshal(line, &rl) != nil {
		return nil
	}
	if rl.Timestamp != "" {
		st.time = normalizeTime(rl.Timestamp)
	}
	spans, known := st.typedSpans(rl)
	if len(spans) == 0 && !known {
		return st.otherSpans(line, rl)
	}
	return spans
}

func (st *fileState) typedSpans(rl rawLine) (spans []span, known bool) {
	if rl.Type == "attachment" && len(rl.Attachment) > 0 {
		st.noteClaudeSession(rl.SessionID)
		return attachmentSpans(rl.Attachment), true
	}
	if rl.Message != nil {
		st.noteClaudeSession(rl.SessionID)
		return st.claudeSpans(rl.Type, rl.Message), isClaudeTurnType(rl.Type)
	}
	if len(rl.Payload) > 0 {
		st.setAgent(AgentCodex)
		return st.codexPayload(rl)
	}
	if isOldCodexSessionLine(rl) {
		st.sessionID = rl.ID
		return nil, true
	}
	if isCodexItemLine(rl) {
		st.setAgent(AgentCodex)
		return st.codexItem(rl.Type, rl.Role, rl.Content, rl.rawItem), codexItemKnown(rl.Type)
	}
	return nil, false
}

func (st *fileState) noteClaudeSession(sessionID string) {
	st.setAgent(AgentClaude)
	if sessionID != "" {
		st.sessionID = sessionID
	}
}

func isClaudeTurnType(typ string) bool {
	return typ == "user" || typ == "assistant"
}

func isOldCodexSessionLine(rl rawLine) bool {
	return rl.ID != "" && rl.Type == "" && rl.Role == ""
}

func isCodexItemLine(rl rawLine) bool {
	return rl.Role != "" || rl.Name != "" || rl.CallID != ""
}

func codexItemKnown(typ string) bool {
	switch typ {
	case "message", "", "function_call", "custom_tool_call", "local_shell_call",
		"function_call_output", "custom_tool_call_output", "reasoning":
		return true
	}
	return false
}

func (st *fileState) otherSpans(line []byte, rl rawLine) []span {
	if rl.SessionID != "" {
		st.setAgent(AgentClaude)
		st.sessionID = rl.SessionID
	} else {
		st.setAgent(AgentUnknown)
	}
	var v any
	_ = json.Unmarshal(line, &v)
	var out []span
	collectOther(v, func(s string) {
		out = append(out, span{loc: LocOther, text: s})
	})
	return out
}

func collectOther(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			collectOther(e, fn)
		}
	case map[string]any:
		if t, _ := x["type"].(string); t == "image" || t == "base64" {
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectOther(x[k], fn)
		}
	}
}

func (st *fileState) setAgent(a string) {
	if st.agent == "" {
		st.agent = a
	}
}

func (st *fileState) claudeSpans(typ string, m *rawMessage) []span {
	if !isClaudeTurnType(typ) {
		return nil
	}
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return []span{{loc: roleLoc(typ), text: s}}
	}
	var raws []json.RawMessage
	if json.Unmarshal(m.Content, &raws) != nil {
		return nil
	}
	var out []span
	for _, raw := range raws {
		var b block
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		out = append(out, st.blockSpans(typ, raw, b)...)
	}
	return out
}

func (st *fileState) blockSpans(typ string, raw json.RawMessage, b block) []span {
	var out []span
	switch b.Type {
	case "text":
		out = append(out, span{loc: roleLoc(typ), text: b.Text})
	case "thinking":
		out = append(out, span{loc: LocAssistantText, text: b.Thinking})
	case "tool_use":
		tool, target := b.Name, targetOf(b.Input)
		st.remember(b.ID, tool, target)
		out = append(out, st.inputSpans(tool, b.Input)...)
	case "tool_result":
		out = append(out, st.resultSpans(b.ToolUseID, b.Content)...)
	case "image", "redacted_thinking":
	default:
		var v any
		_ = json.Unmarshal(raw, &v)
		collectOther(v, func(s string) {
			out = append(out, span{loc: LocOther, text: s})
		})
	}
	return out
}

func roleLoc(typ string) string {
	if typ == "assistant" {
		return LocAssistantText
	}
	return LocUserPrompt
}

type codexPayloadItem struct {
	Type               string          `json:"type"`
	Role               string          `json:"role"`
	Content            json.RawMessage `json:"content"`
	Message            string          `json:"message"`
	Text               string          `json:"text"`
	UserInstructions   json.RawMessage `json:"user_instructions"`
	ReplacementHistory json.RawMessage `json:"replacement_history"`
	AggregatedOutput   json.RawMessage `json:"aggregated_output"`
	Stdout             json.RawMessage `json:"stdout"`
	Stderr             json.RawMessage `json:"stderr"`
	FormattedOutput    json.RawMessage `json:"formatted_output"`
	rawItem
}

func (st *fileState) codexEventSpans(it *codexPayloadItem) ([]span, bool) {
	switch it.Type {
	case "agent_reasoning", "agent_reasoning_raw_content":
		if it.Text != "" {
			return []span{{loc: LocAssistantText, text: it.Text}}, true
		}
	case "user_message":
		if it.Message != "" {
			return []span{{loc: LocUserPrompt, text: it.Message, echo: true}}, true
		}
	case "exec_command_end":
		return st.execEndSpans(it.CallID, it.AggregatedOutput, it.Stdout, it.Stderr, it.FormattedOutput), true
	}
	return nil, true
}

func (st *fileState) compactedSpans(it *codexPayloadItem) []span {
	var out []span
	if it.Message != "" {
		out = append(out, span{loc: LocCompaction, text: it.Message})
	}
	return append(out, st.historySpans(it.ReplacementHistory)...)
}

func (st *fileState) codexPayload(rl rawLine) ([]span, bool) {
	var it codexPayloadItem
	if json.Unmarshal(rl.Payload, &it) != nil {
		return nil, false
	}
	switch rl.Type {
	case "session_meta":
		if it.ID != "" {
			st.sessionID = it.ID
		}
		return nil, true
	case "event_msg":
		return st.codexEventSpans(&it)
	case "compacted":
		return st.compactedSpans(&it), true
	case "turn_context":
		if s := rawText(it.UserInstructions); s != "" {
			return []span{{loc: LocInstructions, text: s, echo: true}}, true
		}
		return nil, true
	case "response_item":
		return st.codexItem(it.Type, it.Role, it.Content, it.rawItem), codexItemKnown(it.Type)
	}
	return nil, false
}

func rawText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func (st *fileState) execEndSpans(callID string, texts ...json.RawMessage) []span {
	use := st.tools[callID]
	var out []span
	for _, raw := range texts {
		if s := rawText(raw); s != "" {
			out = append(out, span{loc: LocToolResult, tool: use.name, text: s, target: use.target, callID: callID, echo: true})
		}
	}
	return out
}

func (st *fileState) historySpans(raw json.RawMessage) []span {
	var items []struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		rawItem
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []span
	for _, h := range items {
		for _, sp := range st.codexItem(h.Type, h.Role, h.Content, h.rawItem) {
			sp.echo = true
			out = append(out, sp)
		}
	}
	return out
}

func (st *fileState) codexItem(typ, role string, content json.RawMessage, it rawItem) []span {
	switch typ {
	case "message", "":
		return codexMessage(role, content)
	case "function_call", "custom_tool_call", "local_shell_call":
		tool, in := it.Name, it.Input
		switch {
		case typ == "local_shell_call":
			tool, in = "shell", it.Action
		case it.Arguments != "":
			in = json.RawMessage(it.Arguments)
		}
		st.remember(it.CallID, tool, targetOf(in))
		return st.inputSpans(tool, in)
	case "function_call_output", "custom_tool_call_output":
		return st.resultSpans(it.CallID, it.Output)
	case "reasoning":
		return append(reasoningSpans(it.Summary), reasoningSpans(content)...)
	}
	return nil
}

func reasoningSpans(raw json.RawMessage) []span {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []span
	collectReasoning(v, func(s string) {
		out = append(out, span{loc: LocAssistantText, text: s})
	})
	return out
}

func collectReasoning(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			collectReasoning(e, fn)
		}
	case map[string]any:
		for _, k := range []string{"text", "summary_text", "reasoning_text"} {
			if s, ok := x[k].(string); ok {
				fn(s)
			}
		}
	}
}

func codexMessage(role string, content json.RawMessage) []span {
	loc := LocUserPrompt
	switch role {
	case "assistant":
		loc = LocAssistantText
	case "user":
	default:
		return nil
	}
	var s string
	if json.Unmarshal(content, &s) == nil {
		return []span{{loc: loc, text: s}}
	}
	var parts []block
	if json.Unmarshal(content, &parts) != nil {
		return nil
	}
	var out []span
	for _, p := range parts {
		if p.Text != "" {
			out = append(out, span{loc: loc, text: p.Text})
		}
	}
	return out
}

func (st *fileState) remember(id, name, target string) {
	if id == "" || len(st.tools) >= maxTools {
		return
	}
	if st.tools == nil {
		st.tools = map[string]toolUse{}
	}
	st.tools[id] = toolUse{name: name, target: target}
}

func (st *fileState) inputSpans(tool string, raw json.RawMessage) []span {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return []span{{loc: LocToolInput, tool: tool, text: string(raw)}}
	}
	var out []span
	collectStrings(v, func(s string) {
		out = append(out, span{loc: LocToolInput, tool: tool, text: s})
	})
	return out
}

func (st *fileState) resultSpans(id string, raw json.RawMessage) []span {
	use := st.tools[id]
	var out []span
	add := func(s string) {
		out = append(out, span{loc: LocToolResult, tool: use.name, text: s, target: use.target, callID: id})
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		add(unwrapOutput(s))
		return out
	}
	var parts []block
	if json.Unmarshal(raw, &parts) == nil {
		for _, p := range parts {
			if p.Type == "text" || p.Type == "" {
				add(p.Text)
			}
		}
		return out
	}
	var obj struct {
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Output != "" {
		add(obj.Output)
	}
	return out
}

func attachmentSpans(raw json.RawMessage) []span {
	var v any
	_ = json.Unmarshal(raw, &v)
	var out []span
	collectText(v, func(s string) {
		out = append(out, span{loc: LocAttachment, text: s})
	})
	return out
}

func collectText(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			collectText(e, fn)
		}
	case map[string]any:
		if t, _ := x["type"].(string); t == "image" {
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			if k != "data" && k != "base64" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectText(x[k], fn)
		}
	}
}

func unwrapOutput(s string) string {
	if !strings.HasPrefix(strings.TrimSpace(s), "{") {
		return s
	}
	var o struct {
		Output *string `json:"output"`
	}
	if json.Unmarshal([]byte(s), &o) != nil || o.Output == nil {
		return s
	}
	return *o.Output
}

func collectStrings(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			collectStrings(e, fn)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectStrings(x[k], fn)
		}
	}
}

func targetOf(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"file_path", "path", "notebook_path", "command", "cmd"} {
		switch t := m[k].(type) {
		case string:
			return clip(t)
		case []any:
			parts := make([]string, 0, len(t))
			for _, e := range t {
				if s, ok := e.(string); ok {
					parts = append(parts, s)
				}
			}
			return clip(strings.Join(parts, " "))
		}
	}
	return ""
}

func clip(s string) string {
	if len(s) > maxTarget {
		return s[:maxTarget]
	}
	return s
}
