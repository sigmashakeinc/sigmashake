package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	termRemoteBodyMaxBytes    = 16 * 1024
	termRemotePromptMaxBytes  = 8 * 1024
	termRemoteCommandMaxBytes = 2 * 1024
	termRemoteCwdMaxLen       = 1024
	termRemoteTitleMaxLen     = 512
	termRemoteDimMax          = 1000

	termRemoteMaxRespBytes    = 2 << 20
	termRemoteMaxPreviewBytes = 200_000

	termRemotePreviewLinesDefault = 200
	termRemotePreviewLinesMax     = 400

	termRemoteTokenFileName = "mesh-planner.token"
	termRemoteTokenEnv      = "MESH_PLANNER_TOKEN"
	termRemoteTokenMaxBytes = 1024

	termRemoteSelfCacheMaxAge = 60 * time.Second
)

var (
	termRemoteTimeoutCreate  = 25 * time.Second
	termRemoteTimeoutExec    = 20 * time.Second
	termRemoteTimeoutPreview = 10 * time.Second
	termRemoteTimeoutDelete  = 15 * time.Second
)

var (
	termRemoteRunnerRE  = lazyRe(`^[A-Za-z0-9._-]{1,64}$`)
	termRemoteSessionRE = lazyRe(`^[A-Za-z0-9_-]{1,64}$`)
	termRemoteCodeRE    = lazyRe(`^[a-z0-9_]{1,48}$`)
)

var termRemoteHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (r *Router) registerTerminalRemote() {
	r.mux.HandleFunc("POST /api/terminal/remote/{runner}/sessions", r.handleTerminalRemoteCreate)
	r.mux.HandleFunc("POST /api/terminal/remote/{runner}/exec", r.handleTerminalRemoteExec)
	r.mux.HandleFunc("GET /api/terminal/remote/{runner}/sessions/{id}/preview", r.handleTerminalRemotePreview)
	r.mux.HandleFunc("DELETE /api/terminal/remote/{runner}/sessions/{id}", r.handleTerminalRemoteKill)
}

type terminalRemoteErrJSON struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	Code       string `json:"code"`
	PeerStatus int    `json:"peer_status,omitempty"`
}

func writeTermRemoteError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, terminalRemoteErrJSON{OK: false, Error: msg, Code: code})
}

func termRemotePlannerToken() string {
	tok := strings.TrimSpace(os.Getenv(termRemoteTokenEnv))
	if tok == "" {
		tok = termRemoteReadTokenFile(config.Path(termRemoteTokenFileName))
	}
	if !termRemoteTokenUsable(tok) {
		return ""
	}
	return tok
}

func termRemoteReadTokenFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if runtime.GOOS != "windows" {
		info, err := f.Stat()
		if err != nil || info.Mode().Perm()&0o077 != 0 {
			return ""
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, termRemoteTokenMaxBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func termRemoteTokenUsable(tok string) bool {
	if tok == "" {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < 0x21 || tok[i] > 0x7e {
			return false
		}
	}
	return true
}

func (r *Router) termRemoteIsSelf(ctx context.Context, runner string) bool {
	if termRemoteHostnameMatches(runner) {
		return true
	}
	return r.termRemoteMeshSelf(ctx, runner)
}

func termRemoteHostnameMatches(runner string) bool {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(runner, host) {
		return true
	}
	short, _, _ := strings.Cut(host, ".")
	return short != "" && strings.EqualFold(runner, short)
}

func (r *Router) termRemoteMeshSelf(ctx context.Context, runner string) bool {
	if hosts, fresh := r.termRemoteFreshHosts(); fresh {
		return termRemoteHostsHaveSelf(hosts, runner)
	}
	raw, err := fetchTermMeshHosts(ctx, termMeshBaseURL())
	if err != nil {
		return false
	}
	for i, h := range raw.Hosts {
		if i >= termHostsMaxHosts {
			break
		}
		if h.Name == runner && h.Self {
			return true
		}
	}
	return false
}

func (r *Router) termRemoteFreshHosts() ([]terminalHostsHostJSON, bool) {
	st := r.termHostsCacheFor()
	if !st.mu.TryLock() {
		return nil, false
	}
	fresh := st.valid && time.Since(st.at) < termRemoteSelfCacheMaxAge && st.resp.Mesh.Reachable
	var hosts []terminalHostsHostJSON
	if fresh {
		hosts = st.resp.Hosts
	}
	st.mu.Unlock()
	return hosts, fresh
}

func termRemoteHostsHaveSelf(hosts []terminalHostsHostJSON, runner string) bool {
	for _, h := range hosts {
		if h.Name == runner && h.Self {
			return true
		}
	}
	return false
}

type termRemoteCreateIn struct {
	Agent  *string `json:"agent"`
	Prompt *string `json:"prompt"`
	Cwd    *string `json:"cwd"`
	Title  *string `json:"title"`
	Cols   *int    `json:"cols"`
	Rows   *int    `json:"rows"`
}

type termRemoteCreateOut struct {
	Agent  string `json:"agent"`
	Prompt string `json:"prompt,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
	Title  string `json:"title,omitempty"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
}

type termRemoteExecIn struct {
	Command *string `json:"command"`
	Cwd     *string `json:"cwd"`
	Title   *string `json:"title"`
}

type termRemoteExecOut struct {
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
	Title   string `json:"title,omitempty"`
}

type termRemoteReqErr struct {
	status int
	code   string
	msg    string
}

func (e *termRemoteReqErr) Error() string { return e.msg }

func termRemoteBadBody(msg string) *termRemoteReqErr {
	return &termRemoteReqErr{http.StatusBadRequest, "invalid_body", msg}
}

func termRemoteTooLarge(msg string) *termRemoteReqErr {
	return &termRemoteReqErr{http.StatusRequestEntityTooLarge, "payload_too_large", msg}
}

func termRemoteDecodeBody(w http.ResponseWriter, req *http.Request, dst any) *termRemoteReqErr {
	req.Body = http.MaxBytesReader(w, req.Body, termRemoteBodyMaxBytes)
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return termRemoteTooLarge("body exceeds 16384 bytes")
		}
		return termRemoteBadBody("body could not be read")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return termRemoteBadBody("body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(dst); err != nil {
		return termRemoteBadBody("body is not valid JSON for this route")
	}
	if dec.More() {
		return termRemoteBadBody("body has data after the JSON object")
	}
	return nil
}

func termRemoteOptText(name string, v *string, maxChars int) (string, *termRemoteReqErr) {
	if v == nil {
		return "", nil
	}
	if utf8.RuneCountInString(*v) > maxChars {
		return "", termRemoteBadBody(name + " is too long")
	}
	if strings.ContainsRune(*v, 0) {
		return "", termRemoteBadBody(name + " holds a NUL character")
	}
	return *v, nil
}

func termRemoteDim(name string, v *int, fallback int) (int, *termRemoteReqErr) {
	if v == nil {
		return fallback, nil
	}
	if *v < 1 || *v > termRemoteDimMax {
		return 0, termRemoteBadBody(name + " must be an integer from 1 to 1000")
	}
	return *v, nil
}

func termRemoteBuildCreate(w http.ResponseWriter, req *http.Request) ([]byte, *termRemoteReqErr) {
	var in termRemoteCreateIn
	if e := termRemoteDecodeBody(w, req, &in); e != nil {
		return nil, e
	}
	var out termRemoteCreateOut
	var e *termRemoteReqErr
	if out.Agent, e = termRemoteCreateAgent(in.Agent); e != nil {
		return nil, e
	}
	if out.Prompt, e = termRemoteCreatePrompt(in.Prompt); e != nil {
		return nil, e
	}
	if out.Prompt != "" && out.Agent != "claude" {
		return nil, termRemoteBadBody(`prompt needs agent "claude"`)
	}
	if e = termRemoteCreateFields(&in, &out); e != nil {
		return nil, e
	}
	return termRemoteMarshal(struct {
		termRemoteCreateOut
		Govern bool `json:"govern"`
	}{out, true})
}

func termRemoteCreateAgent(agent *string) (string, *termRemoteReqErr) {
	if agent == nil {
		return "", nil
	}
	if *agent != "claude" && *agent != "" {
		return "", termRemoteBadBody(`agent must be "claude" or empty`)
	}
	return *agent, nil
}

func termRemoteCreatePrompt(prompt *string) (string, *termRemoteReqErr) {
	if prompt == nil {
		return "", nil
	}
	if strings.ContainsRune(*prompt, 0) {
		return "", termRemoteBadBody("prompt holds a NUL character")
	}
	if len(*prompt) > termRemotePromptMaxBytes {
		return "", termRemoteTooLarge("prompt exceeds 8192 bytes")
	}
	return *prompt, nil
}

func termRemoteCreateFields(in *termRemoteCreateIn, out *termRemoteCreateOut) *termRemoteReqErr {
	var e *termRemoteReqErr
	if out.Cwd, e = termRemoteOptText("cwd", in.Cwd, termRemoteCwdMaxLen); e != nil {
		return e
	}
	if out.Title, e = termRemoteOptText("title", in.Title, termRemoteTitleMaxLen); e != nil {
		return e
	}
	if out.Cols, e = termRemoteDim("cols", in.Cols, 120); e != nil {
		return e
	}
	if out.Rows, e = termRemoteDim("rows", in.Rows, 32); e != nil {
		return e
	}
	return nil
}

func termRemoteBuildExec(w http.ResponseWriter, req *http.Request) ([]byte, *termRemoteReqErr) {
	var in termRemoteExecIn
	if e := termRemoteDecodeBody(w, req, &in); e != nil {
		return nil, e
	}
	if in.Command == nil || strings.TrimSpace(*in.Command) == "" {
		return nil, termRemoteBadBody("command must be a non-empty string")
	}
	if strings.ContainsRune(*in.Command, 0) {
		return nil, termRemoteBadBody("command holds a NUL character")
	}
	if len(*in.Command) > termRemoteCommandMaxBytes {
		return nil, termRemoteTooLarge("command exceeds 2048 bytes")
	}
	out := termRemoteExecOut{Command: *in.Command}
	var e *termRemoteReqErr
	if out.Cwd, e = termRemoteOptText("cwd", in.Cwd, termRemoteCwdMaxLen); e != nil {
		return nil, e
	}
	if out.Title, e = termRemoteOptText("title", in.Title, termRemoteTitleMaxLen); e != nil {
		return nil, e
	}
	return termRemoteMarshal(out)
}

func termRemoteMarshal(v any) ([]byte, *termRemoteReqErr) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, termRemoteBadBody("body could not be encoded")
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

type termRemoteReply struct {
	status int
	body   []byte
}

type termRemoteFail struct {
	status int
	code   string
	msg    string
}

func termRemoteMeshCall(ctx context.Context, method, path, token string, body []byte, timeout time.Duration) (*termRemoteReply, *termRemoteFail) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	mreq, err := http.NewRequestWithContext(ctx, method, termMeshBaseURL()+path, rd)
	if err != nil {
		return nil, &termRemoteFail{http.StatusBadGateway, "mesh_unreachable", "mesh request could not be built"}
	}
	mreq.Header.Set("Authorization", "Bearer "+token)
	mreq.Header.Set("Accept", "application/json")
	if body != nil {
		mreq.Header.Set("Content-Type", "application/json")
	}
	resp, err := termRemoteHTTPClient.Do(mreq)
	if err != nil {
		if termRemoteIsTimeout(ctx, err) {
			return nil, &termRemoteFail{http.StatusGatewayTimeout, "peer_timeout", "mesh did not answer in time"}
		}
		return nil, &termRemoteFail{http.StatusBadGateway, "mesh_unreachable", "mesh is unreachable"}
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, termRemoteMaxRespBytes+1))
	if err != nil {
		if termRemoteIsTimeout(ctx, err) {
			return nil, &termRemoteFail{http.StatusGatewayTimeout, "peer_timeout", "mesh did not answer in time"}
		}
		return nil, &termRemoteFail{http.StatusBadGateway, "mesh_unreachable", "mesh reply could not be read"}
	}
	if len(buf) > termRemoteMaxRespBytes {
		return nil, &termRemoteFail{http.StatusBadGateway, "mesh_bad_response", "mesh reply is too large"}
	}
	return &termRemoteReply{status: resp.StatusCode, body: buf}, nil
}

func termRemoteIsTimeout(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

type termRemoteErrRaw struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	PeerStatus int    `json:"peer_status"`
}

func termRemoteWriteMeshError(w http.ResponseWriter, rep *termRemoteReply, token string) {
	switch rep.status {
	case http.StatusUnauthorized:
		writeTermRemoteError(w, http.StatusBadGateway, "mesh_auth_failed",
			"the mesh planner refused the gov token (check MESH_PLANNER_TOKEN or the mesh-planner.token file)")
		return
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict,
		http.StatusPreconditionFailed,
		http.StatusRequestEntityTooLarge, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusGatewayTimeout:
	default:
		writeTermRemoteError(w, http.StatusBadGateway, "mesh_bad_response", "mesh returned an unexpected status")
		return
	}
	var raw termRemoteErrRaw
	if err := json.Unmarshal(rep.body, &raw); err != nil {
		writeTermRemoteError(w, http.StatusBadGateway, "mesh_bad_response", "mesh error body is not JSON")
		return
	}
	code := raw.Code
	if !termRemoteCodeRE().MatchString(code) {
		code = "mesh_error"
	}
	msg := capTermHostsString(strings.ReplaceAll(raw.Error, token, "[redacted]"), termHostsMaxMsgLen)
	if msg == "" {
		msg = "mesh returned HTTP " + strconv.Itoa(rep.status)
	}
	out := terminalRemoteErrJSON{OK: false, Error: msg, Code: code}
	if raw.PeerStatus >= 100 && raw.PeerStatus <= 599 {
		out.PeerStatus = raw.PeerStatus
	}
	writeJSON(w, rep.status, out)
}

func (r *Router) termRemoteRun(
	w http.ResponseWriter, req *http.Request,
	needID bool, build func() ([]byte, *termRemoteReqErr),
	method string, pathFn func(runner, id string) string, timeout time.Duration,
) (runner, id string, rep *termRemoteReply) {
	runner, id, ok := termRemoteRunnerAndID(w, req, needID)
	if !ok {
		return "", "", nil
	}
	if termRemoteHostnameMatches(runner) {
		writeTermRemoteError(w, http.StatusBadRequest, "use_local", "runner is this host; use the local terminal routes")
		return "", "", nil
	}
	body, ok := termRemoteRunBody(w, build)
	if !ok {
		return "", "", nil
	}
	token := termRemotePlannerToken()
	if token == "" {
		writeTermRemoteError(w, http.StatusBadGateway, "mesh_token_missing",
			"the mesh planner token is not configured (set MESH_PLANNER_TOKEN or create the mesh-planner.token file)")
		return "", "", nil
	}
	if r.termRemoteMeshSelf(req.Context(), runner) {
		writeTermRemoteError(w, http.StatusBadRequest, "use_local", "runner is this host; use the local terminal routes")
		return "", "", nil
	}
	got, fail := termRemoteMeshCall(req.Context(), method, pathFn(runner, id), token, body, timeout)
	if fail != nil {
		writeTermRemoteError(w, fail.status, fail.code, fail.msg)
		return "", "", nil
	}
	if got.status < 200 || got.status > 299 {
		termRemoteWriteMeshError(w, got, token)
		return "", "", nil
	}
	return runner, id, got
}

func termRemoteRunnerAndID(w http.ResponseWriter, req *http.Request, needID bool) (runner, id string, ok bool) {
	runner = req.PathValue("runner")
	if !termRemoteRunnerRE().MatchString(runner) {
		writeTermRemoteError(w, http.StatusBadRequest, "invalid_runner", "invalid runner name")
		return "", "", false
	}
	if needID {
		id = req.PathValue("id")
		if !termRemoteSessionRE().MatchString(id) {
			writeTermRemoteError(w, http.StatusBadRequest, "invalid_session_id", "invalid session id")
			return "", "", false
		}
	}
	return runner, id, true
}

func termRemoteRunBody(w http.ResponseWriter, build func() ([]byte, *termRemoteReqErr)) ([]byte, bool) {
	if build == nil {
		return nil, true
	}
	b, e := build()
	if e != nil {
		writeTermRemoteError(w, e.status, e.code, e.msg)
		return nil, false
	}
	return b, true
}

func termRemoteBadReply(w http.ResponseWriter, msg string) {
	writeTermRemoteError(w, http.StatusBadGateway, "mesh_bad_response", msg)
}

func (r *Router) termRemoteRejectUngoverned(w http.ResponseWriter, req *http.Request, runner, sessionID string) {
	cleaned := false
	if token := termRemotePlannerToken(); token != "" && termRemoteSessionRE().MatchString(sessionID) {
		got, fail := termRemoteMeshCall(req.Context(), http.MethodDelete,
			"/runners/"+url.PathEscape(runner)+"/terminal-sessions/"+sessionID,
			token, nil, termRemoteTimeoutDelete)
		cleaned = fail == nil && got.status >= 200 && got.status <= 299
	}
	msg := "host " + runner + " started the session without SSG governance, so the session was refused; " +
		"update ssg on " + runner + " to a version with governed terminal sessions, then try again"
	if cleaned {
		msg += " (the ungoverned session was removed)"
	} else {
		msg += " (the ungoverned session could not be removed; close it on " + runner + " by hand)"
	}
	writeTermRemoteError(w, http.StatusPreconditionFailed, "peer_not_governed", msg)
}

type terminalRemoteSessionJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Agent    string `json:"agent"`
	Cwd      string `json:"cwd"`
	Governed bool   `json:"governed"`
	Dormant  bool   `json:"dormant"`
	OS       string `json:"os,omitempty"`
	Host     string `json:"host,omitempty"`
}

type terminalRemoteCreateRespJSON struct {
	OK      bool                      `json:"ok"`
	Runner  string                    `json:"runner"`
	Session terminalRemoteSessionJSON `json:"session"`
}

type termRemoteCreateRaw struct {
	Session struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Agent    string `json:"agent"`
		Cwd      string `json:"cwd"`
		Governed bool   `json:"governed"`
		Dormant  bool   `json:"dormant"`
		OS       string `json:"os"`
		Host     string `json:"host"`
	} `json:"session"`
}

func (r *Router) handleTerminalRemoteCreate(w http.ResponseWriter, req *http.Request) {
	runner, _, rep := r.termRemoteRun(w, req, false,
		func() ([]byte, *termRemoteReqErr) { return termRemoteBuildCreate(w, req) },
		http.MethodPost,
		func(runner, _ string) string {
			return "/runners/" + url.PathEscape(runner) + "/terminal-sessions"
		},
		termRemoteTimeoutCreate)
	if rep == nil {
		return
	}
	var raw termRemoteCreateRaw
	if err := json.Unmarshal(rep.body, &raw); err != nil {
		termRemoteBadReply(w, "mesh create reply is not valid JSON")
		return
	}
	s := raw.Session
	if !termRemoteSessionRE().MatchString(s.ID) {
		termRemoteBadReply(w, "mesh create reply has an invalid session id")
		return
	}
	if !s.Governed {
		r.termRemoteRejectUngoverned(w, req, runner, s.ID)
		return
	}
	writeJSON(w, http.StatusCreated, terminalRemoteCreateRespJSON{
		OK:     true,
		Runner: runner,
		Session: terminalRemoteSessionJSON{
			ID:       s.ID,
			Title:    capTermHostsString(s.Title, termHostsMaxTitleLen),
			Agent:    capTermHostsString(s.Agent, termHostsMaxAgentLen),
			Cwd:      capTermHostsString(s.Cwd, termHostsMaxCwdLen),
			Governed: s.Governed,
			Dormant:  s.Dormant,
			OS:       capTermHostsString(s.OS, termHostsMaxOSLen),
			Host:     capTermHostsString(s.Host, termHostsMaxNameLen),
		},
	})
}

type terminalRemoteExecRespJSON struct {
	OK         bool   `json:"ok"`
	Runner     string `json:"runner"`
	SessionID  string `json:"sessionId"`
	FocusEvent string `json:"focusEvent"`
}

type termRemoteExecRaw struct {
	SessionID  string `json:"sessionId"`
	FocusEvent string `json:"focusEvent"`
	Session    *struct {
		Governed bool `json:"governed"`
	} `json:"session"`
}

func (r *Router) handleTerminalRemoteExec(w http.ResponseWriter, req *http.Request) {
	runner, _, rep := r.termRemoteRun(w, req, false,
		func() ([]byte, *termRemoteReqErr) { return termRemoteBuildExec(w, req) },
		http.MethodPost,
		func(runner, _ string) string {
			return "/runners/" + url.PathEscape(runner) + "/terminal-exec"
		},
		termRemoteTimeoutExec)
	if rep == nil {
		return
	}
	var raw termRemoteExecRaw
	if err := json.Unmarshal(rep.body, &raw); err != nil {
		termRemoteBadReply(w, "mesh exec reply is not valid JSON")
		return
	}
	sid := raw.SessionID
	if !termRemoteSessionRE().MatchString(sid) {
		sid = "desktop-exec"
	}
	if raw.Session != nil && !raw.Session.Governed {
		r.termRemoteRejectUngoverned(w, req, runner, sid)
		return
	}
	focus := capTermHostsString(raw.FocusEvent, 64)
	if focus == "" {
		focus = "terminal-exec"
	}
	writeJSON(w, http.StatusOK, terminalRemoteExecRespJSON{OK: true, Runner: runner, SessionID: sid, FocusEvent: focus})
}

//goperf:ignore GP001 wire key order
type terminalRemotePreviewRespJSON struct {
	OK        bool   `json:"ok"`
	Runner    string `json:"runner"`
	ID        string `json:"id"`
	Preview   string `json:"preview"`
	Truncated bool   `json:"truncated"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
	LatencyMs int64  `json:"latency_ms"`
}

type termRemotePreviewRaw struct {
	Preview   *string `json:"preview"`
	Truncated bool    `json:"truncated"`
	Cols      int64   `json:"cols"`
	Rows      int64   `json:"rows"`
	LatencyMs int64   `json:"latency_ms"`
}

func termRemotePreviewLines(q string) int {
	n, err := strconv.Atoi(strings.TrimSpace(q))
	if err != nil {
		return termRemotePreviewLinesDefault
	}
	if n < 1 {
		return 1
	}
	if n > termRemotePreviewLinesMax {
		return termRemotePreviewLinesMax
	}
	return n
}

func termRemoteClampDim(v int64) int {
	if v < 0 || v > 100_000 {
		return 0
	}
	return int(v)
}

func termRemoteTailBytes(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	s = s[len(s)-max:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s, true
}

func (r *Router) handleTerminalRemotePreview(w http.ResponseWriter, req *http.Request) {
	lines := termRemotePreviewLines(req.URL.Query().Get("lines"))
	runner, id, rep := r.termRemoteRun(w, req, true, nil,
		http.MethodGet,
		func(runner, id string) string {
			return "/runners/" + url.PathEscape(runner) + "/terminal-sessions/" + id +
				"/preview?lines=" + strconv.Itoa(lines)
		},
		termRemoteTimeoutPreview)
	if rep == nil {
		return
	}
	var raw termRemotePreviewRaw
	if err := json.Unmarshal(rep.body, &raw); err != nil || raw.Preview == nil {
		termRemoteBadReply(w, "mesh preview reply is not valid")
		return
	}
	text, capped := termRemoteTailBytes(*raw.Preview, termRemoteMaxPreviewBytes)
	latency := raw.LatencyMs
	if latency < 0 {
		latency = 0
	}
	writeJSON(w, http.StatusOK, terminalRemotePreviewRespJSON{
		OK:        true,
		Runner:    runner,
		ID:        id,
		Preview:   text,
		Truncated: capped || raw.Truncated,
		Cols:      termRemoteClampDim(raw.Cols),
		Rows:      termRemoteClampDim(raw.Rows),
		LatencyMs: latency,
	})
}

type terminalRemoteKillRespJSON struct {
	OK     bool   `json:"ok"`
	Runner string `json:"runner"`
	ID     string `json:"id"`
}

func (r *Router) handleTerminalRemoteKill(w http.ResponseWriter, req *http.Request) {
	runner, id, rep := r.termRemoteRun(w, req, true, nil,
		http.MethodDelete,
		func(runner, id string) string {
			return "/runners/" + url.PathEscape(runner) + "/terminal-sessions/" + id
		},
		termRemoteTimeoutDelete)
	if rep == nil {
		return
	}
	writeJSON(w, http.StatusOK, terminalRemoteKillRespJSON{OK: true, Runner: runner, ID: id})
}
