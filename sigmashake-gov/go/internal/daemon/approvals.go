package daemon

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const askInputMaxRunes = 4096

const askHistoryKeep = db.AskHistoryKeep

const askFullCommandMax = 32 << 10

const askDescriptionMax = 1024

const askInsertTimeout = 500 * time.Millisecond

const askInflightMax = 16

func (d *Daemon) askInflight() chan struct{} {
	d.askOnce.Do(func() { d.askSem = make(chan struct{}, askInflightMax) })
	return d.askSem
}

const askBackgroundTimeout = 10 * time.Second

func withAskMarker(res *wire.EvalResult) *wire.EvalResult {
	marked := *res
	marked.Reason = wire.MarkAskUnrecorded(res.Reason)
	marked.AskRecorded = false
	return &marked
}

func (d *Daemon) recordAskApproval(req *reqIn, res *wire.EvalResult, input json.RawMessage) bool {
	if d == nil || d.database == nil {
		return false
	}
	source := req.Client
	if source == "" {
		source = "native"
	}
	rec := db.AskApproval{
		ID:          "ask_" + newAuditID(),
		Tool:        req.Tool,
		Input:       encodeAskInputFor(req.Tool, input, req.sessionID()),
		RuleID:      res.RuleID,
		RuleMessage: res.Reason,
		Source:      source,
		CreatedAt:   time.Now().Unix(),
	}
	sem := d.askInflight()
	select {
	case sem <- struct{}{}:
	default:
		return false
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			_ = recover()
			<-sem
		}()
		ctx, cancel := context.WithTimeout(context.Background(), askBackgroundTimeout)
		err := d.database.InsertAskApproval(ctx, rec)
		cancel()
		done <- err
		if err != nil {
			return
		}
		tctx, tcancel := context.WithTimeout(context.Background(), askBackgroundTimeout)
		defer tcancel()
		_ = d.database.TrimAskApprovals(tctx, askHistoryKeep)
	}()
	timer := time.NewTimer(askInsertTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err == nil
	case <-timer.C:
		return false
	}
}

type askEnvelope struct {
	Tool      string          `json:"tool"`
	SessionID string          `json:"session_id,omitempty"`
	Input     json.RawMessage `json:"input"`
}

func encodeAskInput(tool string, input json.RawMessage) string {
	return encodeAskInputFor(tool, input, "")
}

func encodeAskInputFor(tool string, input json.RawMessage, session string) string {
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	s, ok := marshalAskEnvelope(askEnvelope{Tool: tool, SessionID: session, Input: input})
	if !ok {
		return `{"tool":"","input":{}}`
	}
	if r := []rune(s); len(r) > askInputMaxRunes {
		if whole, ok := wholeBashEnvelope(tool, input, session); ok {
			return whole
		}
		s = string(r[:askInputMaxRunes]) + "…[truncated]"
	}
	return s
}

func marshalAskEnvelope(env askEnvelope) (string, bool) {
	b, err := json.Marshal(env)
	return string(b), err == nil
}

func wholeBashEnvelope(tool string, input json.RawMessage, session string) (string, bool) {
	if tool != "Bash" {
		return "", false
	}
	var in struct {
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	if json.Unmarshal(input, &in) != nil || in.Command == "" {
		return "", false
	}
	var kept any = map[string]bool{"command_cut": true}
	if len(in.Command) <= askFullCommandMax {
		desc := clipRunes(in.Description, askDescriptionMax)
		if secretmask.Mask(in.Command) != in.Command || secretmask.Mask(desc) != desc {
			kept = map[string]bool{"command_masked": true}
		} else {
			m := map[string]string{"command": in.Command}
			if desc != "" {
				m["description"] = desc
			}
			kept = m
		}
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return "", false
	}
	return marshalAskEnvelope(askEnvelope{Tool: tool, SessionID: session, Input: b})
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
