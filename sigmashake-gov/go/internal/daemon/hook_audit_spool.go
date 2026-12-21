package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const hookSpoolSource = "hook-fallback-spool"

func hookSpoolRowID(lineID string) string {
	if lineID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("ssg-hook-spool-row-v1\x00" + strings.ToLower(lineID)))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

const (
	hookSpoolFormText = "text"
	hookSpoolFormCut  = "cut"
)

type hookSpoolParsed struct {
	ID         json.RawMessage `json:"id"`
	Ts         json.RawMessage `json:"ts"`
	Tool       string          `json:"tool"`
	Input      json.RawMessage `json:"input"`
	Decision   string          `json:"decision"`
	RuleID     json.RawMessage `json:"ruleId"`
	Reason     json.RawMessage `json:"reason"`
	DurationNs json.RawMessage `json:"durationNs"`
	Client     json.RawMessage `json:"client"`
	SessionID  json.RawMessage `json:"sessionId"`
	Adapter    json.RawMessage `json:"adapter"`
	InputForm  json.RawMessage `json:"inputForm"`
}

func hookSpoolInputOf(input, form json.RawMessage) (json.RawMessage, bool) {
	f := pendingString(form)
	if f != hookSpoolFormText && f != hookSpoolFormCut {
		return input, false
	}
	var text string
	if json.Unmarshal(input, &text) != nil || strings.HasPrefix(text, auditcrypt.Prefix) {
		return input, false
	}
	return json.RawMessage(text), f == hookSpoolFormCut
}

func hookSpoolDecisionOK(decision string) bool {
	switch decision {
	case wire.Allow, wire.Block, wire.Ask, wire.Force, wire.Log, wire.Shadow:
		return true
	}
	return false
}

func hookSpoolDuration(raw json.RawMessage) int64 {
	var n int64
	if len(raw) == 0 || json.Unmarshal(raw, &n) != nil || n <= 0 {
		return 0
	}
	return n
}

func hookSpoolEntryOf(line []byte) (engine.AuditEntry, bool) {
	var e hookSpoolParsed
	if json.Unmarshal(line, &e) != nil || e.Tool == "" || !hookSpoolDecisionOK(e.Decision) {
		return engine.AuditEntry{}, false
	}
	lineID := pendingString(e.ID)
	if !pendingIDShape(lineID) {
		lineID = ""
	}
	input, prepared := hookSpoolInputOf(e.Input, e.InputForm)
	return engine.AuditEntry{
		ID:            hookSpoolRowID(lineID),
		YieldToID:     strings.ToLower(lineID),
		Ts:            pendingTs(e.Ts),
		Tool:          e.Tool,
		Input:         input,
		InputPrepared: prepared,
		Decision:      e.Decision,
		RuleID:        pendingString(e.RuleID),
		Reason:        pendingString(e.Reason),
		DurationNs:    hookSpoolDuration(e.DurationNs),
		Source:        hookSpoolSource,
		Client:        pendingString(e.Client),
		SessionID:     pendingString(e.SessionID),
		Adapter:       pendingString(e.Adapter),
	}, true
}
