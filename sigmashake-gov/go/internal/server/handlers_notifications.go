package server

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"strings"
	"time"
)

func (r *Router) registerNotifications() {
	r.mux.HandleFunc("GET /api/json/notifications/config", r.handleNotificationsConfigGet)
	r.mux.HandleFunc("POST /api/json/notifications/config", r.handleNotificationsConfigPost)
	r.mux.HandleFunc("POST /api/json/notifications/test", r.handleNotificationsTest)
	r.mux.HandleFunc("POST /api/json/notifications/restart-listener", r.handleNotificationsRestartListener)
	r.mux.HandleFunc("POST /api/notify-desktop-update", r.handleNotifyDesktopUpdate)
}

type notifFileState struct {
	platforms   []string
	slackBot    string
	slackApp    string
	slackChan   string
	slackInter  bool
	slackAppr   []string
	discordHook string
}

func notifReadFileState(configPath string) notifFileState {
	st := notifFileState{slackInter: true}

	f, err := os.Open(configPath)
	if err == nil {
		defer func() { _ = f.Close() }()
		notifScanConfigFile(&st, f)
	}

	notifApplyEnvOverrides(&st)
	return st
}

func notifScanConfigFile(st *notifFileState, f *os.File) {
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
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := notifUnquote(line[eq+1:])
		notifApplyKey(st, cur, key, val, line[eq+1:])
	}
}

func notifApplyKey(st *notifFileState, cur, key, val, rawVal string) {
	switch cur {
	case "notifications":
		if key == "platforms" {
			st.platforms = notifParsePlatforms(val)
		}
	case "notifications.slack":
		notifApplySlackKey(st, key, val, rawVal)
	case "notifications.discord":
		if key == "webhook_url" {
			st.discordHook = val
		}
	}
}

func notifApplySlackKey(st *notifFileState, key, val, rawVal string) {
	switch key {
	case "bot_token":
		st.slackBot = val
	case "app_token":
		st.slackApp = val
	case "channel":
		st.slackChan = val
	case "interactive":
		st.slackInter = strings.TrimSpace(rawVal) != "false"
	case "approvers":
		st.slackAppr = notifParseApprovers(val)
	}
}

func notifApplyEnvOverrides(st *notifFileState) {
	if v, ok := os.LookupEnv("SSG_SLACK_BOT_TOKEN"); ok {
		st.slackBot = v
	}
	if v, ok := os.LookupEnv("SSG_SLACK_APP_TOKEN"); ok {
		st.slackApp = v
	}
	if v, ok := os.LookupEnv("SSG_SLACK_CHANNEL"); ok {
		st.slackChan = v
	}
	if v, ok := os.LookupEnv("SSG_SLACK_INTERACTIVE"); ok {
		st.slackInter = v != "false"
	}
	if v, ok := os.LookupEnv("SSG_SLACK_APPROVERS"); ok {
		st.slackAppr = notifParseApprovers(v)
	}
	if v, ok := os.LookupEnv("SSG_DISCORD_WEBHOOK_URL"); ok {
		st.discordHook = v
	}
	if v, ok := os.LookupEnv("SSG_NOTIFY_PLATFORMS"); ok {
		st.platforms = notifParsePlatforms(v)
	}
}

func notifUnquote(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		if j := strings.IndexByte(v[1:], v[0]); j >= 0 {
			return v[1 : 1+j]
		}
	}
	if i := strings.IndexByte(v, '#'); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimSpace(v)
	v = strings.Trim(v, `"'`)
	return v
}

func notifParsePlatforms(raw string) []string {
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		s := strings.ToLower(strings.TrimSpace(p))
		if s == "slack" || s == "discord" {
			out = append(out, s)
		}
	}
	return out
}

func notifParseApprovers(raw string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		id := strings.TrimSpace(p)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func notifWriteConfig(configPath string, st notifFileState, slackEnabled, discordEnabled bool) error {
	var existing string
	if data, err := os.ReadFile(configPath); err == nil {
		existing = string(data)
	}

	kept := notifKeepUnmanagedLines(existing)
	blocks := notifManagedBlocks(st, slackEnabled, discordEnabled)

	base := strings.TrimRight(strings.Join(kept, "\n"), " \t\r\n")
	tail := strings.Join(blocks, "\n\n")
	out := tail + "\n"
	if base != "" {
		out = base + "\n\n" + tail + "\n"
	}
	return evalModeAtomicWrite(configPath, out)
}

func notifKeepUnmanagedLines(existing string) []string {
	managed := map[string]bool{
		"[notifications]":         true,
		"[notifications.slack]":   true,
		"[notifications.discord]": true,
	}
	kept := []string{}
	dropping := false
	for _, line := range strings.Split(existing, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			dropping = managed[t]
		}
		if !dropping {
			kept = append(kept, line)
		}
	}
	return kept
}

func notifManagedBlocks(st notifFileState, slackEnabled, discordEnabled bool) []string {
	platforms := []string{}
	if slackEnabled {
		platforms = append(platforms, "slack")
	}
	if discordEnabled {
		platforms = append(platforms, "discord")
	}

	blocks := []string{"[notifications]\nplatforms = \"" + strings.Join(platforms, ",") + "\""}
	if st.slackBot != "" || st.slackApp != "" || st.slackChan != "" || len(st.slackAppr) > 0 {
		interactive := "false"
		if st.slackInter {
			interactive = "true"
		}
		blocks = append(blocks, strings.Join([]string{
			"[notifications.slack]",
			`bot_token = "` + notifTomlEscape(st.slackBot) + `"`,
			`app_token = "` + notifTomlEscape(st.slackApp) + `"`,
			`channel = "` + notifTomlEscape(st.slackChan) + `"`,
			"interactive = " + interactive,
			`approvers = "` + notifTomlEscape(strings.Join(st.slackAppr, ",")) + `"`,
		}, "\n"))
	}
	if st.discordHook != "" {
		blocks = append(blocks, "[notifications.discord]\nwebhook_url = \""+notifTomlEscape(st.discordHook)+"\"")
	}
	return blocks
}

func notifTomlEscape(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}

func notifRedact(st notifFileState) map[string]any {
	hasBot := strings.HasPrefix(st.slackBot, "xoxb-")
	hasApp := strings.HasPrefix(st.slackApp, "xapp-")
	hasHook := strings.HasPrefix(st.discordHook, "https://")
	return map[string]any{
		"platforms": st.platforms,
		"slack": map[string]any{
			"configured":  hasBot && st.slackChan != "",
			"hasBotToken": hasBot,
			"hasAppToken": hasApp,
			"channel":     st.slackChan,
			"interactive": st.slackInter,
			"approvers":   st.slackAppr,
		},
		"discord":  map[string]any{"configured": hasHook, "hasWebhook": hasHook},
		"listener": notifListenerBody("", ""),
		"env":      notifEnvPresence(),
	}
}

const notifListenerReason = "socket_mode_not_implemented"

func notifListenerBody(bridgeState, bridgeDetail string) map[string]any {
	body := map[string]any{
		"interactive": false,
		"connected":   false,
		"reason":      notifListenerReason,
	}
	if bridgeState != "" {
		body["bridgeState"] = bridgeState
	}
	if bridgeDetail != "" {
		body["bridgeDetail"] = bridgeDetail
	}
	return body
}

func (r *Router) slackListenerStatus() map[string]any {
	return r.slackListenerStatusCtx(context.Background())
}

func (r *Router) slackListenerStatusCtx(ctx context.Context) map[string]any {
	if r == nil || r.chatbridge == nil {
		return notifListenerBody("", "")
	}
	r.chatbridge.waitBootStart(ctx)
	for _, row := range r.chatbridge.connectorRows() {
		if row.Name == "slack" {
			return notifListenerBody(row.State, row.Detail)
		}
	}
	return notifListenerBody("", "")
}

func notifEnvPresence() map[string]bool {
	has := func(k string) bool { _, ok := os.LookupEnv(k); return ok }
	return map[string]bool{
		"platforms":         has("SSG_NOTIFY_PLATFORMS"),
		"slackBotToken":     has("SSG_SLACK_BOT_TOKEN"),
		"slackAppToken":     has("SSG_SLACK_APP_TOKEN"),
		"slackChannel":      has("SSG_SLACK_CHANNEL"),
		"slackInteractive":  has("SSG_SLACK_INTERACTIVE"),
		"slackApprovers":    has("SSG_SLACK_APPROVERS"),
		"discordWebhookUrl": has("SSG_DISCORD_WEBHOOK_URL"),
	}
}

func (r *Router) handleNotificationsConfigGet(w http.ResponseWriter, req *http.Request) {
	st := notifReadFileState(evalModeDashboardConfigPath())
	resp := notifRedact(st)
	resp["listener"] = r.slackListenerStatusCtx(req.Context())
	writeJSON(w, http.StatusOK, resp)
}

type notifConfigPostBody struct {
	Platforms []string            `json:"platforms"`
	Slack     *notifSlackPostBody `json:"slack"`
	Discord   *struct {
		WebhookURL *string `json:"webhookUrl"`
	} `json:"discord"`
}

type notifSlackPostBody struct {
	BotToken    *string  `json:"botToken"`
	AppToken    *string  `json:"appToken"`
	Channel     *string  `json:"channel"`
	Interactive *bool    `json:"interactive"`
	Approvers   []string `json:"approvers"`
}

func (r *Router) handleNotificationsConfigPost(w http.ResponseWriter, req *http.Request) {
	var body notifConfigPostBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	cfgPath := evalModeDashboardConfigPath()
	cur := notifReadFileState(cfgPath)
	next := cur

	if body.Slack != nil {
		notifMergeSlack(&next, body.Slack)
	}
	if body.Discord != nil {
		if v := strTrim(body.Discord.WebhookURL); v != "" {
			next.discordHook = v
		}
	}

	slackEnabled, discordEnabled := notifEnabledPlatforms(body.Platforms, next)
	if msg := notifPlatformError(next, slackEnabled, discordEnabled); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	if err := notifWriteConfig(cfgPath, next, slackEnabled, discordEnabled); err != nil {
		writeError(w, http.StatusInternalServerError, "persist failed: "+err.Error())
		return
	}
	next.platforms = notifReadFileState(cfgPath).platforms
	resp := notifRedact(next)
	resp["listener"] = r.slackListenerStatusCtx(req.Context())
	resp["ok"] = true
	writeJSON(w, http.StatusOK, resp)
}

func notifMergeSlack(next *notifFileState, s *notifSlackPostBody) {
	if v := strTrim(s.BotToken); v != "" {
		next.slackBot = v
	}
	if v := strTrim(s.AppToken); v != "" {
		next.slackApp = v
	}
	if s.Channel != nil {
		next.slackChan = strings.TrimSpace(*s.Channel)
	}
	if s.Interactive != nil {
		next.slackInter = *s.Interactive
	}
	if s.Approvers != nil {
		next.slackAppr = notifNormalizeApprovers(s.Approvers)
	}
}

func notifEnabledPlatforms(platforms []string, next notifFileState) (slackEnabled, discordEnabled bool) {
	if platforms == nil {
		return strings.HasPrefix(next.slackBot, "xoxb-") && next.slackChan != "",
			strings.HasPrefix(next.discordHook, "https://")
	}
	for _, p := range platforms {
		if p == "slack" {
			slackEnabled = true
		}
		if p == "discord" {
			discordEnabled = true
		}
	}
	return slackEnabled, discordEnabled
}

func notifPlatformError(next notifFileState, slackEnabled, discordEnabled bool) string {
	if slackEnabled && (!strings.HasPrefix(next.slackBot, "xoxb-") || next.slackChan == "") {
		return "Slack requires a bot token (xoxb-…) and a channel"
	}
	if discordEnabled && !strings.HasPrefix(next.discordHook, "https://") {
		return "Discord requires an https:// webhook URL"
	}
	return ""
}

func (r *Router) handleNotificationsRestartListener(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"listener": r.slackListenerStatusCtx(req.Context()),
		"note":     "Go daemon delivers Slack and Discord-webhook messages but hosts no Socket-Mode listener; interactive approve/deny runs under the TypeScript `ssg serve`.",
	})
}

func strTrim(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func notifNormalizeApprovers(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		id := strings.TrimSpace(s)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (r *Router) handleNotifyDesktopUpdate(w http.ResponseWriter, req *http.Request) {
	const maxHash = 128
	const maxVersion = 64

	if r.isStoreManaged() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	var body struct {
		Hash    string `json:"hash"`
		Version string `json:"version"`
	}
	_ = readJSONBody(req, &body)

	hash := strings.TrimSpace(body.Hash)
	version := strings.TrimSpace(body.Version)
	if hash != "" && len(hash) <= maxHash && version != "" && len(version) <= maxVersion {
		r.hub.Broadcast("desktop-update-ready", map[string]any{
			"hash":    hash,
			"version": version,
			"ts_ms":   time.Now().UnixMilli(),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
