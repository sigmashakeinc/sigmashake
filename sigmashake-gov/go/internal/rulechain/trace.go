package rulechain

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

const traceMaxPayloadRunes = 2000

type TraceEntry struct {
	Step       string `json:"step"`
	Attempt    int    `json:"attempt"`
	DurationMS int64  `json:"duration_ms"`
	Input      string `json:"input"`
	Output     string `json:"output"`
	Err        string `json:"error,omitempty"`
}

type Trace struct {
	mu      sync.Mutex
	entries []TraceEntry
}

func NewTrace() *Trace { return &Trace{} }

func (t *Trace) Record(step string, attempt int, in, out any, err error, dur time.Duration) {
	if t == nil {
		return
	}
	entry := TraceEntry{
		Step:       step,
		Attempt:    attempt,
		DurationMS: dur.Milliseconds(),
		Input:      traceSummarize(in),
		Output:     traceSummarize(out),
	}
	if err != nil {
		entry.Err = traceSummarize(err.Error())
	}
	t.mu.Lock()
	t.entries = append(t.entries, entry)
	t.mu.Unlock()
}

func (t *Trace) Entries() []TraceEntry {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]TraceEntry, len(t.entries))
	copy(out, t.entries)
	return out
}

func traceSummarize(v any) string {
	if v == nil {
		return ""
	}
	var s string
	switch x := v.(type) {
	case string:
		s = x
	default:
		if b, err := json.Marshal(v); err == nil {
			s = string(b)
		} else {
			s = fmt.Sprintf("%v", v)
		}
	}
	runes := []rune(s)
	if len(runes) > traceMaxPayloadRunes {
		return string(runes[:traceMaxPayloadRunes]) + "...(truncated)"
	}
	return s
}
