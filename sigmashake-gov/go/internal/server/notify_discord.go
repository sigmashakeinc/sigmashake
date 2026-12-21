package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	discordPendingColor = 0xf59e0b
	discordAllowColor   = 0x22c55e
	discordBlockColor   = 0xef4444

	discordFieldMax = 1024
	discordTitleMax = 256

	discordCBMaxFailures = 5
	discordCBResetAfter  = 10 * time.Second

	discordDashboardURL = "http://127.0.0.1:5599"

	discordMaxResponseBytes = 64 * 1024
)

var discordHTTPClient = &http.Client{Transport: auditSinkTransport()}

var discordAllowedHosts = map[string]struct{}{
	"discord.com":        {},
	"discordapp.com":     {},
	"ptb.discord.com":    {},
	"canary.discord.com": {},
}

var discordHostAllowed = func(host string) bool {
	_, ok := discordAllowedHosts[strings.ToLower(host)]
	return ok
}

var notifDiscordTimeout = notifHTTPTimeout

var discordRefs sync.Map

func notifDiscordWebhook(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || !discordHostAllowed(u.Hostname()) {
		return nil, false
	}
	return u, true
}

func notifDiscordActive(st notifFileState) bool {
	has := false
	for _, p := range st.platforms {
		if p == "discord" {
			has = true
			break
		}
	}
	if !has {
		return false
	}
	_, ok := notifDiscordWebhook(st.discordHook)
	return ok
}

func notifDiscordBotOwns() bool {
	cfg := readDiscordApprovalsConfig(evalModeDashboardConfigPath())
	return cfg.botMode() && cfg.interactive
}

type discordCircuit struct {
	mu       sync.Mutex
	failures int
	open     bool
	halfOpen bool
	openedAt time.Time
	now      func() time.Time
}

var discordBreaker = &discordCircuit{}

func (c *discordCircuit) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *discordCircuit) allow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.open {
		return true
	}
	if c.halfOpen || c.clock().Sub(c.openedAt) < discordCBResetAfter {
		return false
	}
	c.halfOpen = true
	return true
}

func (c *discordCircuit) record(ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok {
		c.failures, c.open, c.halfOpen = 0, false, false
		return
	}
	c.failures++
	if c.failures >= discordCBMaxFailures || c.halfOpen {
		c.open = true
		c.openedAt = c.clock()
	}
	c.halfOpen = false
}

func (c *discordCircuit) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures, c.open, c.halfOpen = 0, false, false
	c.now = nil
}

func discordErrString(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}

func discordHTTPSOnlyRedirect(req *http.Request, _ []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("discord: refusing non-https redirect")
	}
	if !discordHostAllowed(req.URL.Hostname()) {
		return errors.New("discord: refusing redirect to a non-Discord host")
	}
	return nil
}

func discordDo(ctx context.Context, method string, u *url.URL, body any) (map[string]any, error) {
	if u.Scheme != "https" {
		return nil, errors.New("discord: webhook must be https")
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(b))
	if err != nil {
		return nil, errors.New(discordErrString(err))
	}
	req.Header.Set("Content-Type", "application/json")
	client := *discordHTTPClient
	client.CheckRedirect = discordHTTPSOnlyRedirect
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(discordErrString(err))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, discordMaxResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, errors.New("discord webhook " + method + " → HTTP " + http.StatusText(resp.StatusCode))
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func discordGuarded(ctx context.Context, method string, u *url.URL, body any) (map[string]any, bool) {
	if !discordBreaker.allow() {
		return nil, false
	}
	out, err := discordDo(ctx, method, u, body)
	discordBreaker.record(err == nil)
	if err != nil {
		return nil, false
	}
	return out, true
}

func discordClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}

func notifDiscordFormatInput(input map[string]any) string {
	raw := ""
	for _, k := range []string{"command", "cmd", "path"} {
		if v, ok := input[k]; ok && v != nil {
			if s, isStr := v.(string); isStr {
				raw = s
			}
			break
		}
	}
	if raw == "" {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(input); err == nil {
			raw = strings.TrimRight(buf.String(), "\n")
		}
	}
	return strings.ReplaceAll(notifTruncate(raw), "```", "''' ")
}

func notifDiscordOrDash(s string) string {
	if s == "" {
		return "—"
	}
	return discordClip(s, discordFieldMax)
}

func discordInputField(input map[string]any) map[string]any {
	return map[string]any{"name": "Input", "value": "```\n" + notifDiscordFormatInput(input) + "\n```"}
}

func discordTimestamp() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func discordPendingBody(tool, ruleID, ruleMsg, prompt string, input map[string]any) map[string]any {
	fields := []map[string]any{
		{"name": "Tool", "value": notifDiscordOrDash(tool), "inline": true},
		{"name": "Rule", "value": notifDiscordOrDash(ruleID), "inline": true},
		discordInputField(input),
	}
	if ruleMsg != "" {
		fields = append(fields, map[string]any{"name": "Message", "value": discordClip(ruleMsg, discordFieldMax)})
	}
	if prompt != "" {
		fields = append(fields, map[string]any{"name": "Prompt", "value": discordClip(prompt, discordFieldMax)})
	}
	return map[string]any{"embeds": []map[string]any{{
		"title":     "⏳ ssg Approval Required",
		"color":     discordPendingColor,
		"fields":    fields,
		"footer":    map[string]any{"text": "Approve/deny at " + discordDashboardURL},
		"timestamp": discordTimestamp(),
	}}}
}

func notifDiscordResolvedBody(tool, ruleID, wireDecision string, input map[string]any) map[string]any {
	allowed := wireDecision == "allow"
	label, color := "❌ Denied", discordBlockColor
	if allowed {
		label, color = "✅ Approved", discordAllowColor
	}
	return map[string]any{"embeds": []map[string]any{{
		"title": discordClip(label+": "+tool, discordTitleMax),
		"color": color,
		"fields": []map[string]any{
			{"name": "Tool", "value": notifDiscordOrDash(tool), "inline": true},
			{"name": "Rule", "value": notifDiscordOrDash(ruleID), "inline": true},
			discordInputField(input),
			{"name": "Outcome", "value": label},
		},
		"timestamp": discordTimestamp(),
	}}}
}

func (r *Router) notifyPendingDiscord(p *PendingApproval, tc *approvalsToolCall, prompt *string) {
	defer notifyRecover("notifyPendingDiscord")
	st := notifReadFileState(evalModeDashboardConfigPath())
	if !notifDiscordActive(st) || notifDiscordBotOwns() {
		return
	}
	u, _ := notifDiscordWebhook(st.discordHook)
	ctx, cancel := context.WithTimeout(context.Background(), notifDiscordTimeout)
	defer cancel()

	input := p.Input
	if tc != nil && tc.Input != nil {
		input = tc.Input
	}
	if input == nil {
		input = map[string]any{}
	}
	promptStr := ""
	if prompt != nil {
		promptStr = *prompt
	}
	q := u.Query()
	q.Set("wait", "true")
	post := *u
	post.RawQuery = q.Encode()

	resp, ok := discordGuarded(ctx, http.MethodPost, &post, discordPendingBody(p.Tool, p.RuleID, p.Message, promptStr, input))
	if !ok {
		return
	}
	if id, isStr := resp["id"].(string); isStr && id != "" {
		discordRefs.Store(p.ID, id)
	}
}

func (r *Router) notifyResolvedDiscord(id string, p *PendingApproval, wireDecision string) {
	defer notifyRecover("notifyResolvedDiscord")
	st := notifReadFileState(evalModeDashboardConfigPath())
	if !notifDiscordActive(st) || notifDiscordBotOwns() {
		discordRefs.Delete(id)
		return
	}
	msgID := notifyWaitRef(&discordRefs, id, notifDiscordTimeout+time.Second)
	if msgID == "" {
		return
	}
	u, _ := notifDiscordWebhook(st.discordHook)
	ctx, cancel := context.WithTimeout(context.Background(), notifDiscordTimeout)
	defer cancel()

	input := p.Input
	if input == nil {
		input = map[string]any{}
	}
	edit := *u
	edit.Path = strings.TrimRight(u.Path, "/") + "/messages/" + url.PathEscape(msgID)
	edit.RawPath = ""
	_, _ = discordGuarded(ctx, http.MethodPatch, &edit, notifDiscordResolvedBody(p.Tool, p.RuleID, wireDecision, input))
}

func (r *Router) handleDiscordWebhookTest(w http.ResponseWriter, req *http.Request, body notifTestBody) {
	hook := strings.TrimSpace(body.WebhookURL)
	if hook == "" {
		hook = notifReadFileState(evalModeDashboardConfigPath()).discordHook
	}
	u, ok := notifDiscordWebhook(hook)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "No Discord https:// webhook URL set"})
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), notifDiscordTimeout)
	defer cancel()
	post := *u
	q := u.Query()
	q.Set("wait", "true")
	post.RawQuery = q.Encode()
	_, err := discordDo(ctx, http.MethodPost, &post, map[string]any{
		"content": "✅ SigmaShake approvals connected — tool-call approval requests will arrive in this channel.",
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": discordErrString(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "platform": "discord", "posted": true})
}
