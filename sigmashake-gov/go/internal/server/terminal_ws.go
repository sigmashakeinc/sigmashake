package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

func (r *Router) handleTerminalWS(w http.ResponseWriter, req *http.Request) {
	arrived := time.Now()
	sess, sessionID, ok := r.terminalWSLookup(w, req)
	if !ok {
		return
	}

	ws, err := acceptWebSocket(w, req)
	if err != nil {
		rejectTerminalWS(req, "not_upgrade", sessionID, http.StatusBadRequest)
		http.Error(w, "expected a WebSocket upgrade", http.StatusBadRequest)
		return
	}
	closing := r.termWS.add(ws)
	defer r.endTerminalWS(ws)
	if closing {
		code, reason := r.termWS.closeFrame()
		rejectTerminalWS(req, "closing_"+strings.ReplaceAll(reason, " ", "_"), sessionID, http.StatusSwitchingProtocols)
		_ = ws.sendClose(code, reason)
		return
	}

	if !terminalWSEnsureLive(req, ws, sess, sessionID) {
		return
	}

	done := make(chan struct{})
	replayCap, rq, touch, readOnly := terminalAttachParams(req)
	info, ok := sess.AttachResume(done, replayCap, touch, rq)
	if !ok {
		rejectTerminalWS(req, "session_killed", sessionID, http.StatusSwitchingProtocols)
		_ = ws.writeText(termControlJSON("error", "session was killed"))
		return
	}
	log.Print(terminalAttachLogLine(sessionID, rq, info, attachTagsOf(req.URL.Query())))
	if !sendTerminalReplay(ws, sess, info) {
		close(done)
		return
	}
	r.terminalWSNoteAttach(ws, req, sessionID, arrived, readOnly)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		pumpTerminalOutput(ws, done, info)
	}()

	grantGone := watchRemoteGrant(ws, req, done)
	liveGone := watchLiveWS(ws, req, done)

	readTerminalFrames(ws, sess, readOnly, terminalInputOrigin(req))

	close(done)
	<-writerDone
	if grantGone != nil {
		<-grantGone
	}
	if liveGone != nil {
		<-liveGone
	}
}

func (r *Router) terminalWSLookup(w http.ResponseWriter, req *http.Request) (*terminal.Session, string, bool) {
	if !terminalWSPeerAllowed(req) {
		rejectTerminalWS(req, "peer_not_loopback", req.URL.Query().Get("id"), http.StatusForbidden)
		http.Error(w, "loopback only", http.StatusForbidden)
		return nil, "", false
	}

	sessionID := req.URL.Query().Get("id")
	if sessionID == "" {
		rejectTerminalWS(req, "missing_id", "", http.StatusBadRequest)
		http.Error(w, "missing ?id= query parameter", http.StatusBadRequest)
		return nil, "", false
	}

	sess := r.termHub.Get(sessionID)
	if sess == nil {
		rejectTerminalWS(req, "session_missing", sessionID, http.StatusNotFound)
		http.Error(w, "session not found", http.StatusNotFound)
		return nil, "", false
	}
	return sess, sessionID, true
}

func terminalWSEnsureLive(req *http.Request, ws *wsServerConn, sess *terminal.Session, sessionID string) bool {
	err := sess.EnsureLiveFrom("GET /api/terminal/connect")
	if err == nil {
		return true
	}
	if isTermCapError(err) {
		rejectTerminalWS(req, "cap", sessionID, http.StatusSwitchingProtocols)
		_ = ws.writeText(termControlJSON("error", termSpawnFailedPrefix+errCodeTermMaxLiveSessions+": "+err.Error()))
		return false
	}
	rejectTerminalWS(req, "spawn_failed", sessionID, http.StatusSwitchingProtocols)
	_ = ws.writeText(termControlJSON("error", termSpawnFailedPrefix+err.Error()))
	return false
}

func (r *Router) terminalWSNoteAttach(ws *wsServerConn, req *http.Request, sessionID string, arrived time.Time, readOnly bool) {
	if !readOnly {
		r.termWS.markWritable(ws, sessionID)
	}
	if !readOnly && r.reattach != nil {
		q := req.URL.Query()
		accepted, _ := connAcceptTime(req.Context())
		r.reattach.noteAttachAtVisAccept(sessionID, arrived, accepted, parseAttachTier(q.Get("tier")), parseAttachVis(q.Get("vis")))
	}
}

func (r *Router) endTerminalWS(ws *wsServerConn) {
	if !ws.peerClosed.Load() {
		if err := ws.sendClose(wsCloseNormal, ""); err != nil {
			ws.close()
			r.termWS.remove(ws)
			return
		}
	}
	if !ws.replyWaited.Load() {
		ws.awaitCloseReply(terminalWSRestartWait.Get())
	}
	if ws.parkForHandoff() {
		return
	}
	if ws.takeSkippedReplyWait() {
		ws.awaitCloseReply(terminalWSRestartWait.Get())
	}
	ws.close()
	r.termWS.remove(ws)
}

func terminalAttachLogLine(sessionID string, rq *terminal.Resume, info terminal.AttachInfo, tags attachTags) string {
	id := sessionID
	if len(id) > 8 {
		id = id[:8]
	}
	since := "none"
	switch {
	case rq == nil:
		since = "legacy"
	case rq.Has:
		since = strconv.FormatUint(rq.Since, 10)
	}
	return fmt.Sprintf("[terminal/attach] session=%s mode=%s since=%s ring_start=%d ring_end=%d from=%d epoch_match=%t replay_bytes=%d%s",
		id, info.Mode, since, info.RingStart, info.End, info.From, info.EpochMatch, len(info.Replay), tags.logFields())
}

func readTerminalFrames(ws *wsServerConn, sess *terminal.Session, readOnly bool, origin string) {
	events := newRenderEventSink(sess.ID, log.Printf, time.Now)
	defer events.flush()
	for {
		msg, err := ws.readMessage()
		if err != nil {
			return
		}
		if msg.opcode != wsOpText {
			continue
		}
		if bytes.Contains(msg.data, []byte(renderEventType)) && events.handle(msg.data) {
			continue
		}
		if readOnly {
			applyReadOnlyTerminalFrame(sess.RedrawRateLimited, msg.data)
			continue
		}
		if handleErr := applyTerminalClientFrameFrom(sess, msg.data, origin); handleErr != nil {
			_ = ws.writeText(termControlJSON("error", handleErr.Error()))
		}
	}
}

func terminalAttachParams(req *http.Request) (replayCap int, rq *terminal.Resume, touch bool, readOnly bool) {
	query := req.URL.Query()
	replayCap, _ = strconv.Atoi(query.Get("replay"))
	rq = terminalResumeRequest(query)
	readOnly = query.Get("readonly") == "1"
	touch = !readOnly
	return replayCap, rq, touch, readOnly
}

func terminalResumeRequest(query url.Values) *terminal.Resume {
	since, err := strconv.ParseUint(query.Get("since"), 10, 64)
	if err != nil {
		return nil
	}
	if epoch := query.Get("epoch"); epoch != "" {
		return &terminal.Resume{Has: true, Since: since, Epoch: epoch}
	}
	return &terminal.Resume{}
}

func sendTerminalReplay(ws *wsServerConn, sess *terminal.Session, info terminal.AttachInfo) bool {
	if cols, rows := sess.Size(); cols > 0 && rows > 0 {
		if err := ws.writeText(termSizeJSON(cols, rows)); err != nil {
			return false
		}
	}

	if err := ws.writeText(termReplayStartJSON(info.Mode, info.Epoch, info.From, info.Spawn, info.RingStart, terminal.ReplayCapMax)); err != nil {
		return false
	}

	if len(info.Replay) > 0 {
		if err := ws.writeBinaryScaled(info.Replay); err != nil {
			return false
		}
	}

	return ws.writeText(termReplayCompleteJSON(info.End)) == nil
}

func pumpTerminalOutput(ws *wsServerConn, done <-chan struct{}, info terminal.AttachInfo) {
	for {
		select {
		case <-done:
			return
		case <-info.Dropped:
			ws.sendCloseEndReader(wsCloseNormal, terminalWSRestartWait.Get())
			return
		case data, open := <-info.Live:
			if !open || data == nil {
				_ = ws.writeText(termControlJSON("closed", ""))
				return
			}
			out, eof := terminal.CoalesceLive(data, info.Live)
			if err := ws.writeBinary(out); err != nil {
				return
			}
			if eof {
				_ = ws.writeText(termControlJSON("closed", ""))
				return
			}
		}
	}
}

type terminalClientFrame struct {
	Type   string `json:"type"`
	Data   string `json:"data"`
	Cols   uint16 `json:"cols"`
	Rows   uint16 `json:"rows"`
	Signal string `json:"signal"`
}

func decodeTerminalInput(data string) []byte {
	if data == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(decoded) == 0 {
		return []byte(data)
	}
	return decoded
}

func terminalInputOrigin(req *http.Request) string {
	if isRemoteListenerRequest(req) {
		return approvalsSanitizeDecidedBy(remoteDeviceOrigin(req))
	}
	return "host"
}

func applyTerminalClientFrame(sess *terminal.Session, raw []byte) error {
	return applyTerminalClientFrameFrom(sess, raw, "")
}

var terminalSignalBytes = map[string]byte{
	"SIGINT":  0x03,
	"SIGQUIT": 0x1c,
	"SIGTSTP": 0x1a,
}

func applyTerminalInputFrame(sess *terminal.Session, f terminalClientFrame, origin string) error {
	decoded := decodeTerminalInput(f.Data)
	if len(decoded) == 0 {
		return nil
	}
	if origin != "" {
		sess.SetInputOrigin(origin)
	}
	_, err := sess.WriteOperatorInput(decoded)
	return err
}

func applyTerminalSignalFrame(sess *terminal.Session, f terminalClientFrame) error {
	sess.NoteOperatorInput()
	b, ok := terminalSignalBytes[f.Signal]
	if !ok {
		return nil
	}
	_, err := sess.Write([]byte{b})
	return err
}

func applyTerminalClientFrameFrom(sess *terminal.Session, raw []byte, origin string) error {
	var f terminalClientFrame
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil
	}
	if sess == nil {
		return nil
	}
	switch f.Type {
	case "input":
		return applyTerminalInputFrame(sess, f, origin)
	case "resize":
		if f.Cols > 0 && f.Rows > 0 {
			return sess.Resize(f.Cols, f.Rows)
		}
	case "redraw":
		sess.Redraw()
	case "signal":
		return applyTerminalSignalFrame(sess, f)
	}
	return nil
}

func applyReadOnlyTerminalFrame(redraw func() bool, raw []byte) bool {
	var f terminalClientFrame
	if err := json.Unmarshal(raw, &f); err != nil {
		return false
	}
	if f.Type != "redraw" {
		return false
	}
	return redraw()
}

func termSizeJSON(cols, rows uint16) []byte {
	b, _ := json.Marshal(map[string]any{"type": "size", "cols": cols, "rows": rows})
	return b
}

func termReplayStartJSON(mode, epoch string, from uint64, spawn int, ringFrom uint64, ringCap int) []byte {
	b, _ := json.Marshal(map[string]any{
		"type": "replay-start", "mode": mode, "epoch": epoch, "from": from, "spawn": spawn,
		"ringFrom": ringFrom, "ringCap": ringCap,
	})
	return b
}

func termReplayCompleteJSON(offset uint64) []byte {
	b, _ := json.Marshal(map[string]any{"type": "replay-complete", "offset": offset})
	return b
}

func termControlJSON(t, msg string) []byte {
	m := map[string]any{"type": t}
	if msg != "" {
		m["message"] = msg
	}
	b, _ := json.Marshal(m)
	return b
}

const (
	renderEventType      = "render-event"
	renderEventMaxDetail = 8
	renderEventMaxString = 120
	renderEventPerMinute = 30
	renderEventWindow    = time.Minute
)

type renderEventFrame struct {
	Type   string                     `json:"type"`
	Kind   string                     `json:"kind"`
	At     json.RawMessage            `json:"at"`
	Detail map[string]json.RawMessage `json:"detail"`
}

type renderEventSink struct {
	session string
	logf    func(format string, args ...any)
	now     func() time.Time

	windowStart time.Time
	accepted    int
	dropped     int
}

func newRenderEventSink(sessionID string, logf func(string, ...any), now func() time.Time) *renderEventSink {
	id := sessionID
	if len(id) > 8 {
		id = id[:8]
	}
	return &renderEventSink{session: id, logf: logf, now: now}
}

func (r *renderEventSink) handle(raw []byte) bool {
	var f renderEventFrame
	if err := json.Unmarshal(raw, &f); err != nil || f.Type != renderEventType {
		return false
	}
	kind, ok := checkRenderEventKind(f.Kind)
	if !ok {
		return true
	}
	detail, ok := cleanRenderEventDetail(f.Detail)
	if !ok {
		return true
	}
	if !r.allow() {
		return true
	}
	at, _ := strconv.ParseInt(string(f.At), 10, 64)
	r.logf("[terminal/render-event] session=%s kind=%s at=%d detail=%s", r.session, kind, at, detail)
	return true
}

func (r *renderEventSink) allow() bool {
	now := r.now()
	if r.windowStart.IsZero() || now.Sub(r.windowStart) >= renderEventWindow {
		r.flush()
		r.windowStart = now
		r.accepted = 0
	}
	if r.accepted >= renderEventPerMinute {
		r.dropped++
		return false
	}
	r.accepted++
	return true
}

func (r *renderEventSink) flush() {
	if r.dropped > 0 {
		r.logf("[terminal/render-event] session=%s dropped %d", r.session, r.dropped)
		r.dropped = 0
	}
}

func checkRenderEventKind(kind string) (string, bool) {
	if len(kind) < 1 || len(kind) > 32 {
		return "", false
	}
	for i := 0; i < len(kind); i++ {
		c := kind[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return "", false
		}
	}
	return kind, true
}

func cleanRenderEventDetail(detail map[string]json.RawMessage) (string, bool) {
	if len(detail) > renderEventMaxDetail {
		return "", false
	}
	keys := make([]string, 0, len(detail))
	for k := range detail {
		if !validRenderEventKey(k) {
			return "", false
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v, ok := cleanRenderEventValue(detail[k])
		if !ok {
			return "", false
		}
		parts = append(parts, k+"="+v)
	}
	return "{" + strings.Join(parts, " ") + "}", true
}

func validRenderEventKey(k string) bool {
	if len(k) < 1 || len(k) > 32 {
		return false
	}
	for i := 0; i < len(k); i++ {
		if !isRenderEventKeyByte(k[i]) {
			return false
		}
	}
	return true
}

func isRenderEventKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func cleanRenderEventValue(raw json.RawMessage) (string, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return strconv.Quote(cutRenderEventString(x)), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	}
	return "", false
}

func cutRenderEventString(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.ToValidUTF8(s, "")
	if len(s) <= renderEventMaxString {
		return s
	}
	n := renderEventMaxString
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
