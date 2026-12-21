package terminal

import (
	"strings"
	"time"
)

type ClaudeBangPrompt struct {
	Ready    bool `json:"ready"`
	BashMode bool `json:"bashMode"`
	HasDraft bool `json:"hasDraft"`

	FaintGuardMs int64 `json:"faintGuardMs,omitempty"`
}

func ClaudeBangPromptState(s *Session) ClaudeBangPrompt {
	screen, faint, ok := claudeScreenFaintFresh(s)
	p := claudeBangPromptOf(screen, faint, ok)
	if p.Ready {
		if hold := s.claudeFaintGuardHoldOf(screen, faint, ok); hold > 0 {
			p.Ready = false
			p.FaintGuardMs = (hold + time.Millisecond - 1).Milliseconds()
		}
	}
	return p
}

func claudeBangPromptOf(screen string, faint []int, ok bool) ClaudeBangPrompt {
	if !ok {
		return ClaudeBangPrompt{}
	}
	switch kind, draft := claudeBashBox(screen, faint); kind {
	case claudeBashBoxLive:
		return ClaudeBangPrompt{BashMode: true, HasDraft: draft}
	case claudeBashBoxStale:
		return ClaudeBangPrompt{}
	}
	switch claudeInputBox(screen) {
	case claudeInputDraft:
		return ClaudeBangPrompt{HasDraft: true}
	case claudeInputEmpty:
		return ClaudeBangPrompt{Ready: !claudeBangBusy(screen)}
	}
	return ClaudeBangPrompt{}
}

type claudeBashBoxKind int

const (
	claudeBashBoxNone claudeBashBoxKind = iota
	claudeBashBoxLive
	claudeBashBoxStale
)

var claudeBashFooters = []string{"! for shell mode", "! for bash mode"}

func claudeIsBashFooter(t string) bool {
	for _, f := range claudeBashFooters {
		if strings.HasPrefix(t, f) {
			return true
		}
	}
	return false
}

var claudeSpinnerLine = lazyRe(`^[·✢✳✶✻✽*][\s\x{00a0}]+[\p{L}'-]+…\s+\(`)

var claudeSpinnerCol0 = lazyRe(`^[·✢✳✶✻✽*][\s\x{00a0}]+\S.*…(?:\s+\(.*)?$`)

var claudeRetryRow = lazyRe(`^✻[\s\x{00a0}]+(?:Waiting for API response\b|No respon|Auto mode check unavailable\b|.*\s·\s(?:(?:Retrying|next try|will retry) in\s|retrying(?: once)?, waiting up to\s))`)

var claudeGlyphRow = lazyRe(`^[·✢✳✶✻✽*]$`)

func claudeSpinnerRow(raw string) bool {
	return claudeSpinnerCol0().MatchString(raw) || claudeRetryRow().MatchString(raw) || claudeGlyphRow().MatchString(raw)
}

const (
	claudeBandHeader     = "Original prompt: "
	claudeBandMaxRows    = 4
	claudeBandSearchRows = 10
)

func claudeMaskBand(lines []string, end int) {
	last := min(end, len(lines)) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	for i := last; i >= 0 && i > last-claudeBandSearchRows; i-- {
		if !strings.HasPrefix(lines[i], claudeBandHeader) {
			continue
		}
		to := min(last, i+claudeBandMaxRows-1)
		far := to < last
		if far && !claudeBandTailIsFlat(lines[to+1:last+1]) {
			return
		}
		claudeMaskBandRows(lines, i, to, far)
		return
	}
}

var claudeBareSpinnerWord = lazyRe(`^[·✢✳✶✻✽*][\s\x{00a0}]+[\p{L}'-]+…$`)

var claudeSpinnerTimer = lazyRe(`^[·✢✳✶✻✽*][\s\x{00a0}]+\S.*…\s+\(\d+[smh]`)

func claudeBandTailIsFlat(rows []string) bool {
	for _, r := range rows {
		if strings.TrimSpace(r) == "" {
			continue
		}
		if strings.HasPrefix(r, " ") || strings.HasPrefix(r, " ") || strings.ContainsAny(r, "⎿☐☒◻◼✔") {
			return false
		}
	}
	return true
}

func claudeMaskBandRows(lines []string, header, to int, far bool) {
	for j := header; j <= to; j++ {
		if j > header && (claudeLiveTurnRow(lines[j]) || far && claudeFarSpinnerRow(lines[j])) {
			return
		}
		lines[j] = ""
	}
}

func claudeFarSpinnerRow(raw string) bool {
	t := strings.TrimSpace(raw)
	if claudeSpinnerRow(strings.TrimRight(raw, "  ")) && (!strings.HasPrefix(raw, "*") || claudeGlyphRow().MatchString(t)) {
		return true
	}
	return claudeBareSpinnerWord().MatchString(t) || claudeSpinnerTimer().MatchString(t)
}

func claudeLiveTurnRow(raw string) bool {
	t := strings.TrimSpace(raw)
	if strings.Contains(strings.ToLower(t), "esc to interrupt") || claudeRetryRow().MatchString(strings.TrimRight(raw, " \u00a0")) {
		return true
	}
	return claudeSpinnerLine().MatchString(t) && strings.Contains(t, " · ")
}

func claudeBangBusy(screen string) bool {
	lines := strings.Split(screen, "\n")
	end := claudeBoxTopRule(lines)
	claudeMaskBand(lines, end)
	if claudeTurnShown(strings.Join(lines, "\n")) {
		return true
	}
	return claudeSpinnerIn(lines) || claudeSpinnerAbove(lines, end)
}

func claudeSpinnerAbove(lines []string, end int) bool {
	for i := min(end, len(lines)) - 1; i >= 0; i-- {
		if claudeSpinnerRow(strings.TrimRight(lines[i], " \u00a0")) {
			return true
		}
	}
	return false
}

func claudeSpinnerIn(lines []string) bool {
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < claudeScreenStatusLines; i-- {
		raw := strings.TrimRight(lines[i], " \u00a0")
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		seen++
		if claudeSpinnerRow(raw) || claudeSpinnerLine().MatchString(t) {
			return true
		}
	}
	return false
}

func claudeBoxTopRule(lines []string) int {
	if i := claudeLastBoxPrompt(lines); i > 0 {
		return i - 1
	}
	return 0
}

func claudeBashBox(screen string, faint []int) (kind claudeBashBoxKind, draft bool) {
	lines := strings.Split(screen, "\n")
	if len(faint) != len(lines) {
		faint = nil
	}
	for i := len(lines) - 1; i >= 1; i-- {
		if claudeLiveNormalBox(lines, i) {
			return claudeBashBoxNone, false
		}
		if kind, draft, found := claudeBashBoxAt(lines, faint, i); found {
			return kind, draft
		}
	}
	return claudeBashBoxNone, false
}

func claudeBashBoxAt(lines []string, faint []int, i int) (kind claudeBashBoxKind, draft, found bool) {
	t := claudeBoxText(lines[i])
	if !strings.HasPrefix(t, "!") || claudeIsBashFooter(t) || !isClaudeRule(lines[i-1]) {
		return claudeBashBoxNone, false, false
	}
	endAt := claudeNextRule(lines, i+1)
	if endAt < 0 {
		return claudeBashBoxNone, false, false
	}
	if !claudeBashBelowIsFooter(lines[endAt+1:]) {
		return claudeBashBoxStale, false, true
	}
	return claudeBashBoxLive, claudeBashBoxHasDraft(lines, faint, i, endAt), true
}

func claudeBashBoxHasDraft(lines []string, faint []int, i, endAt int) bool {
	first := strings.TrimSpace(strings.TrimPrefix(claudeBoxText(lines[i]), "!"))
	if claudeLiveText(first, faint, i) {
		return true
	}
	for j := i + 1; j < endAt; j++ {
		if claudeLiveText(claudeBoxText(lines[j]), faint, j) {
			return true
		}
	}
	return false
}

func claudeLiveNormalBox(lines []string, i int) bool {
	rest, prompt := claudePromptText(lines[i])
	if !prompt || !isClaudeRule(lines[i-1]) {
		return false
	}
	endAt := claudeNextRule(lines, i+1)
	if endAt < 0 || claudeHasBashFooter(lines[endAt+1:]) {
		return false
	}
	return claudeInputBoxAt(lines, i, rest) != claudeInputNoBox
}

func claudeHasBashFooter(below []string) bool {
	for _, l := range below {
		if claudeIsBashFooter(claudeBoxText(l)) {
			return true
		}
	}
	return false
}

func claudeLiveText(t string, faint []int, j int) bool {
	visible := 0
	for _, r := range t {
		if r != ' ' && r != '\u00a0' {
			visible++
		}
	}
	if faint != nil {
		visible -= faint[j]
	}
	return visible > 0
}

func claudeNextRule(lines []string, from int) int {
	for k := from; k < len(lines); k++ {
		if isClaudeRule(lines[k]) {
			return k
		}
	}
	return -1
}

func claudeBashBelowIsFooter(below []string) bool {
	for _, l := range below {
		if isClaudeRule(l) {
			return false
		}
		t := claudeBoxText(l)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "!") {
			if !claudeIsBashFooter(t) {
				return false
			}
			continue
		}
		if _, prompt := claudePromptText(t); prompt || claudeMenuOption().MatchString(t) {
			return false
		}
	}
	return true
}

func (s *Session) ClaudeTranscriptPath() string {
	sid := s.AgentSessionIDSnapshot()
	if !ValidAgentSessionID(sid) {
		return ""
	}
	return firstTranscript(s.claudeTranscriptDirs(), sid)
}
