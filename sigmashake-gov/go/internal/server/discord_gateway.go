package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	discordAPIBase       = "https://discord.com/api/v10"
	discordGatewayURL    = "wss://gateway.discord.gg/?v=10&encoding=json"
	discordApprovePfx    = "ssgapprove:"
	discordDenyPfx       = "ssgdeny:"
	discordReconnMinMs   = 1000
	discordReconnMaxMs   = 60000
	discordHTTPTimeout   = 8 * time.Second
	discordFlagEphemeral = 64
)

var discordPollEvery = 1500 * time.Millisecond

type discordApprovalsConfig struct {
	botToken    string
	channelID   string
	interactive bool
	approvers   []string
}

func (c discordApprovalsConfig) botMode() bool {
	return c.botToken != "" && c.channelID != ""
}

func discordApprovalsLog(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "[discord-approvals] "+format+"\n", a...)
}

type DiscordApprovals struct {
	cfg     discordApprovalsConfig
	baseURL string
	token   string
	tokenFn func() string
	http    *http.Client

	ctx    context.Context
	cancel context.CancelFunc

	mu           sync.Mutex
	posted       map[string]string
	selfResolved map[string]bool

	gwMu        sync.Mutex
	gwSession   string
	gwResumeURL string
	gwLastSeq   int64
	gwAck       int32
	gwBackoff   time.Duration
}

func StartDiscordApprovals(baseURL, token string) func() {
	return StartDiscordApprovalsLive(baseURL, func() string { return token })
}

func StartDiscordApprovalsLive(baseURL string, tokenFn func() string) func() {
	cfg := readDiscordApprovalsConfig(evalModeDashboardConfigPath())
	if !cfg.botMode() || !cfg.interactive {
		return func() {}
	}
	if len(cfg.approvers) == 0 {
		discordApprovalsLog("approvals are off until an approver is set: set approvers in [notifications.discord] or SSG_DISCORD_APPROVERS")
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &DiscordApprovals{
		cfg:          cfg,
		baseURL:      strings.TrimRight(baseURL, "/"),
		tokenFn:      tokenFn,
		http:         &http.Client{Timeout: discordHTTPTimeout},
		ctx:          ctx,
		cancel:       cancel,
		posted:       map[string]string{},
		selfResolved: map[string]bool{},
		gwLastSeq:    -1,
	}
	go d.pollLoop()
	go d.gatewayLoop()
	discordApprovalsLog("started (gate=%s approvers=%d)", gateLabel(cfg), len(cfg.approvers))
	discordApproversActive.Add(1)
	var stopOnce sync.Once
	return func() {
		cancel()
		stopOnce.Do(func() { discordApproversActive.Add(-1) })
	}
}

func gateLabel(c discordApprovalsConfig) string {
	if len(c.approvers) > 0 {
		return "allowlist"
	}
	return "none"
}

func readDiscordApprovalsConfig(configPath string) discordApprovalsConfig {
	cfg := discordApprovalsConfig{interactive: true}
	if data, err := os.ReadFile(configPath); err == nil {
		discordParseConfigToml(&cfg, string(data))
	}
	discordApplyEnvOverrides(&cfg)
	return cfg
}

func discordParseConfigToml(cfg *discordApprovalsConfig, data string) {
	section := ""
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		if section != "[notifications.discord]" {
			continue
		}
		discordApplyConfigLine(cfg, line)
	}
}

func discordApplyConfigLine(cfg *discordApprovalsConfig, line string) {
	eq := strings.Index(line, "=")
	if eq < 0 {
		return
	}
	key := strings.TrimSpace(line[:eq])
	val := strings.TrimSpace(line[eq+1:])
	if i := strings.Index(val, " #"); i >= 0 {
		val = strings.TrimSpace(val[:i])
	}
	val = strings.Trim(val, `"'`)
	switch key {
	case "bot_token":
		cfg.botToken = val
	case "channel":
		cfg.channelID = val
	case "interactive":
		cfg.interactive = strings.TrimSpace(line[eq+1:]) != "false"
	case "approvers":
		cfg.approvers = parseDiscordApprovers(val)
	}
}

func discordApplyEnvOverrides(cfg *discordApprovalsConfig) {
	if v, ok := os.LookupEnv("SSG_DISCORD_BOT_TOKEN"); ok {
		cfg.botToken = v
	}
	if v, ok := os.LookupEnv("SSG_DISCORD_CHANNEL"); ok {
		cfg.channelID = v
	}
	if v, ok := os.LookupEnv("SSG_DISCORD_INTERACTIVE"); ok {
		cfg.interactive = v != "false"
	}
	if v, ok := os.LookupEnv("SSG_DISCORD_APPROVERS"); ok {
		cfg.approvers = parseDiscordApprovers(v)
	}
}

func parseDiscordApprovers(raw string) []string {
	if raw == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	}) {
		id := strings.TrimSpace(part)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (d *DiscordApprovals) isAuthorized(userID string) bool {
	if userID == "" {
		return false
	}
	for _, a := range d.cfg.approvers {
		if a == userID {
			return true
		}
	}
	return false
}

type discordPending struct {
	ID          string `json:"id"`
	RuleID      string `json:"ruleId"`
	RuleMessage string `json:"ruleMessage"`
	Prompt      string `json:"prompt"`
	ToolCall    struct {
		Tool  string         `json:"tool"`
		Input map[string]any `json:"input"`
	} `json:"toolCall"`
}

func (d *DiscordApprovals) pollLoop() {
	t := time.NewTicker(discordPollEvery)
	defer t.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-t.C:
			d.reconcile()
		}
	}
}

func (d *DiscordApprovals) reconcile() {
	list, err := d.fetchPending()
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, p := range list {
		live[p.ID] = true
	}

	toPost, toRetire := d.reconcilePlan(list, live)
	d.reconcilePostCards(toPost)
	d.reconcileRetireCards(toRetire)
}

type discordRetireItem struct{ id, msgID string }

func (d *DiscordApprovals) reconcilePlan(list []discordPending, live map[string]bool) ([]discordPending, []discordRetireItem) {
	d.mu.Lock()
	toPost := []discordPending{}
	for _, p := range list {
		if _, ok := d.posted[p.ID]; !ok {
			toPost = append(toPost, p)
		}
	}
	toRetire := []discordRetireItem{}
	if len(list) < 10 {
		for id, msgID := range d.posted {
			if live[id] {
				continue
			}
			if d.selfResolved[id] {
				delete(d.posted, id)
				delete(d.selfResolved, id)
				continue
			}
			toRetire = append(toRetire, discordRetireItem{id, msgID})
		}
	}
	d.mu.Unlock()
	return toPost, toRetire
}

func (d *DiscordApprovals) reconcilePostCards(toPost []discordPending) {
	for _, p := range toPost {
		msgID, err := d.postCard(p)
		if err != nil {
			discordApprovalsLog("postCard %s: %v", p.ID, err)
			continue
		}
		d.mu.Lock()
		d.posted[p.ID] = msgID
		d.mu.Unlock()
	}
}

func (d *DiscordApprovals) reconcileRetireCards(toRetire []discordRetireItem) {
	for _, r := range toRetire {
		if err := d.editChannelMessage(r.msgID, discordResolvedElsewhereBody()); err != nil {
			discordApprovalsLog("retire %s: %v", r.id, err)
		}
		d.mu.Lock()
		delete(d.posted, r.id)
		d.mu.Unlock()
	}
}

func (d *DiscordApprovals) fetchPending() ([]discordPending, error) {
	req, _ := http.NewRequestWithContext(d.ctx, http.MethodGet, d.baseURL+"/api/json/pending", nil)
	d.addToken(req)
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("pending HTTP %d", resp.StatusCode)
	}
	var out []discordPending
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DiscordApprovals) curToken() string {
	if d.tokenFn != nil {
		return d.tokenFn()
	}
	return d.token
}

func (d *DiscordApprovals) addToken(req *http.Request) {
	if tok := d.curToken(); tok != "" {
		req.Header.Set("X-SigmaShake-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
}

func (d *DiscordApprovals) decide(id, decision, byUser string) (status int) {
	status, _ = d.decideWithReason(id, decision, byUser)
	return status
}

const discordReasonMax = 4096

func (d *DiscordApprovals) decideWithReason(id, decision, byUser string) (status int, reason string) {
	q := url.Values{}
	q.Set("decision", decision)
	if byUser != "" {
		q.Set("by", "discord:"+byUser)
	}
	bridgeActor := "discord:" + byUser
	u := fmt.Sprintf("%s/api/decide/%s?%s", d.baseURL, url.PathEscape(id), q.Encode())
	req, _ := http.NewRequestWithContext(d.ctx, http.MethodPost, u, nil)
	d.addToken(req)
	req.Header.Set(bridgeHeader, bridgeActor)
	resp, err := d.http.Do(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, discordReasonMax))
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusForbidden {
		var refusal struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(body, &refusal)
		reason = refusal.Reason
	}
	return resp.StatusCode, reason
}

func discordRefusalText(status int, reason string) string {
	switch {
	case status == http.StatusForbidden && reason == "not_approver":
		return "You are not an approver for this channel. The approval is still pending."
	case status == http.StatusForbidden:
		return "The daemon refused this decision. The approval is still pending."
	case status == http.StatusNotFound:
		return "This approval was already decided, or it has expired."
	}
	return "The decision was not recorded. The approval is still pending."
}

func (d *DiscordApprovals) interactionFollowup(appID, tok, text string) {
	if appID == "" || tok == "" {
		return
	}
	resp, err := d.botRequest(http.MethodPost, "/webhooks/"+url.PathEscape(appID)+"/"+url.PathEscape(tok), map[string]any{
		"content":          text,
		"flags":            discordFlagEphemeral,
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		discordApprovalsLog("interaction follow-up: %v", err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func (d *DiscordApprovals) botRequest(method, path string, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(d.ctx, method, discordAPIBase+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+d.cfg.botToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SigmaShake-SSG-Approvals (https://sigmashake.com, 1)")
	return d.http.Do(req)
}

func (d *DiscordApprovals) postCard(p discordPending) (string, error) {
	resp, err := d.botRequest(http.MethodPost, "/channels/"+d.cfg.channelID+"/messages", discordCardBody(p, d.cfg))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("post message HTTP %d", resp.StatusCode)
	}
	var m struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return "", err
	}
	return m.ID, nil
}

func (d *DiscordApprovals) editChannelMessage(msgID string, body any) error {
	resp, err := d.botRequest(http.MethodPatch, "/channels/"+d.cfg.channelID+"/messages/"+msgID, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("edit message HTTP %d", resp.StatusCode)
	}
	return nil
}

func (d *DiscordApprovals) interactionCallback(id, tok string, typ int, data any) {
	body := map[string]any{"type": typ}
	if data != nil {
		body["data"] = data
	}
	resp, err := d.botRequest(http.MethodPost, "/interactions/"+id+"/"+tok+"/callback", body)
	if err != nil {
		discordApprovalsLog("interaction ack: %v", err)
		return
	}
	resp.Body.Close()
}

func discordFormatInput(input map[string]any) string {
	pick := func(k string) (string, bool) {
		if v, ok := input[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s, true
			}
		}
		return "", false
	}
	raw := ""
	for _, k := range []string{"command", "cmd", "path", "file_path"} {
		if s, ok := pick(k); ok {
			raw = s
			break
		}
	}
	if raw == "" {
		b, _ := json.Marshal(input)
		raw = string(b)
	}
	if len(raw) > 300 {
		raw = raw[:297] + "..."
	}
	return strings.ReplaceAll(raw, "```", "''' ")
}

func discordCardBody(p discordPending, cfg discordApprovalsConfig) map[string]any {
	fields := []map[string]any{
		{"name": "Tool", "value": discordOrDash(p.ToolCall.Tool), "inline": true},
		{"name": "Rule", "value": discordOrDash(p.RuleID), "inline": true},
		{"name": "Input", "value": "```\n" + discordFormatInput(p.ToolCall.Input) + "\n```"},
	}
	if p.RuleMessage != "" {
		fields = append(fields, map[string]any{"name": "Message", "value": p.RuleMessage})
	}
	if p.Prompt != "" {
		fields = append(fields, map[string]any{"name": "Prompt", "value": p.Prompt})
	}
	body := map[string]any{
		"embeds": []map[string]any{{
			"title":  "⏳ ssg Approval Required",
			"color":  0xf59e0b,
			"fields": fields,
			"footer": map[string]any{"text": "id " + p.ID + " · expires in ~10 min"},
		}},
		"components": []map[string]any{{
			"type": 1,
			"components": []map[string]any{
				{"type": 2, "style": 3, "label": "Approve", "custom_id": discordApprovePfx + p.ID},
				{"type": 2, "style": 4, "label": "Deny", "custom_id": discordDenyPfx + p.ID},
			},
		}},
	}
	if len(cfg.approvers) > 0 {
		ids := cfg.approvers
		if len(ids) > 10 {
			ids = ids[:10]
		}
		mentions := make([]string, len(ids))
		for i, id := range ids {
			mentions[i] = "<@" + id + ">"
		}
		body["content"] = strings.Join(mentions, " ")
		body["allowed_mentions"] = map[string]any{"users": ids}
	}
	return body
}

func discordResolvedBody(p discordPending, decision, approver string) map[string]any {
	allowed := decision == "allow"
	title := "🚫 Denied"
	color := 0xef4444
	if allowed {
		title = "✅ Approved"
		color = 0x22c55e
	}
	return map[string]any{
		"content": "",
		"embeds": []map[string]any{{
			"title":       title,
			"description": "`" + discordOrDash(p.ToolCall.Tool) + "` by " + approver,
			"color":       color,
			"footer":      map[string]any{"text": "id " + p.ID},
		}},
		"components":       []any{},
		"allowed_mentions": map[string]any{"users": []string{}},
	}
}

func discordResolvedElsewhereBody() map[string]any {
	return map[string]any{
		"content": "",
		"embeds": []map[string]any{{
			"title":       "☑️ No longer pending",
			"description": "This approval was resolved in the dashboard.",
			"color":       0x8a8f98,
		}},
		"components":       []any{},
		"allowed_mentions": map[string]any{"users": []string{}},
	}
}

func discordOrDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func discordParseCustomID(customID string) (decision, id string, ok bool) {
	if strings.HasPrefix(customID, discordApprovePfx) {
		if rest := customID[len(discordApprovePfx):]; rest != "" {
			return "allow", rest, true
		}
		return "", "", false
	}
	if strings.HasPrefix(customID, discordDenyPfx) {
		if rest := customID[len(discordDenyPfx):]; rest != "" {
			return "block", rest, true
		}
		return "", "", false
	}
	return "", "", false
}

type gatewayInteraction struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	Token         string `json:"token"`
	Type          int    `json:"type"`
	Data          struct {
		CustomID string `json:"custom_id"`
	} `json:"data"`
	Member struct {
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	} `json:"member"`
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
}

func (d *DiscordApprovals) handleInteraction(i gatewayInteraction) {
	const (
		typeComponent    = 3
		callbackMessage  = 4
		callbackDeferred = 6
		flagEphemeral    = 64
	)
	if i.Type != typeComponent {
		return
	}
	if strings.HasPrefix(i.Data.CustomID, "ssginput:") {
		return
	}
	decision, id, ok := discordParseCustomID(i.Data.CustomID)
	if !ok {
		d.interactionCallback(i.ID, i.Token, callbackDeferred, nil)
		return
	}
	userID, userName := discordInteractionUser(i)
	if !d.isAuthorized(userID) {
		d.interactionCallback(i.ID, i.Token, callbackMessage, map[string]any{
			"content": "⛔ You're not on the SSG approver allowlist, so this decision was ignored. The approval is still pending.",
			"flags":   flagEphemeral,
		})
		discordApprovalsLog("ignored click from non-approver %s (%s)", userName, userID)
		return
	}
	d.interactionCallback(i.ID, i.Token, callbackDeferred, nil)

	d.mu.Lock()
	d.selfResolved[id] = true
	msgID := d.posted[id]
	d.mu.Unlock()

	status, reason := d.decideWithReason(id, decision, userID)
	d.settleInteraction(i, id, decision, userName, msgID, status, reason)
}

func discordInteractionUser(i gatewayInteraction) (userID, userName string) {
	userID = i.Member.User.ID
	userName = i.Member.User.Username
	if userID == "" {
		userID = i.User.ID
		userName = i.User.Username
	}
	if userName == "" {
		userName = "someone"
	}
	return userID, userName
}

func (d *DiscordApprovals) settleInteraction(i gatewayInteraction, id, decision, userName, msgID string, status int, reason string) {
	switch {
	case status == 200:
		if msgID != "" {
			_ = d.editChannelMessage(msgID, discordResolvedBody(discordPending{ID: id}, decision, userName))
		}
		d.mu.Lock()
		delete(d.posted, id)
		delete(d.selfResolved, id)
		d.mu.Unlock()
		discordApprovalsLog("%s %s by %s", decisionWord(decision), id, userName)
	case status == 404:
		if msgID != "" {
			_ = d.editChannelMessage(msgID, discordResolvedElsewhereBody())
		}
		d.mu.Lock()
		delete(d.posted, id)
		delete(d.selfResolved, id)
		d.mu.Unlock()
		d.interactionFollowup(i.ApplicationID, i.Token, discordRefusalText(status, reason))
	default:
		d.mu.Lock()
		delete(d.selfResolved, id)
		d.mu.Unlock()
		d.interactionFollowup(i.ApplicationID, i.Token, discordRefusalText(status, reason))
		discordApprovalsLog("decide %s → status %d (left pending)", id, status)
	}
}

func decisionWord(decision string) string {
	if decision == "allow" {
		return "APPROVED"
	}
	return "DENIED"
}
