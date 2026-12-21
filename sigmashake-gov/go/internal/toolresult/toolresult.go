package toolresult

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

const (
	Event           = "tool-result"
	InputPrefix     = `{"event":"tool-result"`
	Version         = 1
	KindTest        = "test"
	Pass            = "pass"
	Fail            = "fail"
	Unknown         = "unknown"
	HookPost        = "PostToolUse"
	HookPostFailure = "PostToolUseFailure"
	ToolUseIDMax    = 128
)

const rowIDNamespace = "ssg-tool-result-v1\x00"

type Row struct {
	Event   string `json:"event"`
	V       int    `json:"v"`
	Kind    string `json:"kind"`
	Outcome string `json:"outcome"`
	Hook    string `json:"hook,omitempty"`
}

type Policy struct {
	MinClientVersion   string
	PassOnPostToolUse  bool
	PassOnBashResponse bool
	FailOnExitLine     bool
}

var DenialField = ""

func Encode(kind, outcome, hook string) (string, bool) {
	if kind != KindTest || !validOutcome(outcome) || !validHook(hook) {
		return "", false
	}
	b, err := json.Marshal(Row{Event: Event, V: Version, Kind: kind, Outcome: outcome, Hook: hook})
	if err != nil {
		return "", false
	}
	return string(b), true
}

func Decode(input string) (Row, bool) {
	if !IsResultInput(input) {
		return Row{}, false
	}
	dec := json.NewDecoder(strings.NewReader(input))
	dec.DisallowUnknownFields()
	var row Row
	if err := dec.Decode(&row); err != nil {
		return Row{}, false
	}
	canon, ok := Encode(row.Kind, row.Outcome, row.Hook)
	if !ok || canon != input {
		return Row{}, false
	}
	return row, true
}

func IsResultInput(input string) bool {
	return strings.HasPrefix(input, InputPrefix)
}

func ValidToolUseID(s string) bool {
	if len(s) == 0 || len(s) > ToolUseIDMax {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !idByte(s[i]) {
			return false
		}
	}
	return true
}

func RowID(toolUseID string) string {
	sum := sha256.Sum256([]byte(rowIDNamespace + toolUseID))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x80
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func PolicyFor(client string) Policy {
	if client == "claude-code" {
		return Policy{PassOnBashResponse: true, FailOnExitLine: true}
	}
	return Policy{}
}

func Derive(hookEvent string, parsed map[string]json.RawMessage, p Policy, clientVersion string) string {
	resp := responseObject(parsed)
	switch {
	case flagSet(parsed, resp, "interrupted", "isInterrupt", "is_interrupt"):
		return Unknown
	case DenialField != "" && flagSet(parsed, resp, DenialField):
		return ""
	}
	if code, ok := exitCodeOf(resp); ok {
		if code == 0 {
			return Pass
		}
		return Fail
	}
	return deriveByEvent(hookEvent, parsed, resp, p, clientVersion)
}

func deriveByEvent(hookEvent string, parsed, resp map[string]json.RawMessage, p Policy, clientVersion string) string {
	switch {
	case hookEvent == HookPostFailure:
		return deriveFailure(parsed, p)
	case flagSet(parsed, resp, "is_error", "isError"):
		return Fail
	case hookEvent == HookPost && passByPolicy(resp, p, clientVersion):
		return Pass
	}
	return Unknown
}

func deriveFailure(parsed map[string]json.RawMessage, p Policy) string {
	if !p.FailOnExitLine || exitLineFails(parsed) {
		return Fail
	}
	return Unknown
}

func exitLineFails(parsed map[string]json.RawMessage) bool {
	var text string
	if json.Unmarshal(parsed["error"], &text) != nil {
		return false
	}
	first, _, _ := strings.Cut(text, "\n")
	digits, ok := strings.CutPrefix(first, "Exit code ")
	return ok && digitsOnly(digits) && strings.Trim(digits, "0") != ""
}

func passByPolicy(resp map[string]json.RawMessage, p Policy, clientVersion string) bool {
	if p.PassOnBashResponse && hasKeys(resp, "stdout", "stderr") {
		return true
	}
	return p.PassOnPostToolUse && versionAtLeast(clientVersion, p.MinClientVersion)
}

func hasKeys(obj map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		if _, ok := obj[k]; !ok {
			return false
		}
	}
	return true
}

var exitKeys = []string{"exit_code", "exitCode", "returncode", "returnCode", "exit_status"}

func responseObject(parsed map[string]json.RawMessage) map[string]json.RawMessage {
	for _, k := range []string{"tool_response", "toolResponse"} {
		var obj map[string]json.RawMessage
		if json.Unmarshal(parsed[k], &obj) == nil && obj != nil {
			return obj
		}
	}
	return nil
}

func flagSet(top, resp map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		if isTrue(top[k]) || isTrue(resp[k]) {
			return true
		}
	}
	return false
}

func isTrue(raw json.RawMessage) bool {
	var b bool
	return json.Unmarshal(raw, &b) == nil && b
}

func exitCodeOf(resp map[string]json.RawMessage) (int64, bool) {
	for _, k := range exitKeys {
		if n, ok := integral(resp[k]); ok {
			return n, true
		}
	}
	return 0, false
}

func integral(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || (raw[0] != '-' && !isDigit(raw[0])) {
		return 0, false
	}
	var n int64
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	return n, true
}

func versionAtLeast(have, need string) bool {
	a, okA := dottedInts(have)
	b, okB := dottedInts(need)
	if !okA || !okB {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := component(a, i), component(b, i)
		if x != y {
			return x > y
		}
	}
	return true
}

func component(v []int, i int) int {
	if i < len(v) {
		return v[i]
	}
	return 0
}

func dottedInts(s string) ([]int, bool) {
	if s == "" {
		return nil, false
	}
	parts := strings.Split(s, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		if !digitsOnly(p) {
			return nil, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func digitsOnly(p string) bool {
	if p == "" {
		return false
	}
	for i := 0; i < len(p); i++ {
		if !isDigit(p[i]) {
			return false
		}
	}
	return true
}

func validOutcome(o string) bool {
	return o == Pass || o == Fail || o == Unknown
}

func validHook(h string) bool {
	return h == "" || h == HookPost || h == HookPostFailure
}

func idByte(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '-'
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}
