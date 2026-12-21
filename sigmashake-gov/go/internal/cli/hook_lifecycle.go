package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

const lifecycleDefaultPort = 5599

const lifecycleSSGClientEnv = "SSG_CLIENT"

func lifecycleBindClientFlag(cmd *cobra.Command) *cobra.Command {
	var client string
	run := cmd.Run
	cmd.Run = func(cmd *cobra.Command, args []string) {
		if explicit := strings.TrimSpace(client); explicit != "" {
			_ = os.Setenv(lifecycleSSGClientEnv, explicit)
		}
		run(cmd, args)
	}
	cmd.Flags().StringVar(
		&client,
		"client",
		"",
		"explicit audit client attribution (for example codex or codex-desktop)",
	)
	return cmd
}

const lifecycleTokenCharsPerToken = 4

func HookLifecycleChildren() []*cobra.Command {
	return []*cobra.Command{
		newHookPostEvalCmd(),
		newHookHealthCmd(),
		newHookSessionStartCmd(),
		newHookPreCompactCmd(),
		newHookSessionEndCmd(),
		newHookStopCmd(),
		newHookSubagentStopCmd(),
	}
}

func HookLifecycleChild(name string) *cobra.Command {
	switch name {
	case "post-eval":
		return newHookPostEvalCmd()
	case "health":
		return newHookHealthCmd()
	case "session-start":
		return newHookSessionStartCmd()
	case "pre-compact":
		return newHookPreCompactCmd()
	case "session-end":
		return newHookSessionEndCmd()
	case "stop":
		return newHookStopCmd()
	case "subagent-stop":
		return newHookSubagentStopCmd()
	}
	return nil
}

func newHookPostEvalCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "post-eval",
		Short: "PostToolUse — forward tool result to dashboard + fire Navi SFX (best-effort, exits 0)",
		Long: "PostToolUse hook. Reads {tool_use_id, tool_response, tool_name, tool_input, " +
			"duration_ms} from stdin (snake_case and camelCase accepted), estimates output " +
			"tokens from the serialized response length, and POSTs an EvalBurstComplete event " +
			"to the dashboard so the session-graph orb grows from input-only to input+output " +
			"size. Also fires a best-effort Navi SFX cue. post-eval writes one result row " +
			"for each completed test command. Pure best-effort: always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunPostEval()
		},
	})
}

func lifecycleRunPostEval() {
	lifecycleEnsureClient()
	defer osExit(0)

	input := lifecycleReadStdin()
	if strings.TrimSpace(input) == "" {
		return
	}

	var parsed map[string]json.RawMessage
	if err := json.Unmarshal([]byte(input), &parsed); err != nil {
		return
	}

	toolUseID := lifecycleStrField(parsed, "tool_use_id", "toolUseId")
	toolName := lifecycleStrField(parsed, "tool_name", "toolName")

	var durationMs *int64
	if dm, ok := lifecycleNumberField(parsed, "duration_ms", "durationMs"); ok && dm >= 0 {
		v := int64(dm + 0.5)
		durationMs = &v
	}

	var toolInput map[string]json.RawMessage
	rawToolInput := lifecycleRawField(parsed, "tool_input", "toolInput")
	if rawToolInput != nil {
		_ = json.Unmarshal(rawToolInput, &toolInput)
	}

	postEvalRecordOutcome(parsed, toolName, string(rawToolInput))

	postEvalFireSFX(toolName, toolInput)

	if toolUseID == "" {
		return
	}

	payload := map[string]any{
		"ts_ms":         time.Now().UnixMilli(),
		"tool_use_id":   toolUseID,
		"output_tokens": postEvalOutputTokens(parsed),
	}
	if durationMs != nil {
		payload["duration_ms"] = *durationMs
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	servePort := lifecycleServePort()
	notifyURL := fmt.Sprintf("http://127.0.0.1:%d/api/notify-tool-complete", servePort)
	lifecyclePostJSON(notifyURL, body, 250*time.Millisecond)
}

func postEvalFireSFX(toolName string, toolInput map[string]json.RawMessage) {
	if toolName == "" || os.Getenv("SSG_SFX_DISABLED") == "1" {
		return
	}
	sfxPort := os.Getenv("SSG_SFX_PORT")
	if sfxPort == "" {
		sfxPort = "8080"
	}
	params := url.Values{}
	params.Set("tool", toolName)
	if toolInput != nil {
		postEvalSFXParams(params, toolInput)
	}
	sfxURL := fmt.Sprintf("http://127.0.0.1:%s/sfx?%s", sfxPort, params.Encode())
	lifecyclePost(sfxURL, nil, 150*time.Millisecond)
}

func postEvalSFXParams(params url.Values, toolInput map[string]json.RawMessage) {
	if fp := lifecycleStrField(toolInput, "file_path"); fp != "" {
		params.Set("path", lifecycleBaseName(fp))
	}
	for _, f := range [...]struct {
		key, field string
		max        int
	}{{"command", "command", 64}, {"pattern", "pattern", 32}, {"url", "url", 64}, {"query", "query", 64}} {
		if v := lifecycleStrField(toolInput, f.field); v != "" {
			params.Set(f.key, lifecycleClip(v, f.max))
		}
	}
}

func postEvalOutputTokens(parsed map[string]json.RawMessage) int {
	raw := lifecycleRawField(parsed, "tool_response", "toolResponse")
	if raw == nil || string(raw) == "null" {
		return 0
	}
	return lifecycleEstimateTokensFromChars(lifecycleUTF16Len(postEvalSerializeResponse(raw)))
}

func postEvalSerializeResponse(raw json.RawMessage) string {
	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return asString
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	if compact, ok := lifecycleCompactJSON(v); ok {
		return compact
	}
	return string(raw)
}

func newHookHealthCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "health",
		Short: "UserPromptSubmit — verify governance is active (exit 0 healthy / 2 not running)",
		Long: "UserPromptSubmit hook. Verifies governance is active for the current directory: " +
			"the ssg PreToolUse hook must be wired in any merged Claude Code settings layer " +
			"(global / project / project-local) AND at least one governance rule must be " +
			"loadable. Exits 0 silently when healthy; exits 2 with a plain-English notice on " +
			"stderr when governance needs attention.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunHealth()
		},
	})
}

func lifecycleRunHealth() {
	cwd, _ := os.Getwd()

	var issues []string

	if wired, _ := checkHookWiringGo(cwd); !wired {
		if lifecycleAnySettingsFilePresent(cwd) {
			issues = append(issues, "ssg hook not registered — run: ssg init")
		} else {
			issues = append(issues, "Governance is not set up yet — run: ssg init --client=claude-code")
		}
	}

	if count, _ := countRules(cwd); count == 0 {
		issues = append(issues, "No governance rules found — run: ssg init")
	}

	if len(issues) == 0 {
		osExit(0)
	}

	fmt.Fprint(os.Stderr, "\n⚠  SSG governance needs attention:\n\n")
	for _, issue := range issues {
		fmt.Fprintf(os.Stderr, "   • %s\n", issue)
	}
	fmt.Fprint(os.Stderr, "\nRun: ssg init  (then restart Claude Code)\n\n")
	osExit(2)
}

func lifecycleAnySettingsFilePresent(cwd string) bool {
	return config.FindSettingsFile(cwd) != ""
}

func newHookSessionStartCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "session-start",
		Short: "SessionStart — record session open + emit banner & ambient knowledge (exits 0)",
		Long: "SessionStart hook. Records a __session/open audit row, then emits a single stdout " +
			"JSON object combining a user-visible banner (systemMessage with the active-rule " +
			"count + dashboard link, only when the session source is startup, empty or unknown; " +
			"never on resume, clear or compact) and the model-only ambient-knowledge digest " +
			"(hookSpecificOutput.additionalContext from AMBIENT rules, on every source). Self-heals cross-OS " +
			"hook commands in .claude/settings.json. Always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunSessionStart()
		},
	})
}

func lifecycleRunSessionStart() {
	lifecycleEnsureClient()
	defer osExit(0)

	cwdHint := ""
	input := lifecycleReadStdin()
	var sessionID, transcriptPath, source string
	if input != "" {
		var parsed map[string]json.RawMessage
		if json.Unmarshal([]byte(input), &parsed) == nil {
			sessionID = lifecycleStrField(parsed, "session_id", "sessionId")
			cwdHint = lifecycleStrField(parsed, "cwd")
			transcriptPath = lifecycleStrField(parsed, "transcript_path", "transcriptPath")
			source = lifecycleStrField(parsed, "source")
		}
	}

	cwdVal := cwdHint
	if cwdVal == "" {
		cwdVal, _ = os.Getwd()
	}
	inputJSON, _ := json.Marshal(map[string]string{
		"event":           "open",
		"cwd":             cwdVal,
		"transcript_path": transcriptPath,
	})
	lifecycleWriteAuditRow(string(inputJSON), sessionID)

	lifecycleEmitSessionStartOutput(cwdHint, source)
}

func lifecycleSessionStartShowsBanner(source string) bool {
	switch source {
	case "resume", "compact", "clear":
		return false
	}
	return true
}

func lifecycleEmitSessionStartOutput(cwdHint, source string) {
	systemMessage := ""
	if lifecycleSessionStartShowsBanner(source) {
		systemMessage = lifecycleBuildSessionStartBanner(cwdHint)
	}
	additionalContext := lifecycleBuildAmbientContext(cwdHint)

	out := map[string]any{}
	if systemMessage != "" {
		out["systemMessage"] = systemMessage
	}
	if additionalContext != "" {
		out["hookSpecificOutput"] = map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": additionalContext,
		}
	}
	if len(out) == 0 {
		return
	}
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	os.Stdout.Write(b)
}

func lifecycleBuildSessionStartBanner(cwdHint string) string {
	if !lifecycleSessionBannerEnabled(cwdHint) {
		return ""
	}

	ruleCount, known := lifecycleResolveEffectiveRuleCount(cwdHint)

	servePort := lifecycleServePort()
	dashboardURL := fmt.Sprintf("http://127.0.0.1:%d", servePort)

	dashboardUp := lifecycleDashboardUp(dashboardURL, 400*time.Millisecond)
	dashPart := "Dashboard: " + dashboardURL
	if !dashboardUp {
		dashPart = fmt.Sprintf("Dashboard: %s (run: ssg serve)", dashboardURL)
	}

	invalidPart := ""
	startDir := cwdHint
	if startDir == "" {
		startDir, _ = os.Getwd()
	}
	if note := invalidRulesNote(len(invalidRulesFor(startDir))); note != "" {
		invalidPart = " · ⚠ " + note
	}

	if !known {
		return "SSG: governance active · " + dashPart + invalidPart
	}
	if ruleCount == 0 {
		return "SSG: ⚠ NOT enforcing here — 0 rules apply to this directory · run `ssg init` to govern it · " + dashPart + invalidPart
	}
	plural := "s"
	if ruleCount == 1 {
		plural = ""
	}
	return fmt.Sprintf("SSG: %d rule%s active · %s%s", ruleCount, plural, dashPart, invalidPart)
}

func lifecycleResolveEffectiveRuleCount(cwdHint string) (int, bool) {
	dbReadable := false
	if database, err := db.Open(config.DBPath()); err == nil {
		dbReadable = true
		rules, err2 := database.ListRules(context.Background())
		database.Close()
		if err2 == nil && len(rules) > 0 {
			return len(rules), true
		}
	}

	startDir := cwdHint
	if startDir == "" {
		startDir, _ = os.Getwd()
	}
	rulesDir := findRulesDir(startDir)
	if rulesDir != "" {
		fileRules, err := rulesFromFiles(rulesDir)
		if err == nil {
			return len(fileRules), true
		}
		return 0, dbReadable
	}
	return 0, dbReadable
}

func lifecycleBuildAmbientContext(cwdHint string) string {
	startDir := cwdHint
	if startDir == "" {
		startDir, _ = os.Getwd()
	}
	rulesDir := findRulesDir(startDir)
	if rulesDir == "" {
		return ""
	}
	entries, err := loadAmbientEntries(rulesDir)
	if err != nil {
		return ""
	}
	return buildKnowledgeDigestCompact(entries)
}

func lifecycleSessionBannerEnabled(cwdHint string) bool {
	switch os.Getenv("SSG_SESSION_BANNER") {
	case "0":
		return false
	case "1":
		return true
	}

	startDir := cwdHint
	if startDir == "" {
		startDir, _ = os.Getwd()
	}
	rulesDir := findRulesDir(startDir)
	if rulesDir == "" {
		return true
	}
	configPath := filepath.Join(filepath.Dir(rulesDir), "config.toml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		return true
	}
	return lifecycleBannerFromConfig(string(data))
}

func lifecycleBannerFromConfig(data string) bool {
	inHook := false
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inHook = line == "[hook]"
			continue
		}
		if !inHook {
			continue
		}
		eq := strings.Index(line, "=")
		if eq == -1 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if i := strings.Index(val, "#"); i >= 0 {
			val = strings.TrimSpace(val[:i])
		}
		if key == "session_banner" {
			return val != "false"
		}
	}
	return true
}

func newHookPreCompactCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "pre-compact",
		Short: "PreCompact — record session compact event (best-effort, exits 0)",
		Long: "PreCompact lifecycle hook. Reads {session_id, transcript_path} from stdin, writes " +
			"a __session audit row (event='compact'), and notifies the dashboard so it updates " +
			"without waiting for backfill. Always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunLifecycleHook("compact")
		},
	})
}

func newHookSessionEndCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "session-end",
		Short: "SessionEnd — record session end event (best-effort, exits 0)",
		Long: "SessionEnd lifecycle hook. Reads {session_id, transcript_path} from stdin, writes " +
			"a __session audit row (event='end'), and notifies the dashboard. Always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunLifecycleHook("end")
		},
	})
}

func newHookStopCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "stop",
		Short: "Stop — record session stop event (best-effort, exits 0)",
		Long: "Stop lifecycle hook. Reads {session_id, transcript_path} from stdin, writes a " +
			"__session audit row (event='stop'), and notifies the dashboard. Always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunLifecycleHook("stop")
		},
	})
}

func newHookSubagentStopCmd() *cobra.Command {
	return lifecycleBindClientFlag(&cobra.Command{
		Use:   "subagent-stop",
		Short: "SubagentStop — record subagent stop event (best-effort, exits 0)",
		Long: "SubagentStop lifecycle hook. Reads {session_id, transcript_path} from stdin, " +
			"writes a __session audit row (event='subagent-stop'), and notifies the dashboard. " +
			"Always exits 0.",
		Run: func(_ *cobra.Command, _ []string) {
			lifecycleRunLifecycleHook("subagent-stop")
		},
	})
}

func lifecycleRunLifecycleHook(event string) {
	lifecycleEnsureClient()
	defer osExit(0)

	input := lifecycleReadStdin()
	var sessionID, transcriptPath string
	if input != "" {
		var parsed map[string]json.RawMessage
		if json.Unmarshal([]byte(input), &parsed) == nil {
			sessionID = lifecycleStrField(parsed, "session_id", "sessionId")
			transcriptPath = lifecycleStrField(parsed, "transcript_path", "transcriptPath")
		}
	}

	client := lifecycleClient()

	cwdVal, _ := os.Getwd()
	auditPayload := map[string]string{
		"event": event,
		"cwd":   cwdVal,
	}
	if transcriptPath != "" {
		auditPayload["transcript_path"] = transcriptPath
	}
	inputJSON, _ := json.Marshal(auditPayload)
	lifecycleWriteAuditRow(string(inputJSON), sessionID)

	agentID := lifecycleAgentIDFromSessionID(sessionID)
	payload := map[string]any{
		"event":       event,
		"ts_ms":       time.Now().UnixMilli(),
		"client":      client,
		"session_id":  lifecycleNullableString(sessionID),
		"session_key": lifecycleMakeSessionKey(client, agentID),
	}
	if agentID != "" {
		payload["agent_id"] = agentID
	}

	body, err := json.Marshal(map[string]any{"lifecycle": []any{payload}})
	if err != nil {
		return
	}
	servePort := lifecycleServePort()
	notifyURL := fmt.Sprintf("http://127.0.0.1:%d/api/notify-eval", servePort)
	lifecyclePostJSON(notifyURL, body, 250*time.Millisecond)
}

func lifecycleReadStdin() string {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return ""
	}
	return string(data)
}

func lifecycleEnsureClient() {
	if os.Getenv(lifecycleSSGClientEnv) == "" {
		_ = os.Setenv(lifecycleSSGClientEnv, "claude-code")
	}
}

func lifecycleClient() string {
	if c := os.Getenv(lifecycleSSGClientEnv); c != "" {
		return c
	}
	return "claude-code"
}

func lifecycleServePort() int {
	if v := os.Getenv("SSG_SERVE_PORT"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n
		}
	}
	return lifecycleDefaultPort
}

func lifecycleWriteAuditRow(inputJSON, sessionID string) {
	lifecycleWriteAuditRowID(lifecycleNewUUID(), inputJSON, sessionID)
}

func lifecycleWriteAuditRowID(id, inputJSON, sessionID string) {
	database, err := postEvalOpenDB(config.DBPath())
	if err != nil {
		return
	}
	defer database.Close()

	source := "cli"
	client := lifecycleClient()
	zeroDuration := int64(0)
	zeroRules := int64(0)
	entry := db.AuditEntry{
		ID:             id,
		Tool:           "__session",
		Input:          inputJSON,
		Decision:       "allow",
		Timestamp:      time.Now().Unix(),
		DurationNS:     &zeroDuration,
		RulesEvaluated: &zeroRules,
		Source:         &source,
		Client:         &client,
	}
	resolvedSession := sessionID
	if resolvedSession == "" {
		resolvedSession = os.Getenv("SSG_SESSION_ID")
	}
	if resolvedSession != "" {
		entry.SessionID = &resolvedSession
	}
	_ = database.LogAudit(context.Background(), entry)
}

func lifecycleNewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%016x-%016x", time.Now().UnixNano(), time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func lifecycleAgentIDFromSessionID(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	stripped := strings.ReplaceAll(sessionID, "-", "")
	if len(stripped) > 8 {
		stripped = stripped[:8]
	}
	return stripped
}

func lifecycleMakeSessionKey(client, agentID string) string {
	if agentID == "" {
		return client + ":solo"
	}
	return client + ":" + agentID
}

func lifecycleNullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func lifecycleUTF16Len(s string) int {
	return len(utf16.Encode([]rune(s)))
}

func lifecycleCompactJSON(v any) (string, bool) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", false
	}
	return strings.TrimSuffix(buf.String(), "\n"), true
}

func lifecycleEstimateTokensFromChars(charLen int) int {
	if charLen <= 0 {
		return 0
	}
	return (charLen + lifecycleTokenCharsPerToken/2) / lifecycleTokenCharsPerToken
}

func lifecycleReadDashboardToken() string {
	data, err := config.ReadDashboardTokenFileOnlyRaw()
	if err != nil {
		return ""
	}
	var parsed struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(data, &parsed) != nil {
		return ""
	}
	return parsed.Token
}

func lifecycleSetHookAuth(headers map[string]string) {
	delete(headers, config.HookKeyHeader)
	delete(headers, config.OwnerTokenHeader)
	if name, value := config.HookAuthHeader(); name != "" {
		headers[name] = value
	}
}

func lifecyclePostJSON(targetURL string, body []byte, timeout time.Duration) {
	lifecyclePostJSONHeaders(targetURL, body, nil, timeout)
}

func lifecyclePostJSONHeaders(targetURL string, body []byte, extra map[string]string, timeout time.Duration) {
	headers := map[string]string{}
	for k, v := range extra {
		headers[k] = v
	}
	headers["Content-Type"] = "application/json"
	lifecycleSetHookAuth(headers)
	lifecyclePostWithHeaders(targetURL, body, headers, timeout)
}

func lifecyclePost(targetURL string, body []byte, timeout time.Duration) {
	lifecyclePostWithHeaders(targetURL, body, nil, timeout)
}

func lifecyclePostWithHeaders(targetURL string, body []byte, headers map[string]string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, rdr)
	if err != nil {
		return
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func lifecycleDashboardUp(dashboardURL string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dashboardURL+"/api/health", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func lifecycleStrField(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

func lifecycleNumberField(m map[string]json.RawMessage, keys ...string) (float64, bool) {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var n float64
		if json.Unmarshal(raw, &n) == nil {
			return n, true
		}
	}
	return 0, false
}

func lifecycleRawField(m map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			return raw
		}
	}
	return nil
}

func lifecycleBaseName(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func lifecycleClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
