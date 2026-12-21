package accept

import (
	"regexp"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	maxFullJudgeText = 32 << 10
	cutMinTailRows   = 4
	cutMinTailRunes  = 80
	cutHookMaxIndent = 1

	noteFullCommand = "cut dialog: judged the full hook command"
)

var (
	moreLinesRe  = regexp.MustCompile(`^\W*↑\s*\d+\s+more\s+lines?\b`)
	hookStartRe  = regexp.MustCompile(`(?i)^Hook\b`)
	hookHeadSqRe = regexp.MustCompile(`(?i)^hookpretooluse:[a-z0-9_]+requiresconfirmationforthis(?:command|tool)[:.]?`)
	hookCfgSqRe  = regexp.MustCompile(`(?:settings\.json|pluginhooks\.json|SKILL\.md)toupdatehooks$`)
	hookTagSqRe  = regexp.MustCompile(`\[[A-Za-z][A-Za-z0-9._-]*\]$`)
	hookCutSqRe  = regexp.MustCompile(`…\(\+\d+morelines?\)$`)
	cutDashRe    = regexp.MustCompile(`^[\s│]*[╭┌╔]?╌{8,}`)
)

type cutParts struct {
	//goperf:ignore GP001 the field groups follow the documented frame layout
	body   []string
	msg    string
	prefix bool
	hook   []string
	query  string

	// A dashed (╌) command frame: pre is the description drawn above it, cmd
	// the rows between the opening and the closing dash. dashes counts the
	// dashed rows above the hook row (one dash alone is the old unframed
	// layout); broken means a framed command has rows after its closing dash, so no ask may bind to it.
	dashes    int
	pre       []string
	cmd       []string
	broken    bool
	afterDash bool
	shallow   bool
}

func cutPartsOf(vis []string) (cutParts, bool) {
	if len(vis) < 3 {
		return cutParts{}, false
	}
	rows := vis[:len(vis)-1]
	h := -1
	for i := len(rows) - 1; i >= 0; i-- {
		if !hookStartRe.MatchString(trimBorder(rows[i])) {
			continue
		}
		if hookHeadSqRe.MatchString(SqueezeSpace(joinTrimmed(rows[i:]))) {
			h = i
			break
		}
	}
	if h < 0 || leadingSpace(rows[h]) > cutHookMaxIndent {
		return cutParts{}, false
	}
	p := cutParts{hook: rows[h:], query: trimBorder(vis[len(vis)-1])}
	hookIndent := leadingSpace(rows[h])
	first, last := -1, -1
	for i, r := range rows[:h] {
		if cutDashRe.MatchString(r) {
			if first < 0 {
				first = i
			}
			last = i
			p.dashes++
		}
	}
	for i, r := range rows[:h] {
		t := trimBorder(r)
		switch {
		case t == "", moreLinesRe.MatchString(t), toolHeaderRe.MatchString(r), shellHeaderRe.MatchString(t),
			solidBorderRe.MatchString(r), borderRe.MatchString(r):
			continue
		}
		p.body = append(p.body, t)
		switch {
		case first < 0:
			if ind := leadingSpace(r); ind >= 1 && ind <= hookIndent {
				p.shallow = true
			}
		case last == first:
			if i > first {
				p.afterDash = true
			}
		case i < first:
			p.pre = append(p.pre, t)
		case i < last:
			p.cmd = append(p.cmd, t)
		default:
			p.broken = true
		}
	}
	msg := SqueezeSpace(joinTrimmed(rows[h:]))
	msg = hookHeadSqRe.ReplaceAllString(msg, "")
	msg = hookCfgSqRe.ReplaceAllString(msg, "")
	msg = hookTagSqRe.ReplaceAllString(msg, "")
	if loc := hookCutSqRe.FindStringIndex(msg); loc != nil {
		p.prefix = true
		msg = msg[:loc[0]]
	}
	p.msg = msg
	return p, true
}

func joinTrimmed(rows []string) string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, trimBorder(r))
	}
	return strings.Join(out, "\n")
}

func (p cutParts) tailOf(a EgressAsk) bool {
	if p.broken || p.shallow {
		return false
	}
	if p.dashes >= 2 {
		return p.framedTailOf(a)
	}
	if len(p.body) < cutMinTailRows {
		return false
	}
	visible := SqueezeSpace(strings.Join(p.body, "\n"))
	if runeLen(visible) < cutMinTailRunes {
		return false
	}
	if strings.HasSuffix(SqueezeSpace(a.Command+"\n"+a.Description), visible) {
		return true
	}
	return p.dashes == 1 && !p.afterDash && strings.HasSuffix(SqueezeSpace(a.Command), visible)
}

// framedTailOf binds a dashed command frame: both rules are on screen, so the
// frame holds the whole command and its rows must equal the ask Command (a
// suffix would let an ask with a hidden head bind). The description row(s)
// above the frame end the ask Description (a wrapped description can lose its
// head above the pane).
func (p cutParts) framedTailOf(a EgressAsk) bool {
	if len(p.cmd) < cutMinTailRows {
		return false
	}
	cmd := SqueezeSpace(strings.Join(p.cmd, "\n"))
	if runeLen(cmd) < cutMinTailRunes || SqueezeSpace(a.Command) != cmd {
		return false
	}
	if len(p.pre) == 0 {
		return true
	}
	return strings.HasSuffix(SqueezeSpace(a.Description), SqueezeSpace(strings.Join(p.pre, "\n")))
}

func (e *Engine) cutFirstSeen(v terminal.AcceptView, sig string) time.Time {
	key := v.StateKey + "\x00" + sig
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.cutSeen[v.ID]; ok && s.key == key {
		return s.at
	}
	pkey, persist := seenPersistKey(v, sig)
	if persist {
		if p, ok := e.seenFile.cutGet(v.ID); ok && p.Key == pkey && !p.At.After(now) && !p.At.Before(v.Started) {
			e.cutSeen[v.ID] = seenEntry{key: key, at: p.At}
			return p.At
		}
	}
	e.cutSeen[v.ID] = seenEntry{key: key, at: now}
	if persist {
		e.seenFile.cutPut(seenCut{ID: v.ID, Key: pkey, Started: v.Started.UnixNano(), At: now}, now)
	}
	return now
}

func sessionIs(a EgressAsk, v terminal.AcceptView) bool {
	return v.ClaudeSessionID != "" && strings.EqualFold(strings.TrimSpace(a.SessionID), v.ClaudeSessionID)
}

type dlgSeenEntry struct {
	key   string
	floor time.Time
	last  time.Time
}

func (e *Engine) restoredFloorLocked(v terminal.AcceptView, sig string) (floor time.Time, same, found bool) {
	p, ok := e.seenFile.dlgGet(v.ID)
	if !ok {
		return time.Time{}, false, false
	}
	if pkey, _ := seenPersistKey(v, sig); p.Key != pkey {
		return e.born, false, true
	}
	if !p.Floor.IsZero() && p.Floor.Before(v.Started) {
		return e.born, true, true
	}
	return p.Floor, true, true
}

func (e *Engine) noteDialog(v terminal.AcceptView, d Decision) {
	if !d.Dialog {
		return
	}
	key := v.StateKey + "\x00" + d.Sig
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	ent, ok := e.dlgSeen[v.ID]
	if !ok {
		if floor, same, found := e.restoredFloorLocked(v, d.Sig); found {
			ent, ok = dlgSeenEntry{floor: floor, last: e.born}, true
			if same {
				ent.key = key
			}
		}
	}
	if !ok || ent.key != key {
		ent = dlgSeenEntry{key: key, floor: ent.last}
		if pkey, persist := seenPersistKey(v, d.Sig); persist {
			e.seenFile.dlgPut(seenDlg{ID: v.ID, Key: pkey, Started: v.Started.UnixNano(), Floor: ent.floor, Last: now}, now)
		}
	}
	ent.last = now
	e.dlgSeen[v.ID] = ent
}

func (e *Engine) dialogFloor(v terminal.AcceptView, sig string) time.Time {
	key := v.StateKey + "\x00" + sig
	e.mu.Lock()
	defer e.mu.Unlock()
	if ent, ok := e.dlgSeen[v.ID]; ok && ent.key == key {
		return ent.floor
	}
	return time.Time{}
}

func hookAskHistoryReaches(from time.Time, v terminal.AcceptView) bool {
	return from.IsZero() || (!v.Started.IsZero() && !from.After(v.Started.Truncate(time.Second)))
}

func hookAskSince(v terminal.AcceptView, early time.Time) time.Time {
	if v.Started.IsZero() {
		return time.Time{}
	}
	if v.Started.Before(early) {
		return v.Started
	}
	return early
}

func (e *Engine) matchHookAsk(v terminal.AcceptView, seen, floor time.Time, p cutParts, claimAt time.Time) (EgressAsk, bool) {
	if e.cfg.HookAskRead == nil {
		return EgressAsk{}, false
	}
	bind := askBinding{msg: p.msg, prefix: p.prefix, seen: seen}
	early := seen.Add(-cutAskLookback - time.Second)
	upper := seen.Add(askBindAfter)
	lateSame := upper
	if claimAt.After(upper) {
		lateSame = claimAt.Add(time.Second)
	}
	afterFloor := func(at time.Time) bool { return floor.IsZero() || at.After(floor.Truncate(time.Second)) }
	timeOK := func(at time.Time) bool { return !at.Before(seen.Add(-cutAskLookback)) && !at.After(upper) }
	asks, from, ok := e.cfg.HookAskRead(hookAskSince(v, early), early, lateSame, func(m string) bool { return m == "" || bind.messageOK(m) })
	if !ok || !hookAskHistoryReaches(from, v) {
		return EgressAsk{}, false
	}
	var hit EgressAsk
	var others []EgressAsk
	rivals, proven := 0, 0
	for _, a := range asks {
		if a.ID == "" || a.Tool != "Bash" || e.askConsumed(a.ID) {
			continue
		}
		same := sessionIs(a, v)
		if a.At.After(upper) && !((same || a.SessionID == "") && !a.At.After(lateSame)) {
			continue
		}
		if a.SessionID != "" && !same {
			if bind.messageOK(a.Message) && p.tailOf(a) {
				others = append(others, a)
			}
			continue
		}
		if (!afterFloor(a.At) || a.At.Before(early)) && unrelatedAsk(bind, p, a) {
			continue
		}
		rivals++
		if same && afterFloor(a.At) && timeOK(a.At) && bind.messageOK(a.Message) && p.tailOf(a) {
			hit = a
			proven++
		}
	}
	for _, o := range others {
		if o.Command != hit.Command || o.Description != hit.Description {
			rivals++
		}
	}
	return hit, rivals == 1 && proven == 1
}

func unrelatedAsk(bind askBinding, p cutParts, a EgressAsk) bool {
	if a.Message != "" && !bind.messageOK(a.Message) {
		return true
	}
	if strings.TrimSpace(a.Command) == "" || rescueHidden(a.Command) || rescueHidden(a.Description) ||
		judgeCannotSee(a.Command) || judgeCannotSee(a.Description) {
		return false
	}
	return !bind.messageOK(a.Message) || !p.tailOf(a)
}

func judgeCannotSee(s string) bool {
	return strings.Contains(s, secretmask.Redacted) || secretmask.Mask(s) != s
}

func rescueHidden(s string) bool { return hiddenByte(strings.ReplaceAll(s, "\t", " ")) }

func fullDialogText(a EgressAsk, p cutParts) (string, bool) {
	rows := []string{"Bash command", ""}
	rows = append(rows, strings.Split(strings.TrimRight(a.Command, "\n"), "\n")...)
	if d := strings.TrimSpace(a.Description); d != "" {
		rows = append(rows, d)
	}
	rows = append(rows, "")
	for _, r := range p.hook {
		if t := trimBorder(r); t != "" {
			rows = append(rows, t)
		}
	}
	rows = append(rows, "", p.query)
	text := strings.Join(rows, "\n")
	return text, len(text) <= maxFullJudgeText
}

func (e *Engine) rescueCut(v terminal.AcceptView, out Decision, horizon time.Time) Decision {
	if e.cfg.HookAskRead == nil || out.Skip != SkipDialogCut || out.cutPre == nil || out.AskPath != AskPathHookRow {
		return out
	}
	p, ok := cutPartsOf(out.vis)
	if !ok {
		return out
	}
	seen := e.cutFirstSeen(v, out.Sig)
	ask, ok := e.matchHookAsk(v, seen, e.dialogFloor(v, out.Sig), p, horizon)
	if !ok || strings.TrimSpace(ask.Command) == "" || rescueHidden(ask.Command) || rescueHidden(ask.Description) ||
		judgeCannotSee(ask.Command) || judgeCannotSee(ask.Description) {
		return out
	}
	text, ok := fullDialogText(ask, p)
	if !ok {
		return out
	}
	d := *out.cutPre
	d.AskPath, d.AskMarker = out.AskPath, out.AskMarker
	d.Cols, d.SessionCwd, d.SessionRepoRoot = out.Cols, out.SessionCwd, out.SessionRepoRoot
	d.cutPre, d.vis = nil, out.vis
	if hit := deniedText(strings.Split(text, "\n")); hit != "" {
		d.Kind, d.Keys, d.Skip, d.Excerpt = KindSkip, "", SkipPowerDeny, truncate(hit, maxExcerpt)
		return d
	}
	if name, hard := riskyScan(text, riskyBash); name != "" {
		d.Risky, d.RiskyPattern = true, name
		if hard {
			d.Kind, d.Keys, d.Skip = KindSkip, "", SkipRisky
			return d
		}
	}
	d.Text, d.EventText, d.Truncated, d.Framed = text, text, false, true
	d.rescued, d.hookAsk = true, &ask
	return d
}

func (w *acceptWork) claimCutAsk(d Decision) bool {
	if d.hookAsk != nil && w.e.cutStillMatches(w.v, d) && w.e.claimAsk(*d.hookAsk) {
		return true
	}
	w.e.skip(w.ctx, w.v, skipInfo{reason: SkipDialogCut, detail: d.cutWhy, label: d.Label, excerpt: d.Excerpt, retry: memoTTL,
		path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
	return false
}

func (e *Engine) cutStillMatches(v terminal.AcceptView, d Decision) bool {
	p, ok := cutPartsOf(d.vis)
	if !ok {
		return false
	}
	seen := e.cutFirstSeen(v, d.Sig)
	ask, ok := e.matchHookAsk(v, seen, e.dialogFloor(v, d.Sig), p, e.cfg.Now())
	return ok && ask.ID == d.hookAsk.ID
}
