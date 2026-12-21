package chatbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	maxTranscriptRead = 8 << 20
	maxOutputBuf      = 256 << 10
	maxOutputLines    = 30
	maxOutputRunes    = 3500
	redactWindowLines = 200

	maxResultLines  = 15
	maxResultRunes  = 1500
	maxSummaryRunes = 300

	relayCols = 120
	relayRows = 40
)

func (r *Router) baseContext(ctx context.Context) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.baseCtx != nil {
		return r.baseCtx
	}
	return ctx
}

func (r *Router) startRelay(ctx context.Context, b Binding) {
	if r.logOwned(b) || r.adoptPending(b) {
		return
	}
	base := r.baseContext(ctx)
	r.mu.Lock()
	if _, ok := r.relays[b.SessionID]; ok {
		r.mu.Unlock()
		return
	}
	cctx, cancel := context.WithCancel(base)
	r.relays[b.SessionID] = cancel
	r.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			r.mu.Lock()
			delete(r.relays, b.SessionID)
			r.mu.Unlock()
		}()
		r.relay(cctx, b)
	}()
}

func (r *Router) cancelRelay(sessionID string) {
	r.mu.Lock()
	cancel := r.relays[sessionID]
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Router) endBinding(sessionID, reason string, notify bool) {
	b, changed, err := r.store.markEnded(sessionID)
	if err != nil {
		r.pub(Event{Kind: EvError, SessionID: sessionID, Text: "persist: " + err.Error()})
	}
	if !changed {
		return
	}
	r.mu.Lock()
	r.dropPromptLocked(sessionID)
	r.mu.Unlock()
	r.pub(Event{Kind: EvSessionExit, Provider: b.Provider, ChannelID: b.ChannelID, ThreadID: b.ThreadID,
		SessionID: sessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, State: reason, Text: "session " + reason})
	if t := r.transport(b.Provider); notify && !b.Mirror && t != nil {
		r.post(context.Background(), t, b.ChannelID, b.ThreadID, markWarn+"session ended", false, b)
	}
}

func (r *Router) notify(ctx context.Context, b Binding, text string) {
	r.pub(Event{Kind: EvError, Provider: b.Provider, ChannelID: b.ChannelID, ThreadID: b.ThreadID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: text})
	if t := r.transport(b.Provider); t != nil {
		r.post(ctx, t, b.ChannelID, b.ThreadID, markWarn+text, false, b)
	}
}

func (r *Router) relay(ctx context.Context, b Binding) {
	path, ok := r.waitTranscript(ctx, b.SessionID)
	if ctx.Err() != nil {
		return
	}
	if ok {
		r.tailTranscript(ctx, b, path)
	} else {
		if b.Agent == "claude" && b.Origin != OriginMirror {
			r.notify(ctx, b, "transcript not found for this session; showing terminal output instead. Use !screen for the current screen.")
		}
		r.tailOutput(ctx, b)
	}
	if ctx.Err() == nil && !r.logOwned(b) {
		r.endBinding(b.SessionID, "exited", true)
	}
}

func (r *Router) waitTranscript(ctx context.Context, sessionID string) (string, bool) {
	deadline := r.now().Add(r.transcriptWait)
	for {
		if p, ok := r.sp.TranscriptPath(sessionID); ok {
			return p, true
		}
		if !r.now().Before(deadline) || r.sleep(ctx, r.pollEvery) != nil {
			return "", false
		}
	}
}

func (r *Router) emit(ctx context.Context, b Binding, text string, code bool) {
	text = redactRelayed(r.bus, text)
	t := r.transport(b.Provider)
	r.pub(Event{Kind: EvSessionOutput, Provider: b.Provider, ChannelID: b.ChannelID, ThreadID: b.ThreadID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: text})
	if t != nil {
		r.post(ctx, t, b.ChannelID, b.ThreadID, text, code, b)
	}
}

type segment struct {
	text string
	code bool
}

func transcriptSegments(line []byte) []segment {
	var l transcriptLine
	if json.Unmarshal(line, &l) != nil || l.IsSidechain {
		return nil
	}
	switch l.Type {
	case "assistant":
		return assistantSegments(&l)
	case "user":
		return userSegments(&l)
	case "system":
		return systemSegments(&l)
	}
	return nil
}

type transcriptLine struct {
	Type        string `json:"type"`
	Subtype     string `json:"subtype"`
	Level       string `json:"level"`
	Content     string `json:"content"`
	DurationMs  int64  `json:"durationMs"`
	IsSidechain bool   `json:"isSidechain"`
	IsAPIError  bool   `json:"isApiErrorMessage"`
	Message     struct {
		Content    json.RawMessage `json:"content"`
		Model      string          `json:"model"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type segmentBuf []segment

func (o *segmentBuf) add(s segment) {
	if strings.TrimSpace(s.text) == "" {
		return
	}
	if n := len(*o); n > 0 && !s.code && !(*o)[n-1].code {
		(*o)[n-1].text += "\n" + s.text
		return
	}
	*o = append(*o, s)
}

type assistantItem struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func assistantItems(l *transcriptLine) (items []assistantItem, ok bool) {
	var s string
	if json.Unmarshal(l.Message.Content, &s) == nil {
		return []assistantItem{{Type: "text", Text: s}}, true
	}
	if json.Unmarshal(l.Message.Content, &items) != nil {
		return nil, false
	}
	return items, true
}

func assistantSegments(l *transcriptLine) []segment {
	prefix := ""
	if l.IsAPIError {
		prefix = "[error] "
	}
	items, ok := assistantItems(l)
	if !ok {
		return nil
	}
	var out segmentBuf
	for _, it := range items {
		out.addAssistantItem(prefix, it)
	}
	return out
}

func (o *segmentBuf) addAssistantItem(prefix string, it assistantItem) {
	switch it.Type {
	case "text":
		if strings.TrimSpace(it.Text) != "" {
			o.add(segment{text: prefix + it.Text})
		}
	case "tool_use":
		o.add(segment{text: toolCallLine(it.Name, it.Input)})
	}
}

type userItem struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

func userSegments(l *transcriptLine) []segment {
	var items []userItem
	if json.Unmarshal(l.Message.Content, &items) != nil {
		return nil
	}
	var out segmentBuf
	for _, it := range items {
		if it.Type == "tool_result" {
			out.addToolResult(it)
		}
	}
	return out
}

func (o *segmentBuf) addToolResult(it userItem) {
	body := truncateBlock(agentthreads.Redact(toolResultText(it.Content)), maxResultLines, maxResultRunes)
	if it.IsError {
		o.add(segment{text: "[tool error]"})
	}
	o.add(segment{text: body, code: true})
}

func systemSegments(l *transcriptLine) []segment {
	var out segmentBuf
	switch {
	case l.Subtype == "turn_duration":
		d := (time.Duration(l.DurationMs) * time.Millisecond).Round(time.Second)
		out.add(segment{text: fmt.Sprintf("[turn finished in %s]", d)})
	case l.Subtype == "compact_boundary":
		out.add(segment{text: "[context compacted]"})
	case l.Level == "error" && l.Content != "":
		out.add(segment{text: "[error] " + truncateBlock(agentthreads.Redact(l.Content), 5, maxSummaryRunes)})
	}
	return out
}

var toolSummaryKeys = []string{"command", "file_path", "notebook_path", "path", "pattern", "url", "query", "description", "prompt"}

func toolCallLine(name string, input json.RawMessage) string {
	if name == "" {
		name = "tool"
	}
	var m map[string]any
	summary := ""
	if json.Unmarshal(input, &m) == nil {
		for _, k := range toolSummaryKeys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				summary = s
				break
			}
		}
	}
	if summary == "" && len(input) > 2 {
		summary = string(input)
	}
	summary = strings.Join(strings.Fields(agentthreads.Redact(summary)), " ")
	if r := []rune(summary); len(r) > maxSummaryRunes {
		summary = string(r[:maxSummaryRunes]) + "…"
	}
	if summary == "" {
		return "[" + name + "]"
	}
	return "[" + name + "] " + summary
}

func toolResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var items []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var parts []string
	for _, it := range items {
		if it.Type == "text" {
			parts = append(parts, it.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func readNewLines(path string, off int64) ([][]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, off, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, off, err
	}
	if st.Size() < off {
		off = 0
	}
	n := st.Size() - off
	if n == 0 {
		return nil, off, nil
	}
	if n > maxTranscriptRead {
		n = maxTranscriptRead
	}
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, off, err
	}
	buf = buf[:got]
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		if int64(got) >= maxTranscriptRead {
			return nil, off + int64(got), nil
		}
		return nil, off, nil
	}
	return bytes.Split(buf[:end], []byte("\n")), off + int64(end) + 1, nil
}

func startOffset(path string, b Binding) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if b.Offset > 0 {
		if b.Offset > st.Size() {
			return 0
		}
		return b.Offset
	}
	if st.ModTime().Add(100 * time.Millisecond).Before(b.CreatedAt) {
		return st.Size()
	}
	return 0
}

func (r *Router) markInput(sessionID string) {
	r.mu.Lock()
	if _, ok := r.inputAt[sessionID]; !ok {
		r.inputAt[sessionID] = r.now()
	}
	r.mu.Unlock()
}

func (r *Router) firstInput(sessionID string) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inputAt[sessionID]
}

type transcriptTail struct {
	off        int64
	started    bool
	warned     bool
	quietSince time.Time
}

func (r *Router) tailTranscript(ctx context.Context, b Binding, path string) {
	st := &transcriptTail{quietSince: r.now()}
	for {
		if r.logOwned(b) {
			return
		}
		alive := r.sp.Alive(b.SessionID)
		if !st.started {
			r.awaitTranscript(ctx, b, path, st)
		}
		if st.started {
			r.pumpTranscript(ctx, b, path, st)
		}
		if alive {
			r.watchPrompt(ctx, b, r.now().Sub(st.quietSince))
		}
		if !alive || r.sleep(ctx, r.pollEvery) != nil {
			return
		}
	}
}

func (r *Router) awaitTranscript(ctx context.Context, b Binding, path string, st *transcriptTail) {
	if _, err := os.Stat(path); err == nil {
		st.off, st.started = startOffset(path, b), true
		return
	}
	at := r.firstInput(b.SessionID)
	if st.warned || at.IsZero() || r.now().Sub(at) <= r.transcriptMissing {
		return
	}
	st.warned = true
	log.Printf("[chatbridge] session %s: transcript %s not found after input", b.SessionID, path)
	r.notify(ctx, b, "no transcript yet at "+filepath.Base(path)+" although input was sent. The agent may not have taken the message. Use !screen to see the terminal.")
}

func (r *Router) pumpTranscript(ctx context.Context, b Binding, path string, st *transcriptTail) {
	lines, next, err := readNewLines(path, st.off)
	if err != nil {
		return
	}
	segs := joinSegments(lines)
	if next != st.off {
		st.quietSince = r.now()
		st.off = next
		_ = r.store.update(b.SessionID, func(x *Binding) { x.Offset = next })
	}
	for _, sg := range segs {
		r.emit(ctx, b, sg.text, sg.code)
	}
}

func joinSegments(lines [][]byte) []segment {
	var segs []segment
	for _, ln := range lines {
		for _, sg := range transcriptSegments(ln) {
			segs = appendSegment(segs, sg)
		}
	}
	return segs
}

func appendSegment(segs []segment, sg segment) []segment {
	if n := len(segs); n > 0 && !sg.code && !segs[n-1].code {
		segs[n-1].text += "\n\n" + sg.text
		return segs
	}
	return append(segs, sg)
}

func (r *Router) tailOutput(ctx context.Context, b Binding) {
	ch, cancel, err := r.sp.Subscribe(b.SessionID)
	if err != nil {
		r.notify(ctx, b, "could not watch the session output: "+r.reason(err))
		return
	}
	defer cancel()
	o := &outputTail{r: r, ctx: ctx, b: b, lastData: r.now()}
	o.idle = time.NewTimer(r.outputIdle)
	defer o.idle.Stop()
	poll := time.NewTicker(r.pollEvery)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case data, ok := <-ch:
			if !ok {
				o.flush(true)
				return
			}
			o.onData(data)
		case <-o.idle.C:
			o.idle.Reset(max(r.outputIdle, o.flush(false)))
		case <-poll.C:
			if o.onPoll() {
				return
			}
		}
	}
}

type outputTail struct {
	r        *Router
	ctx      context.Context
	b        Binding
	buf      []byte
	last     string
	lastPost time.Time
	lastData time.Time
	idle     *time.Timer
}

func redactKeyBlocks(screen string) string {
	if !strings.Contains(screen, "-----BEGIN ") {
		return screen
	}
	return agentthreads.RedactKeyBlocks(screen)
}

func redactScreen(bus *EventBus, screen string) string {
	rows := strings.Split(redactKeyBlocks(screen), "\n")
	return bus.Redact(strings.Join(maskSecrets(bus, rows), "\n"))
}

func (o *outputTail) flush(final bool) time.Duration {
	if o.b.Origin == OriginMirror && !final && len(o.buf) > 0 {
		if w := o.r.cfg.mirrorMinPost() - o.r.now().Sub(o.lastPost); w > 0 && !o.lastPost.IsZero() {
			return w
		}
	}
	win := lastLines(RenderScreen(string(o.buf), relayCols, relayRows, 0), redactWindowLines)
	txt := tailRunes(lastLines(redactScreen(o.r.bus, win), maxOutputLines), maxOutputRunes)
	o.buf = o.buf[:0]
	if txt != "" && txt != o.last {
		o.last, o.lastPost = txt, o.r.now()
		o.r.emit(o.ctx, o.b, txt, true)
	}
	return 0
}

func (o *outputTail) onData(data []byte) {
	o.lastData = o.r.now()
	if o.buf = append(o.buf, data...); len(o.buf) > maxOutputBuf {
		o.buf = o.buf[len(o.buf)-maxOutputBuf:]
	}
	if !o.idle.Stop() {
		select {
		case <-o.idle.C:
		default:
		}
	}
	o.idle.Reset(o.r.outputIdle)
}

func (o *outputTail) onPoll() bool {
	if !o.r.sp.Alive(o.b.SessionID) {
		o.flush(true)
		return true
	}
	if o.r.logOwned(o.b) {
		return true
	}
	o.r.watchPrompt(o.ctx, o.b, o.r.now().Sub(o.lastData))
	return false
}
