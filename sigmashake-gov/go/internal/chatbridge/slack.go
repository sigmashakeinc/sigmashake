package chatbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/wsclient"
)

const (
	slackAPIBase = "https://slack.com/api"
	slackSeenMax = 512

	SlackAPIBaseEnv = "SSG_SLACK_API_BASE"
)

var (
	slackBaseWarnMu sync.Mutex
	slackBaseWarned string
)

func ValidSlackAPIBase(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "::1", "localhost":
			return true
		}
	}
	return false
}

func warnSlackAPIBase(source, raw string) {
	slackBaseWarnMu.Lock()
	defer slackBaseWarnMu.Unlock()
	if slackBaseWarned == raw {
		return
	}
	slackBaseWarned = raw
	log.Printf("[chatbridge] %s ignored: use an https URL or an http loopback URL; the default Slack API root stays in use", source)
}

func SlackAPIBase(def string) string {
	raw := strings.TrimSpace(os.Getenv(SlackAPIBaseEnv))
	if raw == "" {
		return def
	}
	if !ValidSlackAPIBase(raw) {
		warnSlackAPIBase(SlackAPIBaseEnv, raw)
		return def
	}
	return strings.TrimRight(raw, "/")
}

func DefaultSlackAPIBase() string { return SlackAPIBase(slackAPIBase) }

type SlackOptions struct {
	APIBase      string
	HTTPClient   *http.Client
	Bus          *EventBus
	ReconnectMin time.Duration
	ReconnectMax time.Duration
	MaxRetries   int
}

type Slack struct {
	appToken, botToken string
	opts               SlackOptions
	http               *http.Client
	retryUnit          time.Duration

	mu     sync.Mutex
	status ConnStatus
	botID  string
	seen   map[string]struct{}
	order  []string
}

var errSlackReconnect = errors.New("slack: reconnect requested")

func NewSlack(cfg Config, opts SlackOptions) *Slack {
	if opts.APIBase == "" {
		opts.APIBase = DefaultSlackAPIBase()
	} else if !ValidSlackAPIBase(opts.APIBase) {
		warnSlackAPIBase("SlackOptions.APIBase", opts.APIBase)
		opts.APIBase = DefaultSlackAPIBase()
	}
	if opts.ReconnectMin <= 0 {
		opts.ReconnectMin = time.Second
	}
	if opts.ReconnectMax <= 0 {
		opts.ReconnectMax = time.Minute
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 3
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	s := &Slack{appToken: cfg.Slack.AppToken, botToken: cfg.Slack.BotToken, opts: opts, http: hc,
		retryUnit: time.Second, seen: map[string]struct{}{}}
	s.setStatus(StateDisconnected, "")
	return s
}

func (s *Slack) Name() string { return "slack" }

func (s *Slack) Status() ConnStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Slack) setStatus(state, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != state || s.status.Detail != detail {
		s.status = ConnStatus{State: state, Detail: detail, Since: time.Now()}
	}
}

var slackFatalErrors = map[string]bool{
	"invalid_auth": true, "not_authed": true, "account_inactive": true,
	"token_revoked": true, "token_expired": true, "missing_scope": true,
}

type slackFatal struct{ msg string }

func (e *slackFatal) Error() string { return e.msg }

func (s *Slack) Run(ctx context.Context, in chan<- Inbound) error {
	if s.appToken == "" || s.botToken == "" {
		s.setStatus(StateDisconnected, "slack app/bot token not configured")
		return &slackFatal{"slack: app token or bot token not configured"}
	}
	backoff := s.opts.ReconnectMin
	for ctx.Err() == nil {
		s.setStatus(StateConnecting, "")
		start := time.Now()
		err := s.connectOnce(ctx, in)
		if ctx.Err() != nil {
			s.setStatus(StateDisconnected, "")
			return nil
		}
		var fatal *slackFatal
		if errors.As(err, &fatal) {
			s.setStatus(StateDisconnected, fatal.msg)
			return err
		}
		if !errors.Is(err, errSlackReconnect) {
			s.setStatus(StateDisconnected, "reconnecting: "+safeErr(err))
		}
		if time.Since(start) > 30*time.Second {
			backoff = s.opts.ReconnectMin
		}
		if sleepCtx(ctx, backoff) != nil {
			return nil
		}
		if backoff *= 2; backoff > s.opts.ReconnectMax {
			backoff = s.opts.ReconnectMax
		}
	}
	return nil
}

func (s *Slack) connectOnce(ctx context.Context, in chan<- Inbound) error {
	wsURL, err := s.openSocketURL(ctx)
	if err != nil {
		return err
	}
	conn, err := wsclient.Dial(ctx, wsURL)
	if err != nil {
		return errors.New(safeErr(err))
	}
	defer conn.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-stop:
		}
	}()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		payload, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if err := s.handleEnvelope(ctx, conn, payload, in); err != nil {
			return err
		}
	}
}

func (s *Slack) openSocketURL(ctx context.Context) (string, error) {
	var open struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	if err := s.api(ctx, "apps.connections.open", s.appToken, nil, &open); err != nil {
		return "", err
	}
	if !open.OK {
		if slackFatalErrors[open.Error] {
			return "", &slackFatal{"slack: " + open.Error + " (check the app-level token)"}
		}
		return "", errors.New("slack: connections.open: " + open.Error)
	}
	return open.URL, nil
}

func (s *Slack) handleEnvelope(ctx context.Context, conn *wsclient.Conn, payload []byte, in chan<- Inbound) error {
	var env struct {
		Type       string          `json:"type"`
		EnvelopeID string          `json:"envelope_id"`
		Payload    json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return nil
	}
	if env.EnvelopeID != "" {
		if b, err := json.Marshal(map[string]string{"envelope_id": env.EnvelopeID}); err == nil {
			_ = conn.WriteText(b)
		}
	}
	switch env.Type {
	case "hello":
		s.setStatus(StateConnected, "")
	case "disconnect":
		return errSlackReconnect
	case "events_api":
		s.handleEvent(ctx, env.Payload, in)
	}
	return nil
}

type slackEvent struct {
	Event struct {
		Type     string `json:"type"`
		Subtype  string `json:"subtype"`
		BotID    string `json:"bot_id"`
		User     string `json:"user"`
		Text     string `json:"text"`
		Channel  string `json:"channel"`
		TS       string `json:"ts"`
		ThreadTS string `json:"thread_ts"`
	} `json:"event"`
	Authorizations []struct {
		UserID string `json:"user_id"`
		IsBot  bool   `json:"is_bot"`
	} `json:"authorizations"`
}

var slackUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

func (s *Slack) seenBefore(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.seen[key]; ok {
		return true
	}
	s.seen[key] = struct{}{}
	s.order = append(s.order, key)
	if len(s.order) > slackSeenMax {
		delete(s.seen, s.order[0])
		s.order = s.order[1:]
	}
	return false
}

func (s *Slack) handleEvent(ctx context.Context, raw json.RawMessage, in chan<- Inbound) {
	var p slackEvent
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	s.noteBotID(p)
	e := p.Event
	if !slackWanted(e.Channel, e.User, e.BotID, e.Type, e.Subtype) {
		return
	}
	s.mu.Lock()
	bot := s.botID
	s.mu.Unlock()
	mention := slackMentioned(e.Type, e.Text, bot)
	if e.Type == "message" && mention && bot != "" {
		return
	}
	if s.seenBefore(e.Channel + "|" + e.TS) {
		return
	}
	msg := Inbound{Provider: "slack", ChannelID: e.Channel, ThreadID: e.ThreadTS, MessageID: e.TS,
		UserID: e.User, UserName: e.User, Text: slackUnescape.Replace(e.Text), MentionsBot: mention}
	select {
	case in <- msg:
	case <-ctx.Done():
	}
}

func slackMentioned(typ, text, bot string) bool {
	return typ == "app_mention" || (bot != "" && strings.Contains(text, "<@"+bot+">"))
}

func (s *Slack) noteBotID(p slackEvent) {
	for _, a := range p.Authorizations {
		if a.IsBot && a.UserID != "" {
			s.mu.Lock()
			s.botID = a.UserID
			s.mu.Unlock()
		}
	}
}

func slackWanted(channel, user, botID, typ, subtype string) bool {
	if channel == "" || user == "" || botID != "" || (typ != "message" && typ != "app_mention") {
		return false
	}
	return !(typ == "message" && subtype != "")
}

func (s *Slack) api(ctx context.Context, method, token string, body, out any) error {
	raw := []byte("{}")
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		resp, data, err := s.apiOnce(ctx, method, token, raw)
		if err != nil {
			return err
		}
		retry, err := s.apiBackoff(ctx, resp, attempt)
		if err != nil {
			return err
		}
		if retry {
			continue
		}
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("slack %s: HTTP %d", method, resp.StatusCode)
		}
		if out != nil {
			return json.Unmarshal(data, out)
		}
		return nil
	}
}

func (s *Slack) apiOnce(ctx context.Context, method, token string, raw []byte) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.opts.APIBase+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, nil, errors.New(safeErr(err))
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	return resp, data, nil
}

func (s *Slack) apiBackoff(ctx context.Context, resp *http.Response, attempt int) (bool, error) {
	if resp.StatusCode != http.StatusTooManyRequests || attempt >= s.opts.MaxRetries {
		return false, nil
	}
	wait := s.retryUnit
	if v, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && v > 0 {
		wait = time.Duration(min(v, 60)) * s.retryUnit
	}
	s.opts.Bus.Publish(Event{Kind: EvRatelimit, Provider: "slack", Text: "slack 429, retry in " + wait.String()})
	if err := sleepCtx(ctx, wait); err != nil {
		return false, err
	}
	return true, nil
}

var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (s *Slack) Reply(ctx context.Context, channelID, threadID, text string) error {
	body := map[string]any{"channel": channelID, "text": slackEscape.Replace(text), "unfurl_links": false, "unfurl_media": false}
	if threadID != "" {
		body["thread_ts"] = threadID
	}
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := s.api(ctx, "chat.postMessage", s.botToken, body, &out); err != nil {
		return err
	}
	if !out.OK {
		return errors.New("slack: chat.postMessage: " + out.Error)
	}
	return nil
}

func (s *Slack) StartThread(_ context.Context, _, messageID, _ string) (string, error) {
	if messageID == "" {
		return "", errors.New("slack: no message ts to anchor a thread on")
	}
	return messageID, nil
}
