package seat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/winhide"
)

const DefaultBase = "http://127.0.0.1:5599"

const (
	defaultLaunchTimeout = 30 * time.Second
	defaultCallTimeout   = 10 * time.Second
)

type Client struct {
	Base          string
	TokenFile     string
	HTTP          *http.Client
	LaunchTimeout time.Duration
	CallTimeout   time.Duration
	TokenCmd      func(ctx context.Context) (string, error)

	mu     sync.Mutex
	cached string
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

type Session struct {
	ID               string          `json:"id"`
	Title            string          `json:"title"`
	Cwd              string          `json:"cwd"`
	Agent            string          `json:"agent"`
	AgentSessionID   string          `json:"agentSessionId"`
	Dormant          bool            `json:"dormant"`
	Restorable       bool            `json:"restorable"`
	Recovering       bool            `json:"recovering"`
	RestorableReason string          `json:"restorableReason"`
	LiveAgent        string          `json:"liveAgent"`
	AgentResumed     *bool           `json:"agentResumed"`
	ClaudeFailover   *ClaudeFailover `json:"claudeFailover,omitempty"`
}

type ClaudeFailover struct {
	AllExhausted bool  `json:"allExhausted"`
	NextResetAt  int64 `json:"nextResetAt,omitempty"`
}

func (s Session) HeldForReset() bool {
	return !s.Dormant && s.ClaudeFailover != nil && s.ClaudeFailover.AllExhausted
}

func (s Session) NoAgentResumed() bool {
	return !s.Dormant && s.AgentResumed != nil && !*s.AgentResumed
}

const restorableClaudeExited = "claude exited"

func (s Session) Asleep() bool { return s.Dormant && (s.Restorable || s.Recovering) }

func (s Session) ClaudeExited() bool {
	return !s.Dormant && s.Restorable && s.RestorableReason == restorableClaudeExited
}

func New(base, tokenFile string) *Client {
	return &Client{Base: base, TokenFile: tokenFile, HTTP: &http.Client{CheckRedirect: clients.NoRedirect}}
}

const cliTokenBudget = 3 * time.Second

const maxCLIOutput = 64 << 10

func CLIToken(bin string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, cliTokenBudget)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "dashboard", "token", "--json")
		winhide.Hide(cmd)
		cmd.Env = append(os.Environ(), "SSG_NO_UPDATE_CHECK=1")
		cmd.WaitDelay = 500 * time.Millisecond
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", errors.New("seat: ssg token command failed")
		}
		return parseCLIToken(out.Bytes())
	}
}

func parseCLIToken(raw []byte) (string, error) {
	var a struct {
		Token *string `json:"token"`
	}
	if len(raw) > maxCLIOutput || json.Unmarshal(raw, &a) != nil || a.Token == nil || *a.Token == "" {
		return "", errors.New("seat: ssg token command gave no token")
	}
	return *a.Token, nil
}

func (c *Client) token(ctx context.Context) (tok string, fromCLI bool, err error) {
	if c.TokenCmd != nil {
		if tok, ok := c.cliToken(ctx, ""); ok {
			return tok, true, nil
		}
	}
	tok, err = ReadToken(c.TokenFile)
	return tok, false, err
}

func (c *Client) cliToken(ctx context.Context, stale string) (tok string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != "" && c.cached != stale {
		return c.cached, true
	}
	tok, err := c.TokenCmd(ctx)
	if err != nil || tok == "" {
		c.cached = ""
		return "", false
	}
	c.cached = tok
	return tok, true
}

func ReadToken(file string) (string, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", errors.New("seat: ssg token file is not readable")
	}
	var f struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &f) != nil || f.Token == "" {
		return "", errors.New("seat: ssg token file has no token")
	}
	return f.Token, nil
}

func (c *Client) do(ctx context.Context, limit time.Duration, method, path string, body any) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tok, fromCLI, err := c.token(ctx)
	if err != nil {
		return 0, nil, notSent{err}
	}
	var payload []byte
	if body != nil {
		if payload, err = json.Marshal(body); err != nil {
			return 0, nil, notSent{err}
		}
	}
	status, out, err := c.send(ctx, method, path, payload, tok)
	if err == nil && status == http.StatusUnauthorized && fromCLI {
		if fresh, ok := c.cliToken(ctx, tok); ok && fresh != tok {
			status, out, err = c.send(ctx, method, path, payload, fresh)
		}
	}
	return status, out, err
}

func (c *Client) send(ctx context.Context, method, path string, payload []byte, tok string) (int, []byte, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return 0, nil, notSent{err}
	}
	req.Header.Set("X-SigmaShake-Token", tok)
	if id := datadir.SessionFrom(ctx); id != "" {
		req.Header.Set(datadir.SessionIDHeader, id)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, out, err
}

func httpErr(what string, status int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	e.Error = cutText(e.Error)
	return fmt.Errorf("seat: %s failed: HTTP %d %s", what, status, e.Error)
}

type Launched struct {
	ID             string
	Model          string
	PermissionMode string
	Ultracode      bool
	BriefPath      string
}

type notSent struct{ err error }

func (e notSent) Error() string { return e.err.Error() }
func (e notSent) Unwrap() error { return e.err }

type LaunchError struct {
	RequestID string
	Err       error
}

func (e *LaunchError) Error() string { return e.Err.Error() }
func (e *LaunchError) Unwrap() error { return e.Err }

const codeInvalidRequestID = "SSG-TERM-0017"

var requestSeq atomic.Uint64

func newRequestID(title string) string {
	var b strings.Builder
	for i := 0; i < len(title) && b.Len() < 48; i++ {
		ch := title[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return fmt.Sprintf("og-%s-%x-%x", b.String(), time.Now().UnixNano(), requestSeq.Add(1))
}

func (c *Client) Launch(ctx context.Context, title, prompt, cwd, model string) (Launched, error) {
	return c.LaunchEnv(ctx, title, prompt, cwd, model, nil)
}

func (c *Client) LaunchEnv(ctx context.Context, title, prompt, cwd, model string, env map[string]string) (Launched, error) {
	body := launchBody(title, prompt, cwd, model)
	if len(env) > 0 {
		body["env"] = env
	}
	id := newRequestID(title)
	body["requestId"] = id
	status, raw, err := c.createSession(ctx, body)
	if err == nil && status == http.StatusBadRequest && errorCode(raw) == codeInvalidRequestID {
		delete(body, "requestId")
		id = ""
		status, raw, err = c.createSession(ctx, body)
	}
	if err != nil {
		return Launched{}, launchFailure(id, err)
	}
	if status == http.StatusUnprocessableEntity && errorCode(raw) == codeLaunchBlocked {
		return Launched{}, fmt.Errorf("%w: %s: %s", ErrLaunchRefused, codeLaunchBlocked, errorText(raw))
	}
	if status < 200 || status > 299 {
		return Launched{}, httpErr("launch", status, raw)
	}
	return parseLaunched(raw)
}

func launchBody(title, prompt, cwd, model string) map[string]any {
	body := map[string]any{"agent": "claude", "govern": true, "prompt": prompt, "cwd": cwd, "title": title, "closeOnDone": false, "permissionMode": "auto", "ultracode": true}
	if model != "" {
		body["model"] = model
	}
	return body
}

func (c *Client) createSession(ctx context.Context, body map[string]any) (int, []byte, error) {
	return c.do(ctx, orDefault(c.LaunchTimeout, defaultLaunchTimeout), http.MethodPost, "/api/terminal/sessions", body)
}

func launchFailure(id string, err error) error {
	err = fmt.Errorf("seat: launch failed: %w", err)
	if errors.As(err, new(notSent)) {
		return err
	}
	return &LaunchError{RequestID: id, Err: err}
}

func parseLaunched(raw []byte) (Launched, error) {
	var r struct {
		ID             string `json:"id"`
		Model          string `json:"model"`
		PermissionMode string `json:"permissionMode"`
		Ultracode      bool   `json:"ultracode"`
	}
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		return Launched{}, errors.New("seat: launch answer has no session id")
	}
	return Launched{ID: r.ID, Model: r.Model, PermissionMode: r.PermissionMode, Ultracode: r.Ultracode}, nil
}

func errorText(raw []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return cutText(e.Error)
}

func cutText(s string) string {
	if len(s) <= 160 {
		return s
	}
	cut := 160
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func errorCode(raw []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Code
}

const (
	CancelEnded      = "ended"
	CancelKept       = "kept"
	CancelPending    = "pending"
	CancelTombstoned = "tombstoned"
	CancelRepeated   = "repeated"
	CancelGone       = "gone"
)

func (c *Client) CancelCreate(ctx context.Context, requestID string) (string, error) {
	status, raw, err := c.do(ctx, orDefault(c.CallTimeout, defaultCallTimeout), http.MethodPost, "/api/terminal/sessions/cancel-create", map[string]any{"requestId": requestID})
	if err != nil {
		return "", err
	}
	if status < 200 || status > 299 {
		return "", httpErr("cancel-create", status, raw)
	}
	var r struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Outcome == "" {
		return "", errors.New("seat: cancel-create answer has no outcome")
	}
	return r.Outcome, nil
}

func NoSessionLeft(outcome string) bool {
	switch outcome {
	case CancelEnded, CancelPending, CancelTombstoned, CancelGone:
		return true
	}
	return false
}

func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	status, raw, err := c.do(ctx, orDefault(c.CallTimeout, defaultCallTimeout), http.MethodGet, "/api/terminal/sessions", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, httpErr("list", status, raw)
	}
	var out []Session
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("seat: session list is not valid: %w", err)
	}
	return out, nil
}

func (c *Client) Stop(ctx context.Context, id string) error {
	status, raw, err := c.do(ctx, orDefault(c.CallTimeout, defaultCallTimeout), http.MethodDelete, "/api/terminal/sessions/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || (status >= 200 && status <= 299) {
		return nil
	}
	return httpErr("stop", status, raw)
}

var ErrNotResumed = errors.New("seat: serve did not resume the agent (agentResumed is false)")

var ErrNotReady = errors.New("seat: the pane is not ready for text")

var ErrNoClaude = errors.New("seat: no Claude runs under the pane")

const (
	codeAskNotClaude = "SSG-TERM-0012"
	codeAskNotReady  = "SSG-TERM-0015"
)

func (c *Client) Restore(ctx context.Context, id string) error {
	status, raw, err := c.do(ctx, orDefault(c.LaunchTimeout, defaultLaunchTimeout), http.MethodPost, "/api/terminal/sessions/"+url.PathEscape(id)+"/restore", nil)
	if err != nil {
		return err
	}
	if status >= 200 && status <= 299 {
		var r struct {
			AgentResumed *bool `json:"agentResumed"`
		}
		if json.Unmarshal(raw, &r) == nil && r.AgentResumed != nil && !*r.AgentResumed {
			return ErrNotResumed
		}
		return nil
	}
	return httpErr("restore", status, raw)
}

func (c *Client) Nudge(ctx context.Context, id, text string) error {
	_, err := c.NudgeStatus(ctx, id, text)
	return err
}

func (c *Client) NudgeStatus(ctx context.Context, id, text string) (int, error) {
	status, raw, err := c.do(ctx, orDefault(c.CallTimeout, defaultCallTimeout), http.MethodPost, "/api/terminal/sessions/"+url.PathEscape(id)+"/ask",
		map[string]any{"text": text, "timeoutMs": 1000})
	if err != nil {
		return 0, err
	}
	if status == http.StatusOK || status == http.StatusGatewayTimeout {
		return status, nil
	}
	err = httpErr("nudge", status, raw)
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	if status == http.StatusUnprocessableEntity && e.Code == codeAskNotClaude {
		return status, fmt.Errorf("%w: %w: %w", ErrNotReady, ErrNoClaude, err)
	}
	if status == http.StatusConflict && e.Code == codeAskNotReady {
		return status, fmt.Errorf("%w: %w", ErrNotReady, err)
	}
	return status, err
}
