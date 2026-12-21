package agentthreads

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"
)

const (
	turnIdleFlush    = 20 * time.Second
	turnPromptChars  = 300
	turnPromptLines  = 6
	turnReplyChars   = 1700
	turnToolLineMax  = 200
	turnMargin       = 40
	turnLineMax      = 1 << 20
	turnCursorPrefix = "turns:"
	replyCutMarker   = "… (reply cut — !screen for the live screen)"
	interruptMark    = "[Request interrupted by user"
	freshMaxPosts    = 5
)

type TurnPost struct {
	Text   string
	Cursor Cursor
}

type TurnEnd struct {
	Posts  []TurnPost
	Turns  int
	Last   string
	Cursor *Cursor
}

type TurnDelta struct {
	Posts        []TurnPost
	State        string
	Stats        Stats
	StatsChanged bool
}

type toolCount struct {
	Name string
	N    int
}

type turnAcc struct {
	prompt      string
	reply       string
	tools       []toolCount
	resetReply  bool
	pendingTool bool
}

func (a *turnAcc) empty() bool { return a.prompt == "" && a.reply == "" && len(a.tools) == 0 }

func (a *turnAcc) addText(s string) {
	if a.resetReply {
		a.reply, a.resetReply = "", false
	}
	if a.reply != "" {
		a.reply += "\n\n"
	}
	a.reply += strings.TrimSpace(s)
}

func (a *turnAcc) addTool(name string) {
	a.resetReply = true
	for i := range a.tools {
		if a.tools[i].Name == name {
			a.tools[i].N++
			return
		}
	}
	a.tools = append(a.tools, toolCount{Name: name, N: 1})
}

type turnRec struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	Message     struct {
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

type turnBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

type turnTracker struct {
	acc       turnAcc
	sent      Stats
	out       []TurnPost
	grew      time.Time
	sessionID string
	path      string
	cmd       string
	state     string
	off       int64
	turn      int
	tools     int
	postFrom  int
	open      bool
	scanning  bool
}

func (k *turnTracker) feed(rec turnRec) {
	if rec.IsSidechain {
		return
	}
	switch rec.Type {
	case "user":
		k.feedUser(rec)
	case "assistant":
		k.feedAssistant(rec)
	}
}

func (k *turnTracker) feedUser(rec turnRec) {
	txt := contentText(rec.Message.Content)
	switch {
	case strings.HasPrefix(txt, interruptMark):
		k.acc.pendingTool = false
		k.finish()
	case isCommandNote(txt):
		k.acc.pendingTool = false
		k.cmd = commandText(txt)
	case rec.IsMeta || txt == "" || strings.HasPrefix(txt, "<local-command-"):
		k.acc.pendingTool = false
	default:
		k.finish()
		k.cmd = ""
		k.turn++
		k.acc = turnAcc{prompt: txt}
		k.open = true
	}
}

func isCommandNote(txt string) bool {
	return strings.HasPrefix(txt, "<command-name>") || strings.HasPrefix(txt, "<command-message>")
}

func commandText(note string) string {
	name := tagText(note, "command-name")
	if name == "" {
		return ""
	}
	return strings.TrimSpace(name + " " + tagText(note, "command-args"))
}

func tagText(s, tag string) string {
	_, rest, ok := strings.Cut(s, "<"+tag+">")
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, "</"+tag+">")
	return strings.TrimSpace(v)
}

func (k *turnTracker) beginAssistant() {
	if !k.open && k.cmd != "" {
		k.turn++
		k.acc = turnAcc{prompt: k.cmd}
	}
	k.cmd = ""
	k.open = true
}

func (k *turnTracker) feedAssistant(rec turnRec) {
	k.beginAssistant()
	var blocks []turnBlock
	if json.Unmarshal(rec.Message.Content, &blocks) != nil {
		blocks = []turnBlock{{Type: "text", Text: contentText(rec.Message.Content)}}
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				k.acc.addText(b.Text)
				k.acc.pendingTool = false
			}
		case "tool_use":
			k.acc.addTool(b.Name)
			k.acc.pendingTool = true
			k.tools++
		}
	}
	if rec.Message.StopReason == "end_turn" {
		k.finish()
	}
}

func (k *turnTracker) finish() {
	if !k.open {
		return
	}
	a := k.acc
	k.open, k.acc = false, turnAcc{}
	if a.empty() || (k.scanning && k.turn <= k.postFrom) {
		return
	}
	k.out = append(k.out, TurnPost{
		Text:   composeTurn(a),
		Cursor: Cursor{Name: turnCursorPrefix + k.sessionID, Value: int64(k.turn + 1)},
	})
}

func (k *turnTracker) idle(now time.Time) {
	if k.open && k.acc.reply != "" && !k.acc.resetReply && !k.acc.pendingTool && now.Sub(k.grew) >= turnIdleFlush {
		k.finish()
	}
}

func (k *turnTracker) read(now time.Time) {
	f, err := os.Open(k.path)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == k.off {
		return
	}
	if st.Size() < k.off {
		k.off = 0
	}
	if _, err := f.Seek(k.off, io.SeekStart); err != nil {
		return
	}
	n := scanLines(f, func(line []byte) {
		var rec turnRec
		if json.Unmarshal(line, &rec) == nil {
			k.feed(rec)
		}
	})
	if n > 0 {
		k.off += n
		k.grew = now
		if k.scanning {
			k.grew = st.ModTime()
		}
	}
}

func scanLines(r io.Reader, fn func(line []byte)) int64 {
	rd := bufio.NewReaderSize(r, turnLineMax)
	var done, part int64
	skip := false
	for {
		line, err := rd.ReadSlice('\n')
		part += int64(len(line))
		switch {
		case err == nil:
			if !skip {
				fn(line)
			}
			done, part, skip = done+part, 0, false
		case errors.Is(err, bufio.ErrBufferFull):
			skip = true
		default:
			return done
		}
	}
}

func (k *turnTracker) stateChange() string {
	if k.off == 0 {
		return ""
	}
	want := StateWaiting
	if k.open {
		want = StateActive
	}
	if want == k.state {
		return ""
	}
	k.state = want
	return want
}

func (k *turnTracker) statsChange() (Stats, bool) {
	st := Stats{Turn: k.turn, Tools: k.tools, Last: k.grew}
	if k.off == 0 {
		return st, false
	}
	sameMinute := st.Last.Truncate(time.Minute).Equal(k.sent.Last.Truncate(time.Minute))
	if st.Turn == k.sent.Turn && sameMinute && (k.open || st.Tools == k.sent.Tools) {
		return st, false
	}
	k.sent = st
	return st, true
}

type TurnLog struct {
	FS    ClaudeFS
	Store *Store

	trackers map[string]*turnTracker
	fresh    map[string]bool
}

func (l *TurnLog) Fresh(termID string) {
	if l.fresh == nil {
		l.fresh = map[string]bool{}
	}
	l.fresh[termID] = true
}

func (l *TurnLog) Advance(termID, agentSessionID string, now time.Time) TurnDelta {
	k, retired := l.tracker(termID, agentSessionID, now)
	if k == nil {
		return TurnDelta{}
	}
	k.read(now)
	k.idle(now)
	d := TurnDelta{Posts: append(retired, k.out...), State: k.stateChange()}
	k.out = nil
	d.Stats, d.StatsChanged = k.statsChange()
	return d
}

func (l *TurnLog) tracker(termID, agentSessionID string, now time.Time) (*turnTracker, []TurnPost) {
	old := l.trackers[termID]
	if old != nil && old.sessionID == agentSessionID {
		return old, nil
	}
	path := l.FS.transcriptPath(agentSessionID)
	if path == "" {
		if old == nil {
			l.Fresh(termID)
		}
		return nil, nil
	}
	var retired []TurnPost
	if old != nil {
		retired = old.retire(now)
	}
	if l.trackers == nil {
		l.trackers = map[string]*turnTracker{}
	}
	k := l.firstRead(termID, agentSessionID, path, now)
	return k, retired
}

func (l *TurnLog) firstRead(termID, agentSessionID, path string, now time.Time) *turnTracker {
	fresh := l.fresh[termID]
	delete(l.fresh, termID)
	k := &turnTracker{sessionID: agentSessionID, path: path, scanning: true, postFrom: math.MaxInt}
	name := turnCursorPrefix + agentSessionID
	saved := int(l.cursor(name))
	switch {
	case saved > 0:
		k.postFrom = saved - 1
	case fresh:
		k.postFrom = 0
	}
	l.trackers[termID] = k
	k.read(now)
	k.idle(now)
	k.scanning = false
	if saved == 0 && fresh {
		l.setCursor(name, 1)
		if n := len(k.out); n > freshMaxPosts {
			k.out = k.out[n-freshMaxPosts:]
		}
	} else if saved == 0 {
		l.setCursor(name, k.finished()+1)
	}
	return k
}

func (k *turnTracker) retire(now time.Time) []TurnPost {
	k.out = nil
	k.read(now)
	k.finish()
	posts := k.out
	k.out = nil
	return append(posts, TurnPost{Cursor: Cursor{Name: turnCursorPrefix + k.sessionID, Value: -1}})
}

func (k *turnTracker) finished() int {
	if k.open {
		return k.turn - 1
	}
	return k.turn
}

func (l *TurnLog) cursor(name string) int64 {
	if l.Store == nil {
		return 0
	}
	return l.Store.Cursor(name)
}

func (l *TurnLog) setCursor(name string, v int) {
	if l.Store != nil {
		_ = l.Store.SetCursor(name, int64(v))
	}
}

func (l *TurnLog) End(termID string, now time.Time) TurnEnd {
	delete(l.fresh, termID)
	k := l.trackers[termID]
	if k == nil {
		return TurnEnd{Last: "unknown"}
	}
	delete(l.trackers, termID)
	k.out = nil
	k.read(now)
	last := "waiting for input"
	if k.open {
		last = "working"
	}
	k.finish()
	return TurnEnd{Posts: k.out, Turns: k.turn, Last: last, Cursor: &Cursor{Name: turnCursorPrefix + k.sessionID, Value: -1}}
}

func composeTurn(a turnAcc) string {
	head, tail := promptQuote(a.prompt), toolLine(a.tools)
	room := maxMessage - turnMargin - runeLen(head) - runeLen(tail) - runeLen(replyCutMarker)
	body := cutReply(strings.TrimSpace(Redact(StripEscapes(a.reply))), max(0, min(turnReplyChars, room)))
	var parts []string
	for _, p := range []string{head, body, tail} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return Truncate(strings.Join(parts, "\n"), maxMessage)
}

func promptQuote(prompt string) string {
	p := strings.TrimSpace(Truncate(Redact(strings.TrimSpace(StripEscapes(prompt))), turnPromptChars))
	if p == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(p, "\r", ""), "\n")
	if len(lines) > turnPromptLines {
		lines = lines[:turnPromptLines]
	}
	for i, l := range lines {
		lines[i] = "> " + l
	}
	lines[0] = "> **you:** " + strings.TrimPrefix(lines[0], "> ")
	return strings.Join(lines, "\n")
}

func toolLine(tools []toolCount) string {
	if len(tools) == 0 {
		return ""
	}
	parts := make([]string, len(tools))
	for i, t := range tools {
		parts[i] = fmt.Sprintf("%s ×%d", escapeMarkdown(t.Name), t.N)
	}
	return Truncate("🔧 "+strings.Join(parts, " · "), turnToolLineMax)
}

var markdownEscaper = strings.NewReplacer(`\`, `\\`, "_", `\_`, "*", `\*`, "`", "'", "~", `\~`, "|", `\|`)

func escapeMarkdown(s string) string { return markdownEscaper.Replace(s) }

var ansiRe = lazyRe(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\-_]`)

func StripEscapes(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiRe().ReplaceAllString(s, "")
}

func cutReply(s string, n int) string { return cutFenced(s, n, replyCutMarker) }

func cutFenced(s string, n int, marker string) string {
	if runeLen(s) <= n {
		return s
	}
	cut := string([]rune(s)[:n])
	if strings.Count(cut, "```")%2 == 1 {
		cut += "\n```"
	}
	return cut + "\n" + marker
}

func durationText(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func endSummary(d time.Duration, turns int, last string) string {
	return fmt.Sprintf("⏹ ended · %s · %d turns · last: %s", durationText(d), turns, last)
}
