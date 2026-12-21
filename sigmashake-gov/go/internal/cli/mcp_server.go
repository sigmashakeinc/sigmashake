package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

func newMcpServerCmd() *cobra.Command {
	var clientFlag, toolsFlag string
	cmd := &cobra.Command{
		Use:   "mcp-server",
		Short: "MCP stdio server — exposes governance evaluation as MCP tools",
		Long: "Model Context Protocol stdio server (Content-Length framing, with legacy newline fallback).\n" +
			"Registered by `ssg init` for MCP hosts (Codex, Codex Desktop, Cursor, Copilot,\n" +
			"Antigravity, ...) so the host calls ssg_evaluate before executing tools.",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runMcpServer(clientFlag, toolsFlag)
		},
	}
	f := cmd.Flags()
	f.StringVar(&clientFlag, "client", "", "client adapter name pinned by ssg init (authoritative when SSG_CLIENT env is dropped by the host)")
	f.StringVar(&toolsFlag, "tools", "", "tool groups to expose (core+onboarding default; fleet/coder/memory/debug require the Bun runtime)")
	return cmd
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func mcpCoreTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name: "ssg_evaluate",
			Description: "Evaluate a tool call against SSG governance rules before execution. " +
				"Call this before any write, execute, read, search, network, or agent operation. " +
				"Returns decision: allow | block | ask | log | force.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool": map[string]any{
						"type":        "string",
						"description": "The tool name being evaluated (e.g. shell, apply_patch, write_to_file)",
					},
					"input": map[string]any{
						"type":                 "object",
						"description":          "The tool input fields (e.g. {command: \"...\"} for shell)",
						"additionalProperties": true,
					},
				},
				"required": []string{"tool", "input"},
			},
		},
		{
			Name: "ssg_check",
			Description: "Scan a file or directory path for rule violations. " +
				"Returns a list of matched rules and their decisions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "File or directory path to scan. Defaults to \".\" (cwd).",
					},
				},
				"required": []string{},
			},
		},
		{
			Name:        "ssg_status",
			Description: "Return SSG governance health status: active rules count, daemon status, client adapter.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			Name:        "ssg_blocked",
			Description: "Return blocked and forced tool calls from this session so they can be surfaced to the user.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"all": map[string]any{
						"type":        "boolean",
						"description": "If true, return all-time blocked commands (default: session only)",
					},
				},
				"required": []string{},
			},
		},
	}
}

type mcpRpcRequest struct {
	JsonRpc string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

var mcpResponseFramed bool

func runMcpServer(clientFlag, toolsFlag string) error {
	mcpResolveClientEnv(clientFlag)

	if os.Getenv("SSG_SESSION_ID") == "" {
		_ = os.Setenv("SSG_SESSION_ID", evalRandomUUID())
	}

	tools, warned := mcpParseToolsFlag(toolsFlag)
	if warned != "" {
		fmt.Fprintf(os.Stderr,
			"[ssg] Warning: tool group(s) %q are not available in the Go build "+
				"(use the Bun runtime: SSG_CLI_RUNTIME=bun ssg mcp-server --tools=%s). Serving core+onboarding tools.\n",
			warned, toolsFlag)
	}

	fmt.Fprintf(os.Stderr, "[ssg] MCP server v%s started (SSG_CLIENT=%s, tools=core+onboarding, %d tools)\n",
		Version, os.Getenv("SSG_CLIENT"), len(tools))

	mcpServeLoop(tools)
	mcpEmitClose()
	return nil
}

func mcpResolveClientEnv(clientFlag string) {
	if os.Getenv("SSG_CLIENT") == "" {
		switch {
		case strings.TrimSpace(clientFlag) != "":
			_ = os.Setenv("SSG_CLIENT", strings.TrimSpace(clientFlag))
		default:
			detected := config.DetectClient()
			if detected == "" {
				detected = "generic"
			}
			_ = os.Setenv("SSG_CLIENT", detected)
		}
	}
}

func mcpServeLoop(tools []mcpToolDef) {
	const maxMsg = 1 << 20
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, framed, code, err := mcpReadRequest(reader, maxMsg)
		mcpResponseFramed = framed
		if err == io.EOF {
			break
		}
		if err != nil {
			if code == 0 {
				code = -32700
			}
			mcpSendError(nil, code, err.Error())
			continue
		}
		if line == "" {
			continue
		}
		mcpHandleLine(line, tools)
	}
}

func mcpReadRequest(r *bufio.Reader, maxMsg int) (string, bool, int, error) {
	first, err := mcpReadHeaderLine(r, maxMsg)
	if err != nil {
		if err == io.EOF {
			return "", false, 0, io.EOF
		}
		return "", false, -32600, err
	}

	line := strings.TrimSpace(first)
	if line == "" {
		return "", false, 0, nil
	}

	if n, ok := mcpParseContentLength(line); ok {
		return mcpReadFramedRequest(r, first, n, maxMsg)
	}

	if len(first) > maxMsg {
		return "", false, -32600, fmt.Errorf("Message too large (> 1 MB)")
	}
	return line, false, 0, nil
}

func mcpReadFramedRequest(r *bufio.Reader, first string, n, maxMsg int) (string, bool, int, error) {
	if n < 0 {
		return "", true, -32600, fmt.Errorf("Invalid Content-Length")
	}
	if code, err := mcpReadFramedHeaders(r, n, len(first), maxMsg); err != nil {
		return "", true, code, err
	}
	if n > maxMsg {
		_, _ = io.CopyN(io.Discard, r, int64(n))
		return "", true, -32600, fmt.Errorf("Message too large (> 1 MB)")
	}
	body := make([]byte, n)
	if _, readErr := io.ReadFull(r, body); readErr != nil {
		return "", true, -32700, fmt.Errorf("Unexpected EOF in MCP body")
	}
	return strings.TrimSpace(string(body)), true, 0, nil
}

func mcpReadFramedHeaders(r *bufio.Reader, n, headerBytes, maxMsg int) (int, error) {
	for {
		h, hErr := mcpReadHeaderLine(r, maxMsg-headerBytes)
		if hErr != nil {
			if hErr == io.EOF {
				return -32700, fmt.Errorf("Unexpected EOF in MCP headers")
			}
			return -32600, hErr
		}
		headerBytes += len(h)
		trimmed := strings.TrimRight(h, "\r\n")
		if trimmed == "" {
			return 0, nil
		}
		if err := mcpCheckRepeatedLength(r, trimmed, n, maxMsg-headerBytes); err != nil {
			return -32600, err
		}
	}
}

func mcpCheckRepeatedLength(r *bufio.Reader, header string, n, maxHeaderBytes int) error {
	next, has := mcpParseContentLength(header)
	if !has {
		return nil
	}
	if next < 0 {
		mcpDiscardFramedRemainder(r, n, maxHeaderBytes)
		return fmt.Errorf("Invalid Content-Length")
	}
	if next != n {
		mcpDiscardFramedRemainder(r, n, maxHeaderBytes)
		return fmt.Errorf("Conflicting Content-Length headers")
	}
	return nil
}

func mcpDiscardFramedRemainder(r *bufio.Reader, bodyLen int, maxHeaderBytes int) {
	for {
		h, err := mcpReadHeaderLine(r, maxHeaderBytes)
		if err != nil {
			return
		}
		if strings.TrimRight(h, "\r\n") == "" {
			break
		}
		maxHeaderBytes -= len(h)
	}
	if bodyLen > 0 {
		_, _ = io.CopyN(io.Discard, r, int64(bodyLen))
	}
}

func mcpReadHeaderLine(r *bufio.Reader, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		return "", fmt.Errorf("Message headers too large (> 1 MB)")
	}
	var out strings.Builder
	for {
		part, err := r.ReadSlice('\n')
		if len(part) > 0 {
			if out.Len()+len(part) > maxBytes {
				return "", fmt.Errorf("Message headers too large (> 1 MB)")
			}
			out.Write(part)
		}
		switch err {
		case nil:
			return out.String(), nil
		case bufio.ErrBufferFull:
			continue
		case io.EOF:
			if out.Len() > 0 {
				return out.String(), nil
			}
			return "", io.EOF
		default:
			return "", err
		}
	}
}

func mcpParseContentLength(line string) (int, bool) {
	key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
	if !ok || !strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		return -1, true
	}
	return n, true
}

func mcpHandleLine(line string, tools []mcpToolDef) {
	var req mcpRpcRequest
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		mcpSendError(nil, -32700, "Parse error")
		return
	}

	switch req.Method {
	case "initialize":
		mcpSendResult(req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "ssg-governance", "version": Version},
		})
	case "notifications/initialized":
	case "tools/list":
		mcpSendResult(req.ID, map[string]any{"tools": tools})
	case "tools/call":
		mcpSendResult(req.ID, mcpHandleToolCall(req.Params))
	case "ping":
		mcpSendResult(req.ID, map[string]any{})
	default:
		if len(req.ID) > 0 && string(req.ID) != "null" {
			mcpSendError(req.ID, -32601, "Method not found: "+req.Method)
		}
	}
}

var mcpTerminalHandlers = map[string]func(json.RawMessage) mcpToolResult{
	"ssg_terminal_spawn":  mcpHandleTerminalSpawn,
	"ssg_terminal_state":  mcpHandleTerminalState,
	"ssg_terminal_accept": mcpHandleTerminalAccept,
}

var mcpProfileHandlers = map[string]func(json.RawMessage) mcpToolResult{
	"ssg_profile":         mcpHandleProfile,
	"ssg_profile_compare": mcpHandleProfileCompare,
}

func mcpHandleGroupedTool(name string, args json.RawMessage) mcpToolResult {
	if h, ok := mcpTerminalHandlers[name]; ok {
		return h(args)
	}
	if h, ok := mcpProfileHandlers[name]; ok {
		return h(args)
	}
	return mcpErrorResult(fmt.Sprintf("Unknown tool: %s", name))
}

func mcpHandleToolCall(params json.RawMessage) mcpToolResult {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return mcpErrorResult("Invalid params: expected {name, arguments}")
	}

	if res, ok := mcpHandleCoreTool(p.Name, p.Arguments); ok {
		return res
	}

	switch p.Name {
	case "ssg_terminal_spawn", "ssg_terminal_state", "ssg_terminal_accept", "ssg_profile", "ssg_profile_compare":
		return mcpHandleGroupedTool(p.Name, p.Arguments)
	case "ssg_audit_export":
		return mcpHandleAuditExport(p.Arguments)
	case "ssg_agent_threads_status":
		return mcpHandleAgentThreadsStatus()
	case "ssg_agent_threads_set":
		return mcpHandleAgentThreadsSet(p.Arguments)
	default:
		return mcpErrorResult(fmt.Sprintf(
			"Unknown tool: %s (this Go build serves core+onboarding; fleet/coder/memory/debug tools need the Bun runtime)",
			p.Name))
	}
}

func mcpHandleCoreTool(name string, args json.RawMessage) (mcpToolResult, bool) {
	switch name {
	case "ssg_evaluate":
		return mcpHandleEvaluate(args), true
	case "ssg_check":
		return mcpHandleCheck(args), true
	case "ssg_status":
		return mcpHandleStatus(), true
	case "ssg_blocked":
		return mcpHandleBlocked(args), true
	case "ssg_onboard":
		return mcpHandleOnboard(args), true
	case "ssg_doctor":
		return mcpHandleDoctor(args), true
	case "ssg_apply_rule":
		return mcpHandleApplyRule(args), true
	case "ssg_rule_status":
		return mcpHandleRuleStatus(args), true
	}
	return mcpToolResult{}, false
}

func mcpHandleEvaluate(args json.RawMessage) mcpToolResult {
	if len(args) == 0 {
		return mcpErrorResult("ssg_evaluate: invalid arguments")
	}
	req, err := wire.Normalize(args)
	if err != nil {
		return mcpErrorResult("ssg_evaluate: invalid tool call: " + err.Error())
	}
	req.SeatRole, req.SeatID = wire.SeatFromProcess(req.Cwd)

	var database *db.DB
	if d, openErr := db.Open(config.DBPath()); openErr == nil {
		database = d
		defer func() {
			_ = database.RotateAuditLog(context.Background())
			_ = database.Close()
		}()
	}
	rules := oneShotEffectiveRules("mcp ssg_evaluate", database, true)

	t0 := time.Now()
	result := evalEvaluate(rules, req, false)

	if result.Decision == wire.Ask {
		var toolInput any
		_ = json.Unmarshal(req.Input, &toolInput)
		if decision, ok := hookAskDashboardWait(
			req.Tool, toolInput, result.RuleID, result.Reason, mcpAskDashboardTimeoutMs(),
		); ok {
			if decision == wire.Allow {
				result.Decision = wire.Allow
				result.Reason = orDefaultMcp(result.Reason, "Approved via SSG dashboard")
			} else {
				result.Decision = wire.Block
				result.Reason = orDefaultMcp(result.Reason, "Denied via SSG dashboard")
			}
		}
	}
	result.DurationNs = time.Since(t0).Nanoseconds()

	if database != nil {
		mcpWriteAudit(database, req, result)
	}

	isError := result.Decision == wire.Block || result.Decision == wire.Force
	return mcpTextResult(mcpFormatEvalResult(result), isError)
}

const (
	mcpAskDashboardDefaultMs = 60_000
	mcpAskDashboardCeilingMs = 300_000
)

func mcpAskDashboardTimeoutMs() int {
	return hookAskDashboardTimeoutMs(mcpAskDashboardDefaultMs, mcpAskDashboardCeilingMs)
}

func orDefaultMcp(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func mcpFormatEvalResult(result *wire.EvalResult) string {
	lines := []string{"decision: " + result.Decision}
	if result.RuleID != "" {
		lines = append(lines, "rule_id: "+result.RuleID)
	}
	if result.Reason != "" {
		lines = append(lines, "reason: "+result.Reason)
	}
	if result.MatchedPattern != "" {
		lines = append(lines, "matched_pattern: "+result.MatchedPattern)
	}
	if result.Substitute != "" {
		lines = append(lines, "substitute: "+result.Substitute)
	}
	lines = append(lines, fmt.Sprintf("duration_ns: %d", result.DurationNs))
	raw, err := json.Marshal(result)
	if err != nil {
		raw = []byte(`{"decision":"block","reason":"Evaluation failed"}`)
	}
	lines = append(lines, "", string(raw))
	return strings.Join(lines, "\n")
}

func mcpWriteAudit(database *db.DB, req *wire.Request, result *wire.EvalResult) {
	source := "mcp"
	entry := db.AuditEntry{
		ID:        evalRandomUUID(),
		Tool:      req.Tool,
		Input:     string(req.Input),
		Decision:  result.Decision,
		Timestamp: time.Now().Unix(),
		Source:    &source,
	}
	if result.RuleID != "" {
		rid := result.RuleID
		entry.RuleID = &rid
	}
	if result.DurationNs > 0 {
		dn := result.DurationNs
		entry.DurationNS = &dn
	}
	if c := os.Getenv("SSG_CLIENT"); c != "" {
		cl := c
		entry.Client = &cl
	}
	_ = database.LogAudit(context.Background(), entry)
}

var mcpCheckCommandOutput = func(ctx context.Context, self, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, self, "check", path)
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "SSG_CLIENT=generic")
	return cmd.CombinedOutput()
}

func mcpHandleCheck(args json.RawMessage) mcpToolResult {
	path := "."
	var a struct {
		Path string `json:"path"`
	}
	if len(args) > 0 && json.Unmarshal(args, &a) == nil && a.Path != "" {
		path = a.Path
	}

	self, err := osExecutable()
	if err != nil {
		return mcpErrorResult("ssg check failed: cannot resolve ssg binary: " + err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, runErr := mcpCheckCommandOutput(ctx, self, path)
	const maxOutput = 1 << 20
	text := string(out)
	if len(text) > maxOutput {
		text = text[:maxOutput] + "\n[output truncated at 1 MB]"
	}
	if strings.TrimSpace(text) == "" {
		text = "No violations found."
	}
	return mcpTextResult(text, runErr != nil)
}

func mcpHandleStatus() mcpToolResult {
	lines := []string{"SSG Governance Status", ""}

	ruleCount := 0
	if d, err := db.Open(config.DBPath()); err == nil {
		if rs, listErr := d.ListRules(context.Background()); listErr == nil {
			ruleCount = len(rs)
		}
		_ = d.Close()
	}
	if ruleCount == 0 {
		ruleCount = len(evalRulesFromFiles(false))
	}
	lines = append(lines, fmt.Sprintf("Rules loaded: %d", ruleCount))

	daemonState, daemonDetail := probeDaemonTri(false)
	switch daemonState {
	case daemonProbeUp:
		lines = append(lines, "Daemon: running")
	case daemonProbeUnclear:
		lines = append(lines, "Daemon: not reachable", "  "+daemonDetail)
	default:
		lines = append(lines, "Daemon: not running")
	}

	client := os.Getenv("SSG_CLIENT")
	if client == "" {
		client = "auto-detect"
	}
	lines = append(lines, "Client adapter: "+client, "SSG version: "+Version)
	return mcpTextResult(strings.Join(lines, "\n"), false)
}

func mcpHandleBlocked(args json.RawMessage) mcpToolResult {
	allTime := false
	var a struct {
		All bool `json:"all"`
	}
	if len(args) > 0 && json.Unmarshal(args, &a) == nil {
		allTime = a.All
	}

	database, err := db.Open(config.DBPath())
	if err != nil {
		return mcpTextResult("[]", false)
	}
	defer func() { _ = database.Close() }()

	query := `SELECT tool, input, COALESCE(rule_id, ''), decision, timestamp
		FROM audit_log WHERE decision IN ('block','force')`
	sqlArgs := []any{}
	if !allTime {
		query += " AND timestamp >= ?"
		sqlArgs = append(sqlArgs, evalSessionStart())
	}
	query += " ORDER BY timestamp DESC LIMIT 100"

	r, qErr := database.SQLDB().QueryContext(context.Background(), query, sqlArgs...)
	if qErr != nil {
		return mcpTextResult("[]", false)
	}
	defer func() { _ = r.Close() }()

	type blockedRow struct {
		Tool      string `json:"tool"`
		Input     string `json:"input"`
		RuleID    string `json:"rule_id,omitempty"`
		Decision  string `json:"decision"`
		Timestamp int64  `json:"timestamp"`
	}
	out := []blockedRow{}
	for r.Next() {
		var row blockedRow
		if scanErr := r.Scan(&row.Tool, &row.Input, &row.RuleID, &row.Decision, &row.Timestamp); scanErr == nil {
			out = append(out, row)
		}
	}
	b, mErr := json.Marshal(out)
	if mErr != nil {
		return mcpTextResult("[]", false)
	}
	return mcpTextResult(string(b), false)
}

func mcpEmitClose() {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return
	}
	defer func() { _ = database.Close() }()
	cwd, _ := os.Getwd()
	payload, _ := json.Marshal(map[string]string{"event": "close", "cwd": cwd})
	source := "cli"
	entry := db.AuditEntry{
		ID:        evalRandomUUID(),
		Tool:      "__session",
		Input:     string(payload),
		Decision:  "allow",
		Timestamp: time.Now().Unix(),
		Source:    &source,
	}
	if c := os.Getenv("SSG_CLIENT"); c != "" {
		cl := c
		entry.Client = &cl
	}
	_ = database.LogAudit(context.Background(), entry)
}

func mcpSendResult(id json.RawMessage, result any) {
	mcpSend(map[string]any{"jsonrpc": "2.0", "id": mcpID(id), "result": result})
}

func mcpSendError(id json.RawMessage, code int, message string) {
	mcpSend(map[string]any{
		"jsonrpc": "2.0",
		"id":      mcpID(id),
		"error":   map[string]any{"code": code, "message": message},
	})
}

func mcpID(id json.RawMessage) any {
	if len(id) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(id, &v); err != nil {
		return nil
	}
	return v
}

func mcpSend(msg map[string]any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if mcpResponseFramed {
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
		return
	}
	fmt.Fprintln(os.Stdout, string(b))
}

func mcpTextResult(text string, isError bool) mcpToolResult {
	return mcpToolResult{Content: []mcpContent{{Type: "text", Text: text}}, IsError: isError}
}

func mcpErrorResult(message string) mcpToolResult {
	return mcpToolResult{Content: []mcpContent{{Type: "text", Text: message}}, IsError: true}
}
