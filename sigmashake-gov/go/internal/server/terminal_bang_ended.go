package server

import (
	"bytes"
	"encoding/json"
	"strings"
)

type bangEndRecord struct {
	Type              string `json:"type"`
	Subtype           string `json:"subtype"`
	QuerySource       string `json:"querySource"`
	AgentID           string `json:"agentId"`
	IsSidechain       bool   `json:"isSidechain"`
	IsCompactSummary  bool   `json:"isCompactSummary"`
	IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
	Message           struct {
		Model      string          `json:"model"`
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

var bangNoMeaningPrefixes = []string{"<local-command", "<command-"}

const bangSyntheticModel = "<synthetic>"

type bangKind int

const (
	bangKindNone bangKind = iota
	bangKindCaveat
	bangKindInput
	bangKindOutput
)

func (r *bangEndRecord) bashKind() bangKind {
	if r.Type != "user" || r.IsCompactSummary {
		return bangKindNone
	}
	text := strings.TrimSpace(bangText(r.Message.Content))
	switch {
	case strings.HasPrefix(text, "<local-command-caveat>"):
		return bangKindCaveat
	case strings.HasPrefix(text, "<bash-input>"):
		return bangKindInput
	case strings.HasPrefix(text, "<bash-stdout>"), strings.HasPrefix(text, "<bash-stderr>"):
		return bangKindOutput
	}
	return bangKindNone
}

func (r *bangEndRecord) verdict() (ended, meaning bool) {
	if r.IsSidechain {
		return false, false
	}
	switch r.Type {
	case "system":
		return r.systemVerdict()
	case "assistant":
		return r.IsAPIErrorMessage || r.syntheticReply(), true
	case "user":
		return r.userVerdict()
	}
	return false, false
}

func (r *bangEndRecord) syntheticReply() bool {
	return r.Message.StopReason == "stop_sequence" && r.Message.Model == bangSyntheticModel &&
		!bangHasToolUse(r.Message.Content)
}

func bangHasToolUse(raw json.RawMessage) bool {
	var blocks []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "tool_use" {
			return true
		}
	}
	return false
}

func (r *bangEndRecord) systemVerdict() (ended, meaning bool) {
	switch r.Subtype {
	case "turn_duration":
		return true, true
	case "stop_hook_summary":
		return false, true
	}
	return false, false
}

func (r *bangEndRecord) userVerdict() (ended, meaning bool) {
	if r.IsCompactSummary {
		return false, false
	}
	text := strings.TrimSpace(bangText(r.Message.Content))
	if strings.HasPrefix(text, "[Request interrupted") {
		return true, true
	}
	for _, p := range bangNoMeaningPrefixes {
		if strings.HasPrefix(text, p) {
			return false, false
		}
	}
	return false, true
}

type bangGate struct {
	ended      bool
	started    bool
	bashStart  bool
	prevCaveat bool
	noQuery    bool
}

func (g *bangGate) mark(ended, bash bool) {
	if g.ended || !g.started {
		g.bashStart = bash
	}
	g.ended, g.started = ended, true
}

func (g *bangGate) feed(r *bangEndRecord) {
	if r.IsSidechain {
		return
	}
	kind := r.bashKind()
	switch {
	case kind == bangKindInput:
		g.noQuery = g.prevCaveat
	case kind == bangKindOutput:
		noQuery := g.noQuery
		g.noQuery = false
		if !noQuery {
			g.mark(false, true)
		}
	case r.Type == "api-request":
		if strings.HasPrefix(r.QuerySource, "repl_main_thread") && r.AgentID == "" {
			g.mark(false, false)
		}
	default:
		if ended, meaning := r.verdict(); meaning {
			g.noQuery = false
			g.mark(ended, false)
		}
	}
	g.prevCaveat = kind == bangKindCaveat
}

func bangGateOf(data []byte) *bangGate {
	g := new(bangGate)
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		var rec bangEndRecord
		if len(line) == 0 || json.Unmarshal(line, &rec) != nil {
			continue
		}
		g.feed(&rec)
	}
	return g
}

func (g *bangGate) turnEnded() bool { return g.started && g.ended }

func (g *bangGate) replyToBash() bool { return g.started && !g.ended && g.bashStart }
