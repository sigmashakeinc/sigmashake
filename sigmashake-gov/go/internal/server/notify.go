package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

var slackAPIBase = "https://slack.com/api"

func slackBase() string { return chatbridge.SlackAPIBase(slackAPIBase) }

const notifHTTPTimeout = 5 * time.Second

const notifySlackWaitBudgetDefault = notifHTTPTimeout + time.Second

func (r *Router) slackWaitBudgetOrDefault() time.Duration {
	if r != nil && r.slackWaitBudget > 0 {
		return r.slackWaitBudget
	}
	return notifySlackWaitBudgetDefault
}

var notifyRefs sync.Map

func notifSlackActive(st notifFileState) bool {
	hasSlackPlatform := false
	for _, p := range st.platforms {
		if p == "slack" {
			hasSlackPlatform = true
			break
		}
	}
	return hasSlackPlatform && strings.HasPrefix(st.slackBot, "xoxb-") && st.slackChan != ""
}

func slackPost(ctx context.Context, method, token string, jsonBody any) (map[string]any, error) {
	var (
		reqBody     []byte
		contentType string
	)
	if jsonBody == nil {
		reqBody = []byte{}
		contentType = "application/x-www-form-urlencoded"
	} else {
		b, err := json.Marshal(jsonBody)
		if err != nil {
			return nil, err
		}
		reqBody = b
		contentType = "application/json; charset=utf-8"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, slackBase()+"/"+method, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func notifFormatInput(input map[string]any) string {
	for _, k := range []string{"command", "cmd", "path", "file_path", "url"} {
		if v, ok := input[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return notifTruncate(s)
			}
		}
	}
	b, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return notifTruncate(string(b))
}

func notifTruncate(s string) string {
	r := []rune(s)
	if len(r) > 300 {
		return string(r[:297]) + "..."
	}
	return s
}

func notifSection(text string) map[string]any {
	return map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text}}
}

func notifPendingBlocks(tool, ruleID, ruleMsg, prompt, inputStr string) []map[string]any {
	blocks := []map[string]any{
		{"type": "header", "text": map[string]any{"type": "plain_text", "text": "⏳ ssg Approval Required", "emoji": true}},
		{"type": "section", "fields": []map[string]any{
			{"type": "mrkdwn", "text": "*Tool:*\n" + tool},
			{"type": "mrkdwn", "text": "*Rule:*\n" + orDash(ruleID)},
		}},
		notifSection("*Input:*\n```" + inputStr + "```"),
	}
	if ruleMsg != "" {
		blocks = append(blocks, notifSection("*Message:*\n"+ruleMsg))
	}
	if prompt != "" {
		blocks = append(blocks, notifSection("*Prompt:*\n"+prompt))
	}
	blocks = append(blocks, map[string]any{
		"type":     "context",
		"elements": []map[string]any{{"type": "mrkdwn", "text": "Decide in the SSG dashboard."}},
	})
	return blocks
}

func notifResolutionBlocks(tool, ruleID, inputStr, wireDecision, decidedBy string) []map[string]any {
	allowed := wireDecision == "allow"
	icon, label := "❌", "Denied"
	if allowed {
		icon, label = "✅", "Approved"
	}
	who := ""
	if decidedBy != "" {
		who = " · by " + decidedBy
	}
	return []map[string]any{
		{"type": "section", "fields": []map[string]any{
			{"type": "mrkdwn", "text": "*Tool:*\n" + tool},
			{"type": "mrkdwn", "text": "*Rule:*\n" + orDash(ruleID)},
		}},
		notifSection("*Input:*\n```" + inputStr + "```"),
		{"type": "context", "elements": []map[string]any{{"type": "mrkdwn", "text": icon + " *" + label + "*" + who}}},
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (r *Router) notifyPendingSlack(p *PendingApproval, tc *approvalsToolCall, prompt *string) {
	defer notifyRecover("notifyPendingSlack")
	st := notifReadFileState(evalModeDashboardConfigPath())
	if !notifSlackActive(st) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifHTTPTimeout)
	defer cancel()

	input := map[string]any{}
	if tc != nil && tc.Input != nil {
		input = tc.Input
	}
	promptStr := ""
	if prompt != nil {
		promptStr = *prompt
	}
	body := map[string]any{
		"channel": st.slackChan,
		"text":    "ssg approval required for " + p.Tool,
		"blocks":  notifPendingBlocks(p.Tool, p.RuleID, p.Message, promptStr, notifFormatInput(input)),
	}
	resp, err := slackPost(ctx, "chat.postMessage", st.slackBot, body)
	if err != nil || resp["ok"] != true {
		return
	}
	if ts, ok := resp["ts"].(string); ok && ts != "" {
		notifyRefs.Store(p.ID, ts)
	}
}

func notifyForget(id string) {
	notifyRefs.Delete(id)
	discordRefs.Delete(id)
}

func notifyWaitTs(id string, budget time.Duration) string {
	return notifyWaitRef(&notifyRefs, id, budget)
}

func notifyWaitRef(refs *sync.Map, id string, budget time.Duration) string {
	deadline := time.Now().Add(budget)
	for {
		if v, ok := refs.LoadAndDelete(id); ok {
			ts, _ := v.(string)
			return ts
		}
		if time.Now().After(deadline) {
			return ""
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *Router) notifyResolvedSlack(id string, p *PendingApproval, wireDecision, decidedBy string) {
	defer notifyRecover("notifyResolvedSlack")
	st := notifReadFileState(evalModeDashboardConfigPath())
	if !notifSlackActive(st) {
		notifyRefs.Delete(id)
		return
	}
	ts := notifyWaitTs(id, r.slackWaitBudgetOrDefault())
	if ts == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifHTTPTimeout)
	defer cancel()

	input := map[string]any{}
	if p.Input != nil {
		input = p.Input
	}
	label := "Denied"
	if wireDecision == "allow" {
		label = "Approved"
	}
	body := map[string]any{
		"channel": st.slackChan,
		"ts":      ts,
		"text":    "ssg decision: " + label + " — " + p.Tool,
		"blocks":  notifResolutionBlocks(p.Tool, p.RuleID, notifFormatInput(input), wireDecision, decidedBy),
	}
	_, _ = slackPost(ctx, "chat.update", st.slackBot, body)
}

func notifyRecover(where string) {
	if rec := recover(); rec != nil {
		_ = where
		_ = rec
	}
}

type notifTestBody struct {
	BotToken   string `json:"botToken"`
	Channel    string `json:"channel"`
	Platform   string `json:"platform"`
	WebhookURL string `json:"webhookUrl"`
}

func (r *Router) handleNotificationsTest(w http.ResponseWriter, req *http.Request) {
	var body notifTestBody
	_ = readJSONBody(req, &body)

	if body.Platform == "discord" {
		r.handleDiscordWebhookTest(w, req, body)
		return
	}

	st := notifReadFileState(evalModeDashboardConfigPath())
	botToken := strings.TrimSpace(body.BotToken)
	if botToken == "" {
		botToken = st.slackBot
	}
	channel := strings.TrimSpace(body.Channel)
	if channel == "" {
		channel = st.slackChan
	}
	if !strings.HasPrefix(botToken, "xoxb-") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "No Slack bot token (xoxb-…) set"})
		return
	}
	if channel == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "No Slack channel set"})
		return
	}

	ctx, cancel := context.WithTimeout(req.Context(), notifHTTPTimeout)
	defer cancel()

	auth, err := slackPost(ctx, "auth.test", botToken, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if auth["ok"] != true {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "stage": "auth", "error": notifStr(auth["error"], "auth.test failed")})
		return
	}

	post, err := slackPost(ctx, "chat.postMessage", botToken, map[string]any{
		"channel": channel,
		"text":    "✅ SigmaShake approvals connected — tool-call approval requests will arrive in this channel.",
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if post["ok"] != true {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "stage": "post", "team": auth["team"], "user": auth["user"],
			"error": notifStr(post["error"], "chat.postMessage failed"),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "team": auth["team"], "user": auth["user"], "channel": channel, "posted": true,
	})
}

func notifStr(v any, fallback string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}
