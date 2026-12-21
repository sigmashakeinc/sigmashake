package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	acceptAlertsBearerEnv       = "SSG_ALERTS_BEARER"
	acceptAlertsURLEnv          = "SSG_ALERTS_URL"
	acceptAlertSource           = "ssg-accept"
	acceptAlertDetailMax        = 400
	acceptAlertContentMax       = 1900
	acceptAlertMaxResponseBytes = 64 * 1024
	acceptAlertTimeout          = 5 * time.Second
	acceptAlertStopWait         = 2 * time.Second
)

type acceptAlertsConfig struct {
	enabled       bool
	discord       bool
	alertsWorker  bool
	mentionUserID string
}

func acceptAlertsReadConfig(path, section string) acceptAlertsConfig {
	cfg := acceptAlertsConfig{enabled: true, discord: true, alertsWorker: true}
	f, err := os.Open(path)
	if err != nil {
		return cfg
	}
	defer func() { _ = f.Close() }()
	cur := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if eq := strings.IndexByte(line, '='); cur == section && eq >= 0 {
			cfg.applyKey(strings.TrimSpace(line[:eq]), notifUnquote(line[eq+1:]))
		}
	}
	return cfg
}

func (cfg *acceptAlertsConfig) applyKey(key, val string) {
	switch key {
	case "enabled":
		cfg.enabled = val != "false"
	case "discord":
		cfg.discord = val != "false"
	case "alerts_worker":
		cfg.alertsWorker = val != "false"
	case "mention_user_id":
		if acceptAlertMentionOK(val) {
			cfg.mentionUserID = val
		}
	}
}

func acceptAlertMentionOK(id string) bool {
	if len(id) < 15 || len(id) > 25 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}

func acceptAlertsEndpoint(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !acceptAlertsURLOK(u) {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	ep := url.URL{Scheme: "https", Host: host, Path: strings.TrimRight(u.Path, "/") + "/alert"}
	if u.Port() != "" {
		ep.Host = host + ":" + u.Port()
	}
	return &ep, true
}

func acceptAlertsURLOK(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return false
	}
	return acceptAlertsHostOK(strings.ToLower(u.Hostname()))
}

func acceptAlertsHostOK(host string) bool {
	if host == "" || net.ParseIP(host) != nil || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return false
		}
	}
	return true
}

func acceptAlertsResolveEndpoint() (*url.URL, bool) {
	raw := strings.TrimSpace(os.Getenv(acceptAlertsURLEnv))
	if raw == "" {
		return nil, false
	}
	return acceptAlertsEndpoint(raw)
}

type acceptAlertMsg struct {
	down        bool
	title       string
	description string
	signature   string
}

type alertTexts struct {
	section   string
	tag       string
	sigPrefix string
	source    string
	downTitle func(host string) string
	downDesc  func(detail string) string
	upTitle   func(host string) string
	upDesc    func(outage time.Duration) string
}

var judgeAlertTexts = alertTexts{
	section:   "accept.alerts",
	tag:       "accept",
	sigPrefix: "ssg-accept-judge-down:",
	source:    acceptAlertSource,
	downTitle: func(host string) string { return "ssg auto-accept judge is down on " + host },
	downDesc: func(detail string) string {
		return "5 judge errors in a row; the engine types no key until a verdict succeeds. " + detail
	},
	upTitle: func(host string) string { return "ssg auto-accept judge is back on " + host },
	upDesc: func(outage time.Duration) string {
		return "A verdict succeeded after " + acceptAlertDuration(outage) + " of judge errors."
	},
}

var floodAlertTexts = alertTexts{
	section:   "security.alerts",
	tag:       "auth",
	sigPrefix: "ssg-auth-flood:",
	source:    "ssg-auth",
	downTitle: func(host string) string { return "ssg auth flood on " + host },
	downDesc: func(string) string {
		return "A flood of refused requests started. See the ssg.alert audit rows and the serve error log."
	},
	upTitle: func(host string) string { return "ssg auth flood ended on " + host },
	upDesc: func(outage time.Duration) string {
		return "The refused requests stopped after " + acceptAlertDuration(outage) + "."
	},
}

func acceptAlertHost() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func acceptAlertRedact(detail string, secrets ...string) string {
	for _, s := range secrets {
		if s = strings.TrimSpace(s); s != "" {
			detail = strings.ReplaceAll(detail, s, "[redacted]")
		}
	}
	detail = agentthreads.RedactSecrets(detail)
	detail = strings.Join(strings.Fields(detail), " ")
	return discordClip(detail, acceptAlertDetailMax)
}

func acceptAlertDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Round(time.Second).String()
}

type acceptAlertEvent struct {
	down   bool
	detail string
	at     time.Time
}

type acceptAlerter struct {
	client  *http.Client
	timeout time.Duration
	texts   alertTexts

	mu     sync.Mutex
	latest acceptAlertEvent
	has    bool

	sig     chan struct{}
	done    chan struct{}
	exited  chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	once    sync.Once
	started atomic.Bool

	inOutage  bool
	downSent  bool
	downSince time.Time
}

func newAcceptAlerter() *acceptAlerter { return newAlerter(judgeAlertTexts) }

func newFloodAlerter() *acceptAlerter { return newAlerter(floodAlertTexts) }

func newAlerter(texts alertTexts) *acceptAlerter {
	ctx, cancel := context.WithCancel(context.Background())
	return &acceptAlerter{
		client:  &http.Client{},
		timeout: acceptAlertTimeout,
		texts:   texts,
		sig:     make(chan struct{}, 1),
		done:    make(chan struct{}),
		exited:  make(chan struct{}),
		ctx:     ctx,
		cancel:  cancel,
	}
}

func (a *acceptAlerter) start() {
	if a.started.Swap(true) {
		return
	}
	go a.run()
}

func (a *acceptAlerter) stop() {
	a.once.Do(func() {
		close(a.done)
		a.cancel()
	})
	if !a.started.Load() {
		return
	}
	select {
	case <-a.exited:
	case <-time.After(acceptAlertStopWait):
	}
}

func (a *acceptAlerter) stopped() bool {
	select {
	case <-a.done:
		return true
	default:
		return false
	}
}

func (a *acceptAlerter) notify(down bool, detail string) {
	now := time.Now()
	a.mu.Lock()
	if down && a.has && a.latest.down {
		now = a.latest.at
	}
	a.latest, a.has = acceptAlertEvent{down: down, detail: detail, at: now}, true
	a.mu.Unlock()
	select {
	case a.sig <- struct{}{}:
	default:
	}
}

func (a *acceptAlerter) run() {
	defer close(a.exited)
	for {
		select {
		case <-a.done:
			return
		case <-a.sig:
		}
		if a.stopped() {
			return
		}
		a.process()
	}
}

func (a *acceptAlerter) process() {
	a.mu.Lock()
	ev, has := a.latest, a.has
	a.mu.Unlock()
	if has {
		a.handle(ev)
	}
}

func (a *acceptAlerter) handle(ev acceptAlertEvent) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[%s] alert worker recovered: %s", a.texts.tag, acceptAlertRedact(fmt.Sprint(rec)))
		}
	}()
	path := evalModeDashboardConfigPath()
	cfg := acceptAlertsReadConfig(path, a.texts.section)
	st := notifReadFileState(path)
	host := acceptAlertHost()
	sig := a.texts.sigPrefix + host
	if ev.down {
		if a.inOutage {
			return
		}
		a.inOutage, a.downSince, a.downSent = true, ev.at, false
		if !cfg.enabled {
			return
		}
		detail := acceptAlertRedact(ev.detail, st.discordHook, os.Getenv(acceptAlertsBearerEnv))
		a.downSent = a.deliver(cfg, st, acceptAlertMsg{
			down:        true,
			title:       a.texts.downTitle(host),
			description: a.texts.downDesc(detail),
			signature:   sig,
		})
		return
	}
	if !a.inOutage {
		return
	}
	sent := a.downSent
	a.inOutage, a.downSent = false, false
	if !sent || !cfg.enabled {
		return
	}
	a.deliver(cfg, st, acceptAlertMsg{
		title:       a.texts.upTitle(host),
		description: a.texts.upDesc(time.Since(a.downSince)),
		signature:   sig,
	})
}

func (a *acceptAlerter) deliver(cfg acceptAlertsConfig, st notifFileState, msg acceptAlertMsg) bool {
	sent := false
	if cfg.discord && !a.stopped() {
		if u, ok := notifDiscordWebhook(st.discordHook); ok {
			sent = a.channel("discord", msg.down, func(ctx context.Context) error {
				return acceptAlertSendDiscord(ctx, u, cfg.mentionUserID, msg)
			}) || sent
		}
	}
	if cfg.alertsWorker && !a.stopped() {
		sent = a.deliverWorker(msg) || sent
	}
	return sent
}

func (a *acceptAlerter) deliverWorker(msg acceptAlertMsg) bool {
	bearer := strings.TrimSpace(os.Getenv(acceptAlertsBearerEnv))
	if bearer == "" {
		return false
	}
	if strings.TrimSpace(os.Getenv(acceptAlertsURLEnv)) == "" {
		return false
	}
	ep, ok := acceptAlertsResolveEndpoint()
	if !ok {
		log.Printf("[%s] alert alerts skipped: %s is not a usable https URL", a.texts.tag, acceptAlertsURLEnv)
		return false
	}
	return a.channel("alerts", msg.down, func(ctx context.Context) error {
		return a.sendWorker(ctx, ep, bearer, msg)
	})
}

func (a *acceptAlerter) channel(name string, down bool, fn func(ctx context.Context) error) (ok bool) {
	kind := "up"
	if down {
		kind = "down"
	}
	ctx, cancel := context.WithTimeout(a.ctx, a.timeout)
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			ok = false
			log.Printf("[%s] alert %s %s panicked: %s", a.texts.tag, name, kind, acceptAlertRedact(fmt.Sprint(rec), os.Getenv(acceptAlertsBearerEnv)))
		}
	}()
	if err := fn(ctx); err != nil {
		log.Printf("[%s] alert %s %s failed: %s", a.texts.tag, name, kind, acceptAlertRedact(err.Error(), os.Getenv(acceptAlertsBearerEnv)))
		return false
	}
	return true
}

func acceptAlertSendDiscord(ctx context.Context, u *url.URL, mention string, msg acceptAlertMsg) error {
	content := "**" + msg.title + "**\n" + msg.description
	body := map[string]any{}
	if msg.down && mention != "" {
		content = "<@" + mention + "> " + content
		body["allowed_mentions"] = map[string]any{"users": []string{mention}}
	} else {
		body["allowed_mentions"] = map[string]any{"parse": []string{}}
	}
	body["content"] = discordClip(content, acceptAlertContentMax)
	if !discordBreaker.allow() {
		return errors.New("discord circuit open")
	}
	done := false
	defer func() {
		if !done {
			discordBreaker.record(false)
		}
	}()
	_, err := discordDo(ctx, http.MethodPost, u, body)
	done = true
	discordBreaker.record(err == nil)
	return err
}

func (a *acceptAlerter) sendWorker(ctx context.Context, ep *url.URL, bearer string, msg acceptAlertMsg) error {
	severity := "info"
	if msg.down {
		severity = "error"
	}
	b, err := json.Marshal(map[string]any{
		"title":       msg.title,
		"kind":        "manual",
		"severity":    severity,
		"description": msg.description,
		"signature":   msg.signature,
		"source":      a.texts.source,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.String(), bytes.NewReader(b))
	if err != nil {
		return errors.New(discordErrString(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	client := *a.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("alerts: refusing a redirect")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(discordErrString(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, acceptAlertMaxResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("alerts worker → HTTP " + http.StatusText(resp.StatusCode))
	}
	return nil
}

func installAcceptAlerter(a *acceptAlerter) (stop func()) {
	a.start()
	acceptJudgeNotify = a.notify
	return a.stop
}

func startAcceptAlerts() (stop func()) {
	return installAcceptAlerter(newAcceptAlerter())
}

func installFloodAlerter(r *Router, a *acceptAlerter) (stop func()) {
	a.start()
	r.authFlood.notify = func(active bool) { a.notify(active, "") }
	return a.stop
}

func startAuthFloodAlerts(r *Router) (stop func()) {
	return installFloodAlerter(r, newFloodAlerter())
}
