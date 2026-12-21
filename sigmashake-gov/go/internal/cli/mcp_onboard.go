package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/rulewatch"
)

func mcpOnboardingTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name: "ssg_onboard",
			Description: "One-shot project setup for SigmaShake. Initializes the .sigmashake/ " +
				"config directory, " +
				"optionally skips Hub ruleset install, " +
				"runs lint to verify everything is correct, and returns a health summary. " +
				"Call this first whenever a user wants to set up SigmaShake governance on a project.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_path": map[string]any{
						"type":        "string",
						"description": "Absolute path to the project root. Defaults to the current working directory.",
					},
					"preset": map[string]any{
						"type": "string",
						"enum": []string{"minimal", "security", "strict"},
						"description": "Starter ruleset preset. \"security\" (default) includes destructive-command " +
							"blocking + secret file protection. \"minimal\" is the lightest starter. " +
							"\"strict\" adds deploy approval gates. Go init scaffolds the " +
							"security starter plus preset files on disk. " +
							"The preset arg is accepted for agent-schema parity.",
					},
					"client": map[string]any{
						"type": "string",
						"enum": mcpOnboardClientIDs,
						"description": "AI client adapter to configure. Auto-detected if omitted. " +
							"Set to \"claude-code\" for Claude Code, \"antigravity\" for Antigravity, " +
							"\"grok\" for Grok Build, or \"grok-bot\" for Grok Bot.",
					},
					"skip_hub": map[string]any{
						"type": "boolean",
						"description": "If true, skip Hub ruleset installation (only init config + starter rules). " +
							"Useful if the user wants to configure rulesets manually.",
					},
				},
				"required": []string{},
			},
		},
		{
			Name: "ssg_doctor",
			Description: "Run a comprehensive SigmaShake health check and return structured diagnostics. " +
				"Checks: ssg version, local rules presence, database status, daemon status, " +
				"client adapter configuration. " +
				"Use this to diagnose why SSG is not working, or to verify a setup is complete. " +
				"Returns a list of checks with status (ok/warn/fail) and suggested fixes.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
		{
			Name: "ssg_apply_rule",
			Description: "Trusted channel to author a project .rules file while eval stays ON. " +
				"Validates DSL + sealed-kernel invariants, writes only under .sigmashake/rules/, " +
				"reconciles into SQLite, and returns {ok,live,rule_id,applied_ms}. " +
				"Raw Write/Edit of .sigmashake/rules/ and `ssg rule sync` stay DENY for agents — use this instead. " +
				"Requires an already-initialized project (ssg init -y).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content": map[string]any{
						"type":        "string",
						"description": "Full .rules DSL body to write.",
					},
					"filename": map[string]any{
						"type":        "string",
						"description": "Destination filename under .sigmashake/rules/ (must end in .rules).",
					},
					"project_path": map[string]any{
						"type":        "string",
						"description": "Absolute project root. Defaults to cwd.",
					},
				},
				"required": []string{"content", "filename"},
			},
		},
		{
			Name: "ssg_rule_status",
			Description: "Instant rules liveness without the Web UI. Returns mode, live_count, files, " +
				"last_applied_unix_ms, and pending_file_mtime.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []string{},
			},
		},
	}
}

func mcpAdvertisedTools() []mcpToolDef {
	out := mcpCoreTools()
	out = append(out, mcpOnboardingTools()...)
	out = append(out, mcpTerminalTools()...)
	out = append(out, mcpAgentThreadsTools()...)
	out = append(out, mcpAuditExportTools()...)
	out = append(out, mcpProfileTools()...)
	return out
}

func mcpParseToolsFlag(toolsFlag string) (tools []mcpToolDef, warned string) {
	tools = mcpAdvertisedTools()
	raw := strings.TrimSpace(toolsFlag)
	if raw == "" || raw == "core" || raw == "onboarding" || raw == "core,onboarding" || raw == "onboarding,core" {
		return tools, ""
	}
	var unknown []string
	for _, part := range strings.Split(raw, ",") {
		g := strings.TrimSpace(strings.ToLower(part))
		switch g {
		case "", "core", "onboarding":
		default:
			unknown = append(unknown, g)
		}
	}
	if len(unknown) > 0 {
		warned = strings.Join(unknown, ",")
	}
	return tools, warned
}

var mcpOnboardClientIDs = []string{
	"claude-code", "antigravity", "codex", "generic", "grok", "grok-bot",
}

func mcpOnboardClientAllowed(id string) bool {
	for _, c := range mcpOnboardClientIDs {
		if c == id {
			return true
		}
	}
	return false
}

func mcpHandleOnboard(args json.RawMessage) mcpToolResult {
	a, msg := mcpOnboardParseArgs(args)
	if msg != "" {
		return mcpErrorResult(msg)
	}

	projectPath, msg := mcpOnboardResolvePath(a.ProjectPath)
	if msg != "" {
		return mcpErrorResult(msg)
	}

	preset, clientFlag, msg := mcpOnboardCheckInputs(a.Preset, a.Client, projectPath)
	if msg != "" {
		return mcpErrorResult(msg)
	}

	lines := []string{fmt.Sprintf("SigmaShake Onboarding — %s\n", projectPath)}
	lines = append(lines, mcpOnboardPresetLine(preset))
	lines = append(lines, "")

	restoreWd, msg := mcpOnboardEnterProject(projectPath)
	if msg != "" {
		return mcpErrorResult(msg)
	}
	defer restoreWd()

	f := mcpOnboardInitFlags(a.SkipHub, clientFlag)

	initLines, msg := mcpOnboardInitLines(projectPath, f)
	if msg != "" {
		return mcpErrorResult(msg)
	}
	lines = append(lines, initLines...)
	lines = append(lines, mcpOnboardHubLines(a.SkipHub)...)
	lines = append(lines, mcpOnboardLintLines()...)
	lines = append(lines, mcpOnboardSummaryLines()...)
	return mcpTextResult(strings.Join(lines, "\n"), false)
}

func mcpOnboardPresetLine(preset string) string {
	return "Preset: " + preset + " (Go scaffold writes the security starter + preset files on disk)"
}

type mcpOnboardArgs struct {
	ProjectPath string `json:"project_path"`
	Preset      string `json:"preset"`
	Client      string `json:"client"`
	SkipHub     bool   `json:"skip_hub"`
}

func mcpOnboardParseArgs(args json.RawMessage) (mcpOnboardArgs, string) {
	var a mcpOnboardArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return a, "ssg_onboard: invalid arguments: " + err.Error()
		}
	}
	return a, ""
}

func mcpOnboardResolvePath(raw string) (string, string) {
	projectPath := strings.TrimSpace(raw)
	if projectPath == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", "ssg_onboard: cannot resolve cwd: " + err.Error()
		}
		return cwd, ""
	}
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return "", "ssg_onboard: cannot resolve project_path: " + err.Error()
	}
	return abs, ""
}

func mcpOnboardCheckInputs(presetRaw, clientRaw, projectPath string) (preset, clientFlag, msg string) {
	preset = strings.TrimSpace(presetRaw)
	if preset == "" {
		preset = "security"
	}
	switch preset {
	case "minimal", "security", "strict":
	default:
		return "", "", fmt.Sprintf(
			`Invalid preset %q. Valid presets: minimal, security, strict`, preset)
	}

	clientFlag = strings.TrimSpace(clientRaw)
	if clientFlag != "" && !mcpOnboardClientAllowed(clientFlag) {
		return "", "", fmt.Sprintf(
			`Invalid client %q. Valid clients: %s`,
			clientFlag, strings.Join(mcpOnboardClientIDs, ", "))
	}

	if st, err := os.Stat(projectPath); err != nil || !st.IsDir() {
		return "", "", "Project path does not exist: " + projectPath
	}

	return preset, clientFlag, ""
}

func mcpOnboardEnterProject(projectPath string) (func(), string) {
	oldWd, wdErr := os.Getwd()
	if wdErr != nil {
		return nil, "ssg_onboard: cannot read cwd: " + wdErr.Error()
	}
	if err := os.Chdir(projectPath); err != nil {
		return nil, "ssg_onboard: cannot chdir to project: " + err.Error()
	}
	return func() { _ = os.Chdir(oldWd) }, ""
}

func mcpOnboardInitLines(projectPath string, f *initFlags) ([]string, string) {
	lines := []string{"Initializing .sigmashake/"}
	initErr := runInit(nil, f)
	if initErr != nil {
		msg := strings.TrimSpace(initErr.Error())
		first := msg
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			first = msg[:i]
		}
		lines = append(lines, "  ! ssg init: "+first)
	} else {
		rulesDir := filepath.Join(projectPath, ".sigmashake", "rules")
		if st, err := os.Stat(rulesDir); err == nil && st.IsDir() {
			lines = append(lines, "  + .sigmashake/rules ready")
		} else {
			lines = append(lines, "  + Config files ready")
		}
	}
	return append(lines, ""), ""
}

func mcpOnboardHubLines(skipHub bool) []string {
	if skipHub {
		return []string{"Hub Rulesets", "  Skipped (skip_hub=true).", ""}
	}
	return []string{
		"Hub Rulesets",
		"  Smart detection ran with init (best-effort; Hub pull may be a no-op until stack detection is fully ported).",
		"",
	}
}

func mcpOnboardLintLines() []string {
	lines := []string{"Validation"}
	var lintBuf bytes.Buffer
	lintErr := runLint(&lintBuf, &lintBuf, nil, false)
	if lintErr == nil {
		lines = append(lines, "  + All rules pass lint checks")
	} else {
		lintOut := strings.TrimSpace(lintBuf.String())
		if lintOut == "" {
			lintOut = lintErr.Error()
		}
		indented := make([]string, 0)
		for _, l := range strings.Split(lintOut, "\n") {
			indented = append(indented, "    "+l)
		}
		lines = append(lines, "  ! Lint warnings:\n"+strings.Join(indented, "\n"))
	}
	return append(lines, "")
}

func mcpOnboardSummaryLines() []string {
	checks := mcpCollectDoctorChecks()
	failCount, warnCount := 0, 0
	for _, c := range checks {
		switch c.Status {
		case "fail":
			failCount++
		case "warn":
			warnCount++
		}
	}
	var lines []string
	if failCount > 0 {
		lines = append(lines, "Health Check")
		for _, c := range checks {
			if c.Status != "fail" {
				continue
			}
			lines = append(lines, fmt.Sprintf("  x %s: %s", c.Name, c.Detail))
			if c.Fix != "" {
				lines = append(lines, "    Fix: "+c.Fix)
			}
		}
		lines = append(lines, "")
	}

	lines = append(lines, "---------------------------------")
	if failCount == 0 {
		lines = append(lines, "+ SigmaShake is ready!")
	} else {
		lines = append(lines, fmt.Sprintf("! Setup complete with %d issue(s) to address", failCount))
	}
	lines = append(lines, "")
	lines = append(lines, "Next steps:")
	lines = append(lines, "  * ssg_doctor        — full health check")
	lines = append(lines, "  * ssg_apply_rule    — author project rules while eval stays ON")
	lines = append(lines, "  * ssg_rule_status   — confirm rules are live (no dashboard required)")
	if warnCount > 0 {
		lines = append(lines, "")
		lines = append(lines, fmt.Sprintf("Note: %d warning(s) — run ssg_doctor for details", warnCount))
	}
	return lines
}

func mcpHandleDoctor(_ json.RawMessage) mcpToolResult {
	checks := mcpCollectDoctorChecks()
	return mcpTextResult(mcpFormatDoctorReport(checks), false)
}

func mcpCollectDoctorChecks() []doctorCheck {
	cwd, _ := os.Getwd()
	checks := []doctorCheck{
		{
			Name:   "Version",
			Status: "ok",
			Detail: fmt.Sprintf("ssg v%s on %s/%s (Go)", Version, runtime.GOOS, runtime.GOARCH),
		},
	}

	rulesDir := findRulesDir(cwd)
	if rulesDir == "" {
		rulesDir = filepath.Join(cwd, ".sigmashake", "rules")
	}
	localCount := doctorCountRuleFiles(rulesDir)
	checks = append(checks, doctorCheck{
		Name: "Rules (local)", Status: doctorOkWarn(localCount > 0),
		Detail: fmt.Sprintf("%d %s in %s", localCount, doctorPlural("file", localCount), rulesDir),
		Fix:    doctorFixIf(localCount == 0, "Run: ssg_onboard or ssg init -y"),
	})

	daemonState, daemonDetail := probeDaemonTri(false)
	switch daemonState {
	case daemonProbeUp:
		checks = append(checks, doctorCheck{
			Name: "Daemon", Status: "ok", Detail: "Eval daemon reachable",
		})
	case daemonProbeUnclear:
		checks = append(checks, doctorCheck{
			Name: "Daemon", Status: "warn",
			Detail: daemonDetail,
			Fix:    "Do not start a second daemon; run: ssg daemon --status",
		})
	default:
		checks = append(checks, doctorCheck{
			Name: "Daemon", Status: "warn",
			Detail: "Eval daemon not running",
			Fix:    "Run: ssg daemon",
		})
	}

	client := os.Getenv("SSG_CLIENT")
	if client == "" {
		client = config.DetectClient()
		if client == "" {
			client = "generic"
		}
	}
	checks = append(checks, doctorCheck{
		Name: "Client adapter", Status: "ok",
		Detail: "SSG_CLIENT=" + client,
	})

	return checks
}

func mcpHandleApplyRule(args json.RawMessage) mcpToolResult {
	in, refusal := mcpApplyRulePrepare(args)
	if refusal != nil {
		return *refusal
	}
	content, clean, rulesDir, parsed := in.content, in.clean, in.rulesDir, in.parsed

	dest := filepath.Join(rulesDir, clean)

	database, err := db.Open(config.DBPath())
	if err != nil {
		return mcpApplyRuleJSON(false, false, parsed[0].ID, 0, "cannot open rules DB: "+err.Error(),
			"Ensure ~/.sigmashake is writable, then retry ssg_apply_rule")
	}
	defer func() { _ = database.Close() }()
	live, lerr := database.ListRules(context.Background())
	if lerr != nil {
		return mcpApplyRuleJSON(false, false, parsed[0].ID, 0, "cannot read the live rules: "+lerr.Error(),
			"Ensure ~/.sigmashake is readable, then retry ssg_apply_rule")
	}

	if bad, id := mcpApplyRuleRegression(dest, rulesDir, parsed, live); bad != "" {
		return mcpApplyRuleJSON(false, false, id, 0, bad,
			"Stage a *.rules.staged proposal for the rule inbox instead: write it to .sigmashake/staged-rules/ "+
				"(or shared/agent-config/staged-rules/) and ask the user to install it with 'Install & sync' in the SS Terminal rule inbox")
	}

	t0 := time.Now()
	if err := os.WriteFile(dest, []byte(content+"\n"), 0o644); err != nil {
		return mcpApplyRuleJSON(false, false, "", 0, "write failed: "+err.Error(),
			"Check filesystem permissions on .sigmashake/rules/")
	}

	res, rerr := rulesync.Reconcile(database, []string{rulesDir, rulesync.PolicyUserRulesDir()})
	if rerr != nil {
		return mcpApplyRuleJSON(false, false, parsed[0].ID, 0, "reconcile failed: "+rerr.Error(),
			"Retry ssg_apply_rule; if the daemon is down start it with: ssg daemon")
	}
	appliedMs := time.Since(t0).Milliseconds()
	if appliedMs == 0 {
		appliedMs = 1
	}
	ruleID := parsed[0].ID
	if len(res.Rejected) > 0 {
		return mcpApplyRuleJSON(false, false, ruleID, appliedMs, strings.Join(res.Rejected, "; "),
			"Rule rejected by sealed-kernel checks — adjust decision/patterns")
	}
	return mcpApplyRuleJSON(true, true, ruleID, appliedMs, "", "")
}

type mcpApplyRuleInput struct {
	content  string
	clean    string
	rulesDir string
	parsed   []rules.ParsedRule
}

func mcpApplyRulePrepare(args json.RawMessage) (mcpApplyRuleInput, *mcpToolResult) {
	var in mcpApplyRuleInput
	content, clean, projectArg, refusal := mcpApplyRuleReadArgs(args)
	if refusal != nil {
		return in, refusal
	}
	projectPath, refusal := mcpApplyRuleProjectPath(projectArg)
	if refusal != nil {
		return in, refusal
	}
	rulesDir, refusal := mcpApplyRuleProjectRulesDir(projectPath)
	if refusal != nil {
		return in, refusal
	}
	parsed, refusal := mcpApplyRuleParse(content, rulesDir, clean)
	if refusal != nil {
		return in, refusal
	}
	return mcpApplyRuleInput{content: content, clean: clean, rulesDir: rulesDir, parsed: parsed}, nil
}

func mcpApplyRuleRefuse(ruleID, errMsg, nextStep string) *mcpToolResult {
	res := mcpApplyRuleJSON(false, false, ruleID, 0, errMsg, nextStep)
	return &res
}

func mcpApplyRuleReadArgs(args json.RawMessage) (content, clean, projectArg string, refusal *mcpToolResult) {
	var a struct {
		Content     string `json:"content"`
		Filename    string `json:"filename"`
		ProjectPath string `json:"project_path"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", "", "", mcpApplyRuleRefuse("", "invalid arguments: "+err.Error(),
				"Pass {content, filename} as JSON arguments")
		}
	}
	content = strings.TrimSpace(a.Content)
	filename := strings.TrimSpace(a.Filename)
	if content == "" || filename == "" {
		return "", "", "", mcpApplyRuleRefuse("", "content and filename are required",
			`Call ssg_apply_rule with {"filename":"my.rules","content":"rule …"}`)
	}
	if len(content) > 1<<20 {
		return "", "", "", mcpApplyRuleRefuse("", "content exceeds 1 MB",
			"Split into multiple .rules files")
	}
	clean = filepath.Base(filename)
	if clean != filename || !strings.HasSuffix(clean, ".rules") ||
		strings.Contains(clean, "..") {
		return "", "", "", mcpApplyRuleRefuse("",
			"filename must be a bare *.rules name under .sigmashake/rules/",
			`Use filename like "custom-security.rules"`)
	}
	return content, clean, a.ProjectPath, nil
}

func mcpApplyRuleProjectPath(raw string) (string, *mcpToolResult) {
	projectPath := strings.TrimSpace(raw)
	if projectPath == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", mcpApplyRuleRefuse("", "cannot resolve cwd: "+err.Error(),
				"Pass project_path explicitly")
		}
		return cwd, nil
	}
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return "", mcpApplyRuleRefuse("", "cannot resolve project_path: "+err.Error(),
			"Pass an absolute project_path")
	}
	return abs, nil
}

func mcpApplyRuleProjectRulesDir(projectPath string) (string, *mcpToolResult) {
	rulesDir := filepath.Join(projectPath, ".sigmashake", "rules")
	if st, err := os.Stat(rulesDir); err != nil || !st.IsDir() {
		return "", mcpApplyRuleRefuse("",
			"project not initialized (missing .sigmashake/rules/)",
			"ssg init -y")
	}

	if rulesync.TouchesFleetRootResolved(rulesDir) {
		return "", mcpApplyRuleRefuse("",
			"the project rules dir is the fleet rules root, inside it, or a parent of it",
			"Use a project .sigmashake/rules/ dir that is not part of the fleet rules root")
	}
	return rulesDir, nil
}

func mcpApplyRuleParse(content, rulesDir, clean string) ([]rules.ParsedRule, *mcpToolResult) {
	if perr := rulechain.Check(content, filepath.Join(rulesDir, clean)); perr != nil {
		return nil, mcpApplyRuleRefuse("", "parse error: "+perr.Error(),
			"Fix DSL syntax — see https://docs.sigmashake.com/rule-syntax")
	}
	parsed, parseErr := rules.ParseRulesText(content, filepath.Join(rulesDir, clean))
	if parseErr != nil {
		return nil, mcpApplyRuleRefuse("", "parse error: "+parseErr.Error(),
			"Fix DSL syntax — see https://docs.sigmashake.com/rule-syntax")
	}
	if len(parsed) == 0 {
		return nil, mcpApplyRuleRefuse("", "no rules found in content",
			"Include at least one `rule <id> { … }` block")
	}

	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		if reason := rulesync.RejectReason(mcpApplyRuleKernelRule(pr)); reason != "" {
			return nil, mcpApplyRuleRefuse(pr.ID, reason,
				"Remove the ALLOW rule (add ALLOW rules from the dashboard or ssg allow); sealed kernel rules cannot be weakened")
		}
	}
	return parsed, nil
}

func mcpApplyRuleKernelRule(pr rules.ParsedRule) db.Rule {
	r := db.Rule{
		ID:       pr.ID,
		Decision: pr.Decision,
		Target:   pr.Target,
		Message:  pr.Message,
		Enabled:  1,
	}
	if !pr.Enabled {
		r.Enabled = 0
	}
	if g, gerr := pr.GroupsJSON(); gerr == nil {
		r.Groups = g
	}
	return r
}

func mcpApplyRuleDecisionRank(d string) int {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "block", "deny":
		return 5
	case "force":
		return 4
	case "ask":
		return 3
	case "shadow", "log":
		return 2
	case "allow":
		return 1
	}
	return 0
}

func mcpApplyRuleEnforcing(d string) bool { return mcpApplyRuleDecisionRank(d) >= 3 }

func mcpApplyRuleTargetsOverlap(a, b string) bool {
	return goengine.TargetNameCapMask(a)&goengine.TargetNameCapMask(b) != 0
}

func mcpApplyRuleTargetCovers(wide, narrow string) bool {
	return goengine.TargetNameCapMask(narrow)&^goengine.TargetNameCapMask(wide) == 0
}

func mcpApplyRulePriority(p int) int {
	if p < 0 {
		return 0
	}
	if p > 255 {
		return 255
	}
	return p
}

type mcpApplyRuleGating struct {
	file     string
	target   string
	priority int
	decision string
	enabled  bool
}

func mcpApplyRuleBehavior(r rules.ParsedRule) (string, error) {
	g, err := r.GroupsJSON()
	if err != nil {
		return "", err
	}
	return strings.Join([]string{g, r.Substitute, r.Context, r.Run, r.Webhook}, "\x00"), nil
}

func mcpApplyRuleRegression(dest, rulesDir string, neu []rules.ParsedRule, live []db.Rule) (string, string) {
	base := filepath.Base(dest)
	old, refusal := mcpApplyRuleReadOld(dest, base)
	if refusal != "" {
		return refusal, ""
	}

	byID := make(map[string]rules.ParsedRule, len(neu))
	for _, pr := range neu {
		if !pr.Ambient {
			byID[pr.ID] = pr
		}
	}

	var f mcpApplyRuleFindings
	oldIDs := f.compareOld(old, byID)

	defs := &mcpApplyRuleDefs{known: map[string]mcpApplyRuleGating{}}
	defs.addOtherFiles(dest, rulesDir)
	defs.addParsed(base, old)
	defs.addLive(live, oldIDs)

	f.checkNew(neu, oldIDs, defs)

	return f.refusal(base, len(old) > 0)
}

func mcpApplyRuleReadOld(dest, base string) ([]rules.ParsedRule, string) {
	raw, err := os.ReadFile(dest)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ""
		}
		return nil, "refusing to overwrite " + base + ": the existing file cannot be read: " + err.Error()
	}
	old, perr := rules.ParseRulesText(string(raw), dest)
	if perr != nil {
		return nil, "refusing to overwrite " + base + ": the existing file does not parse, so its rules cannot be compared: " + perr.Error()
	}
	return old, ""
}

type mcpApplyRuleFindings struct {
	dropped   []string
	weakened  []string
	edited    []string
	duplicate []string
	shadowing []string
	firstID   string
}

func (f *mcpApplyRuleFindings) note(id string) {
	if f.firstID == "" {
		f.firstID = id
	}
}

func (f *mcpApplyRuleFindings) compareOld(old []rules.ParsedRule, byID map[string]rules.ParsedRule) map[string]bool {
	oldIDs := map[string]bool{}
	for _, o := range old {
		if o.Ambient {
			continue
		}
		oldIDs[o.ID] = true
		n, ok := byID[o.ID]
		if !ok {
			f.dropped = append(f.dropped, o.ID)
			f.note(o.ID)
			continue
		}
		f.compareOne(o, n)
	}
	return oldIDs
}

func (f *mcpApplyRuleFindings) compareOne(o, n rules.ParsedRule) {
	oldRank, newRank := mcpApplyRuleDecisionRank(o.Decision), mcpApplyRuleDecisionRank(n.Decision)
	if newRank < oldRank {
		f.weakened = append(f.weakened, o.ID+" ("+o.Decision+" to "+n.Decision+")")
		f.note(o.ID)
		return
	}
	if o.Enabled && !n.Enabled {
		f.weakened = append(f.weakened, o.ID+" (enabled to disabled)")
		f.note(o.ID)
		return
	}
	if reason := mcpApplyRuleEditReason(o, n, oldRank, newRank); reason != "" {
		f.edited = append(f.edited, o.ID+reason)
		f.note(o.ID)
	}
}

func mcpApplyRuleEditReason(o, n rules.ParsedRule, oldRank, newRank int) string {
	switch {
	case !mcpApplyRuleSameBehavior(o, n):
		return " (conditions changed)"
	case !mcpApplyRuleTargetCovers(n.Target, o.Target):
		return " (target changed)"
	case mcpApplyRuleEnforcing(o.Decision) && mcpApplyRulePriority(n.Priority) < mcpApplyRulePriority(o.Priority):
		return " (priority lowered from " + strconv.Itoa(o.Priority) + " to " + strconv.Itoa(n.Priority) + ")"
	case mcpApplyRuleMoved(o, n) && newRank <= oldRank:
		return " (target or priority changed)"
	}
	return ""
}

func mcpApplyRuleSameBehavior(o, n rules.ParsedRule) bool {
	ob, oerr := mcpApplyRuleBehavior(o)
	nb, nerr := mcpApplyRuleBehavior(n)
	return oerr == nil && nerr == nil && ob == nb
}

func mcpApplyRuleMoved(o, n rules.ParsedRule) bool {
	return goengine.TargetNameCapMask(o.Target) != goengine.TargetNameCapMask(n.Target) ||
		mcpApplyRulePriority(o.Priority) != mcpApplyRulePriority(n.Priority)
}

type mcpApplyRuleDefs struct {
	known     map[string]mcpApplyRuleGating
	enforcing []mcpApplyRuleGating
}

func (d *mcpApplyRuleDefs) add(id string, g mcpApplyRuleGating) {
	if _, dup := d.known[id]; !dup {
		d.known[id] = g
	}
	if g.enabled && mcpApplyRuleEnforcing(g.decision) {
		d.enforcing = append(d.enforcing, g)
	}
}

func (d *mcpApplyRuleDefs) addParsed(file string, list []rules.ParsedRule) {
	for _, o := range list {
		if o.Ambient {
			continue
		}
		d.add(o.ID, mcpApplyRuleGating{file: file, target: o.Target, priority: o.Priority, decision: o.Decision, enabled: o.Enabled})
	}
}

func (d *mcpApplyRuleDefs) addLive(live []db.Rule, oldIDs map[string]bool) {
	for _, r := range live {
		if oldIDs[r.ID] {
			continue
		}
		d.add(r.ID, mcpApplyRuleGating{file: "the live rules", target: r.Target, priority: r.Priority, decision: r.Decision, enabled: r.Enabled != 0})
	}
}

func (d *mcpApplyRuleDefs) addOtherFiles(dest, rulesDir string) {
	scanned := map[string]bool{filepath.Clean(dest): true}
	for _, dir := range []string{rulesDir, rulesync.PolicyUserRulesDir()} {
		d.addDirFiles(dir, scanned)
	}
}

func (d *mcpApplyRuleDefs) addDirFiles(dir string, scanned map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if scanned[filepath.Clean(path)] {
			continue
		}
		scanned[filepath.Clean(path)] = true
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			continue
		}
		list, perr := rules.ParseRulesText(string(raw), path)
		if perr != nil {
			continue
		}
		d.addParsed(e.Name(), list)
	}
}

func (f *mcpApplyRuleFindings) checkNew(neu []rules.ParsedRule, oldIDs map[string]bool, defs *mcpApplyRuleDefs) {
	for _, n := range neu {
		if n.Ambient || oldIDs[n.ID] {
			continue
		}
		if g, dup := defs.known[n.ID]; dup {
			f.duplicate = append(f.duplicate, n.ID+" (defined in "+g.file+")")
			f.note(n.ID)
			continue
		}
		if text := mcpApplyRuleShadowText(n, defs.enforcing); text != "" {
			f.shadowing = append(f.shadowing, text)
			f.note(n.ID)
		}
	}
}

func mcpApplyRuleShadowText(n rules.ParsedRule, enforcing []mcpApplyRuleGating) string {
	newRank := mcpApplyRuleDecisionRank(n.Decision)
	for _, g := range enforcing {
		if mcpApplyRuleTargetsOverlap(g.target, n.Target) && mcpApplyRulePriority(n.Priority) >= mcpApplyRulePriority(g.priority) &&
			newRank < mcpApplyRuleDecisionRank(g.decision) {
			return n.ID + " (" + n.Decision + " at priority " + strconv.Itoa(n.Priority) +
				" is at or above a " + g.decision + " rule of priority " + strconv.Itoa(g.priority) + " in " + g.file + ")"
		}
	}
	return ""
}

func (f *mcpApplyRuleFindings) refusal(base string, hadOld bool) (string, string) {
	if len(f.dropped)+len(f.weakened)+len(f.edited)+len(f.duplicate)+len(f.shadowing) == 0 {
		return "", ""
	}
	verb := "apply"
	if hadOld || len(f.dropped)+len(f.weakened)+len(f.edited) > 0 {
		verb = "overwrite"
	}
	msg := "refusing to " + verb + " " + base + ": the new content would"
	var parts []string
	if len(f.dropped) > 0 {
		parts = append(parts, "drop rule "+strings.Join(f.dropped, ", "))
	}
	if len(f.weakened) > 0 {
		parts = append(parts, "weaken rule "+strings.Join(f.weakened, ", "))
	}
	if len(f.edited) > 0 {
		parts = append(parts, "change the gating fields of rule "+strings.Join(f.edited, ", "))
	}
	if len(f.duplicate) > 0 {
		parts = append(parts, "redefine rule "+strings.Join(f.duplicate, ", "))
	}
	if len(f.shadowing) > 0 {
		parts = append(parts, "shadow an enforcing rule with rule "+strings.Join(f.shadowing, ", "))
	}
	return msg + " " + strings.Join(parts, " and "), f.firstID
}

func mcpApplyRuleJSON(ok, live bool, ruleID string, appliedMs int64, errMsg, nextStep string) mcpToolResult {
	payload := map[string]any{
		"ok":         ok,
		"live":       live,
		"rule_id":    ruleID,
		"applied_ms": appliedMs,
	}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	if nextStep != "" {
		payload["next_step"] = nextStep
	}
	b, _ := json.Marshal(payload)
	return mcpTextResult(string(b), !ok)
}

func mcpHandleRuleStatus(_ json.RawMessage) mcpToolResult {
	liveCount := 0
	if database, err := db.Open(config.DBPath()); err == nil {
		if rows, lerr := database.ListRules(context.Background()); lerr == nil {
			liveCount = len(rows)
		}
		_ = database.Close()
	}
	dirs := rulesync.DefaultScopeDirs()
	files := []string{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".rules") {
				files = append(files, filepath.Join(dir, e.Name()))
			}
		}
	}
	payload := map[string]any{
		"mode":                 mode.Effective(),
		"live_count":           liveCount,
		"files":                files,
		"last_applied_unix_ms": rulesync.LastAppliedUnixMs(),
		"pending_file_mtime":   rulewatch.SnapshotRulesMtimes(dirs),
	}
	b, _ := json.Marshal(payload)
	return mcpTextResult(string(b), false)
}

func mcpFormatDoctorReport(checks []doctorCheck) string {
	lines := []string{"SigmaShake Health Report\n"}
	okCount, warnCount, failCount := 0, 0, 0
	for _, c := range checks {
		lines = append(lines, mcpDoctorCheckLines(c)...)
		switch c.Status {
		case "ok":
			okCount++
		case "warn":
			warnCount++
		case "fail":
			failCount++
		}
	}
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf(
		"Summary: %d ok · %d warnings · %d failures", okCount, warnCount, failCount))
	lines = append(lines, mcpDoctorVerdictLines(checks, warnCount, failCount)...)
	return strings.Join(lines, "\n")
}

func mcpDoctorIcon(status string) string {
	switch status {
	case "ok":
		return "+"
	case "warn":
		return "!"
	case "fail":
		return "x"
	case "skip":
		return "o"
	}
	return "?"
}

func mcpDoctorCheckLines(c doctorCheck) []string {
	lines := []string{
		fmt.Sprintf("  %s %s", mcpDoctorIcon(c.Status), c.Name),
		"    " + c.Detail,
	}
	if c.Fix != "" {
		lines = append(lines, "    -> Fix: "+c.Fix)
	}
	return lines
}

func mcpDoctorVerdictLines(checks []doctorCheck, warnCount, failCount int) []string {
	switch {
	case failCount == 0 && warnCount == 0:
		return []string{"All systems operational"}
	case failCount == 0:
		return []string{"Minor warnings — governance is functional"}
	}
	lines := []string{"Action required — see failures above"}
	for _, c := range checks {
		if c.Status == "fail" && c.Fix != "" {
			return append(lines, "Next step: "+c.Fix)
		}
	}
	return lines
}

func mcpOnboardInitFlags(skipHub bool, client string) *initFlags {
	return &initFlags{
		yes:         true,
		noAutostart: true,
		noDevkit:    true,
		noSmart:     skipHub,
		client:      client,
	}
}
