package hook

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const hookFallbackSource = "hook-fallback"

const (
	spoolFormText = "text"
	spoolFormCut  = "cut"
)

type auditSpoolLine struct {
	ID         string          `json:"id"`
	Ts         int64           `json:"ts"`
	Tool       string          `json:"tool"`
	Input      json.RawMessage `json:"input"`
	InputForm  string          `json:"inputForm,omitempty"`
	Decision   string          `json:"decision"`
	RuleID     string          `json:"ruleId,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	DurationNs int64           `json:"durationNs,omitempty"`
	Client     string          `json:"client,omitempty"`
	SessionID  string          `json:"sessionId,omitempty"`
	Adapter    string          `json:"adapter,omitempty"`
	Source     string          `json:"source,omitempty"`
}

var auditSpoolMaxBytes int64 = 64 << 20

const auditSpoolInputMaxBytes = 8192

const (
	auditSpoolWindowBytes    = auditSpoolInputMaxBytes + 512
	auditSpoolWindowMaxBytes = 64 << 10
)

var spoolMask = secretmask.Mask

func spoolBreakByte(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', '\v', '"', '\'', '\\':
		return true
	}
	return false
}

func spoolCleanCut(input []byte, w int) int {
	for i := w - 1; i > 0; i-- {
		if spoolBreakByte(input[i]) {
			return i
		}
	}
	return 0
}

func auditSpoolMaskedHead(input []byte) (head string, whole bool) {
	w, prev := auditSpoolWindowBytes, -1
	for {
		if w >= len(input) {
			return spoolMask(string(input)), true
		}
		cut := spoolCleanCut(input, w)
		if cut <= prev {
			return head, false
		}
		head, prev = spoolMask(string(input[:cut])), cut
		if len(head) > auditSpoolInputMaxBytes || w >= auditSpoolWindowMaxBytes {
			return head, false
		}
		w = min(2*w, auditSpoolWindowMaxBytes)
	}
}

func spoolQuote(s string) json.RawMessage {
	q, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage("{}")
	}
	return q
}

func spoolMarkerSum(head string) [32]byte {
	return sha256.Sum256([]byte(head))
}

func auditSpoolInputForm(input json.RawMessage) (json.RawMessage, string) {
	if len(input) == 0 {
		return json.RawMessage("{}"), ""
	}
	head, whole := auditSpoolMaskedHead(input)
	if !whole {
		return spoolQuote(db.CutAuditInput(head, len(input), spoolMarkerSum(head))), spoolFormCut
	}
	if len(head) > auditSpoolInputMaxBytes {
		return spoolQuote(db.TruncateAuditInput(head)), spoolFormCut
	}
	if json.Valid([]byte(head)) {
		return json.RawMessage(head), ""
	}
	return spoolQuote(head), spoolFormText
}

func auditSpoolInput(input json.RawMessage) json.RawMessage {
	in, _ := auditSpoolInputForm(input)
	return in
}

func spoolLocalAudit(id string, req *wire.Request, input json.RawMessage, res *wire.EvalResult) bool {
	return spoolLocalAuditAs(id, hookFallbackSource, req, input, res)
}

func spoolLocalAuditAs(id, source string, req *wire.Request, input json.RawMessage, res *wire.EvalResult) bool {
	in, form := auditSpoolInputForm(input)
	line, err := json.Marshal(auditSpoolLine{
		ID:         id,
		Ts:         time.Now().Unix(),
		Tool:       req.Tool,
		Input:      in,
		InputForm:  form,
		Decision:   res.Decision,
		RuleID:     res.RuleID,
		Reason:     res.Reason,
		DurationNs: res.DurationNs,
		Client:     req.Client,
		SessionID:  req.SessionID,
		Adapter:    req.Adapter,
		Source:     source,
	})
	if err != nil {
		return false
	}
	_ = os.MkdirAll(config.Dir(), 0o755)
	if fi, serr := os.Stat(config.HookAuditSpoolPath()); serr == nil && fi.Size() >= auditSpoolMaxBytes {
		fmt.Fprintf(os.Stderr, "ssg: hook audit spool is full (%d bytes, cap %d): the audit row is dropped\n", fi.Size(), auditSpoolMaxBytes)
		return false
	}
	f, err := os.OpenFile(config.HookAuditSpoolPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	return werr == nil && cerr == nil
}
