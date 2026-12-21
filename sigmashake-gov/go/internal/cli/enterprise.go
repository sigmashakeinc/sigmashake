package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

const entAPITimeout = 5 * time.Second

type certifyStepResult struct {
	StepIndex        int    `json:"step_index"`
	ToolName         string `json:"tool_name"`
	ExpectedDecision string `json:"expected_decision"`
	ActualDecision   string `json:"actual_decision"`
	ExpectedRuleID   string `json:"expected_rule_id,omitempty"`
	ActualRuleID     string `json:"actual_rule_id,omitempty"`
	Passed           bool   `json:"passed"`
	Reason           string `json:"reason,omitempty"`
	Description      string `json:"description,omitempty"`
}

type certifyScenarioResult struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	File        string              `json:"file"`
	StepsTotal  int                 `json:"steps_total"`
	StepsPassed int                 `json:"steps_passed"`
	StepsFailed int                 `json:"steps_failed"`
	Passed      bool                `json:"passed"`
	Steps       []certifyStepResult `json:"steps"`
}

type certifyReport struct {
	Version           string                  `json:"version"`
	ClaudeCodeVersion string                  `json:"claude_code_version"`
	Timestamp         string                  `json:"timestamp"`
	ScenariosTotal    int                     `json:"scenarios_total"`
	ScenariosPassed   int                     `json:"scenarios_passed"`
	ScenariosFailed   int                     `json:"scenarios_failed"`
	Scenarios         []certifyScenarioResult `json:"scenarios"`
}

type certifyMeta struct {
	Kind              string   `json:"kind"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	ClaudeCodeVersion string   `json:"claude_code_version"`
	Tags              []string `json:"tags"`
}

type certifyStep struct {
	Kind             string          `json:"kind"`
	ToolName         string          `json:"tool_name"`
	ToolInput        json.RawMessage `json:"tool_input"`
	ExpectedDecision string          `json:"expected_decision"`
	ExpectedRuleID   string          `json:"expected_rule_id,omitempty"`
	Description      string          `json:"description,omitempty"`

	AgentID   string `json:"agent_id,omitempty"`
	AgentType string `json:"agent_type,omitempty"`
	SeatRole  string `json:"seat_role,omitempty"`
	SeatID    string `json:"seat_id,omitempty"`
}

type certifyLoadedScenario struct {
	Meta  certifyMeta
	Steps []certifyStep
	File  string
}

var certifyValidDecisions = map[string]bool{
	wire.Allow: true, wire.Block: true, wire.Log: true,
	wire.Shadow: true, wire.Ask: true, wire.Force: true,
}

func newCertifyCmd() *cobra.Command {
	var (
		dir      string
		rulesDir string
		jsonOut  bool
		verbose  bool
	)
	cmd := &cobra.Command{
		Use:   "certify",
		Short: "Run .scenario.jsonl files through the eval engine; pass/fail report",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCertifyFor(dir, rulesDir, cmd.Flags().Changed("rules-dir"), jsonOut, verbose)
		},
	}
	f := cmd.Flags()
	f.StringVar(&dir, "dir", ".sigmashake/scenarios", "scenario directory")
	f.StringVar(&rulesDir, "rules-dir", ".sigmashake/rules", "rules directory; used only when the rules DB is empty (certify reads the rules DB at SSG_DB_PATH first)")
	f.BoolVar(&jsonOut, "json", false, "emit JSON report")
	f.BoolVar(&verbose, "verbose", false, "per-step detail")
	return cmd
}

func runCertify(dir, rulesDir string, jsonOut, verbose bool) error {
	return runCertifyFor(dir, rulesDir, false, jsonOut, verbose)
}

func runCertifyFor(dir, rulesDir string, rulesDirExplicit, jsonOut, verbose bool) error {
	rules := certifyLoadRulesFor(rulesDir, rulesDirExplicit, verbose)
	if certifyRulesMissing(rules, rulesDir, rulesDirExplicit, jsonOut) {
		return nil
	}

	scenarios, err := certifyLoadScenarios(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg certify] Error: %v\n", err)
		osExit(1)
	}

	if len(scenarios) == 0 {
		certifyPrintNoScenarios(dir, jsonOut)
		return nil
	}

	report := certifyRun(scenarios, rules)

	if jsonOut {
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(b))
	} else {
		certifyPrintReport(report, verbose)
	}
	if report.ScenariosFailed > 0 {
		osExit(1)
	}
	return nil
}

func certifyRulesMissing(rules []db.Rule, rulesDir string, rulesDirExplicit, jsonOut bool) bool {
	if len(rules) == 0 && rulesDirExplicit {
		fmt.Fprintf(os.Stderr, "[ssg certify] Error: no rules loaded from --rules-dir %s\n", rulesDir)
		osExit(1)
		return true
	}
	if len(rules) == 0 && !jsonOut {
		fmt.Fprintf(os.Stderr,
			"[ssg certify] Warning: no rules loaded from %s. Scenarios expecting block/force will fail.\n",
			rulesDir)
	}
	return false
}

func certifyPrintNoScenarios(dir string, jsonOut bool) {
	if !jsonOut {
		fmt.Printf("No scenarios found at %s.\nCreate *.scenario.jsonl files or run: ssg certify --dir=.sigmashake/scenarios\n", dir)
		return
	}
	empty := certifyReport{
		Version:           Version,
		ClaudeCodeVersion: "current",
		Timestamp:         time.Now().UTC().Format(time.RFC3339Nano),
		Scenarios:         []certifyScenarioResult{},
	}
	b, _ := json.MarshalIndent(empty, "", "  ")
	fmt.Println(string(b))
}

func certifyLoadRulesFor(rulesDir string, explicit, verbose bool) []db.Rule {
	if explicit {
		return loadGatingDBRules(certifyResolveRulesDir(rulesDir), verbose)
	}
	return certifyLoadRules(rulesDir, verbose)
}

func certifyLoadRules(rulesDir string, verbose bool) []db.Rule {
	if database, err := db.Open(config.DBPath()); err == nil {
		defer database.Close()
		if dbRules, err2 := database.ListRules(context.Background()); err2 == nil && len(dbRules) > 0 {
			return dbRules
		}
	}
	return loadGatingDBRules(certifyResolveRulesDir(rulesDir), verbose)
}

func certifyLoadScenarios(dir string) ([]certifyLoadedScenario, error) {
	var files []string
	if _, err := os.Stat(dir); err != nil {
		return nil, nil
	}
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".scenario.jsonl") {
			files = append(files, path)
		}
		return nil
	})
	if walkErr != nil {
		return nil, nil
	}
	if len(files) == 0 {
		return nil, nil
	}
	sort.Strings(files)

	var loaded []certifyLoadedScenario
	for _, file := range files {
		s, err := certifyLoadFile(file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ssg certify] Warning: %v\n", err)
			continue
		}
		loaded = append(loaded, *s)
	}
	return loaded, nil
}

func certifyLoadFile(path string) (*certifyLoadedScenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read file: %v", path, err)
	}
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("%s: file is empty", path)
	}

	meta, err := certifyParseMeta(path, lines[0])
	if err != nil {
		return nil, err
	}
	if len(lines) == 1 {
		return nil, fmt.Errorf("%s: scenario has no steps", path)
	}

	var steps []certifyStep
	for i := 1; i < len(lines); i++ {
		step, err := certifyParseStep(path, i+1, lines[i])
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	return &certifyLoadedScenario{Meta: meta, Steps: steps, File: path}, nil
}

func certifyParseMeta(path, line string) (certifyMeta, error) {
	var meta certifyMeta
	if err := json.Unmarshal([]byte(line), &meta); err != nil {
		return meta, fmt.Errorf("%s:1: invalid JSON", path)
	}
	if meta.Kind != "meta" {
		return meta, fmt.Errorf("%s:1: first line must be kind:\"meta\"", path)
	}
	if strings.TrimSpace(meta.Name) == "" {
		return meta, fmt.Errorf("%s:1: name: must not be empty", path)
	}
	if meta.ClaudeCodeVersion == "" {
		meta.ClaudeCodeVersion = "current"
	}
	return meta, nil
}

func certifyParseStep(path string, lineNum int, line string) (certifyStep, error) {
	var step certifyStep
	if err := json.Unmarshal([]byte(line), &step); err != nil {
		return step, fmt.Errorf("%s:%d: invalid JSON", path, lineNum)
	}
	if step.Kind != "step" {
		return step, fmt.Errorf("%s:%d: expected kind:\"step\" after meta line", path, lineNum)
	}
	if strings.TrimSpace(step.ToolName) == "" {
		return step, fmt.Errorf("%s:%d: tool_name: must not be empty", path, lineNum)
	}
	if !certifyValidDecisions[step.ExpectedDecision] {
		return step, fmt.Errorf("%s:%d: expected_decision: invalid value %q — must be allow|block|log|shadow|ask|force", path, lineNum, step.ExpectedDecision)
	}
	if len(step.ToolInput) == 0 {
		step.ToolInput = json.RawMessage("{}")
	}
	return step, nil
}

func certifyRun(scenarios []certifyLoadedScenario, rules []db.Rule) certifyReport {
	eng := certifyMakeEngine(rules)

	var results []certifyScenarioResult
	for _, sc := range scenarios {
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		results = append(results, certifyRunScenario(sc, eng))
	}

	passed := 0
	for _, r := range results {
		if r.Passed {
			passed++
		}
	}

	versionSet := map[string]bool{}
	for _, sc := range scenarios {
		versionSet[sc.Meta.ClaudeCodeVersion] = true
	}
	ccVersion := "current"
	if len(versionSet) == 1 {
		for v := range versionSet {
			if v != "" {
				ccVersion = v
			}
		}
	}

	return certifyReport{
		Version:           Version,
		ClaudeCodeVersion: ccVersion,
		Timestamp:         time.Now().UTC().Format(time.RFC3339Nano),
		ScenariosTotal:    len(scenarios),
		ScenariosPassed:   passed,
		ScenariosFailed:   len(scenarios) - passed,
		Scenarios:         results,
	}
}

func certifyMakeEngine(rules []db.Rule) *goengine.GoEvalAdapter {
	if len(rules) == 0 {
		return nil
	}
	_, _, ruleMeta, _, err := serialize.BuildWire(rules)
	if err != nil {
		return nil
	}
	eng := goengine.NewConfiguredGoEvalAdapter()
	if loadErr := eng.LoadRulesFromDB(rules, ruleMeta, true); loadErr != nil {
		return nil
	}
	return eng
}

func certifyRunScenario(sc certifyLoadedScenario, eng *goengine.GoEvalAdapter) certifyScenarioResult {
	var steps []certifyStepResult
	for i, step := range sc.Steps {
		decision, ruleID := certifyEval(eng, step)
		decisionMatches := decision == step.ExpectedDecision
		ruleIDMatches := step.ExpectedRuleID == "" || ruleID == step.ExpectedRuleID
		passed := decisionMatches && ruleIDMatches

		sr := certifyStepResult{
			StepIndex:        i,
			ToolName:         step.ToolName,
			ExpectedDecision: step.ExpectedDecision,
			ActualDecision:   decision,
			ExpectedRuleID:   step.ExpectedRuleID,
			ActualRuleID:     ruleID,
			Passed:           passed,
			Description:      step.Description,
		}
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		steps = append(steps, sr)
	}

	stepsPassed := 0
	for _, s := range steps {
		if s.Passed {
			stepsPassed++
		}
	}
	return certifyScenarioResult{
		Name:        sc.Meta.Name,
		Description: sc.Meta.Description,
		File:        sc.File,
		StepsTotal:  len(steps),
		StepsPassed: stepsPassed,
		StepsFailed: len(steps) - stepsPassed,
		Passed:      len(steps)-stepsPassed == 0,
		Steps:       steps,
	}
}

func certifyEval(eng *goengine.GoEvalAdapter, step certifyStep) (decision, ruleID string) {
	if eng == nil {
		return wire.Allow, ""
	}
	eng.Engine().ResetGuards()
	input := wire.InjectAgentContext(step.ToolInput, wire.AgentContext{
		AgentID: step.AgentID, AgentType: step.AgentType, SeatRole: step.SeatRole, SeatID: step.SeatID,
	})
	resp := eng.Engine().Evaluate(goengine.EvalRequest{
		Tool:                 step.ToolName,
		Input:                input,
		PID:                  os.Getpid(),
		RuleWriteEnforcement: true,
	})
	if !resp.Matched || resp.Result == nil {
		return wire.Allow, ""
	}
	return resp.Result.Decision, resp.Result.RuleID
}

func certifyPrintReport(report certifyReport, verbose bool) {
	allPassed := report.ScenariosFailed == 0
	icon, status := "✗", "FAIL"
	if allPassed {
		icon, status = "✓", "PASS"
	}
	fmt.Printf("\nssg certify — Claude Code %s — ssg v%s\n", report.ClaudeCodeVersion, report.Version)
	fmt.Printf("%s %s: %d/%d scenarios passed\n\n", icon, status, report.ScenariosPassed, report.ScenariosTotal)

	for _, sc := range report.Scenarios {
		certifyPrintScenario(sc, verbose)
	}

	if !allPassed {
		fmt.Printf("\n%d scenario(s) failed. Run with --verbose for step details.\n", report.ScenariosFailed)
	} else {
		fmt.Printf("\nAll scenarios passed. This ruleset is certified for Claude Code %s.\n", report.ClaudeCodeVersion)
	}
}

func certifyPrintScenario(sc certifyScenarioResult, verbose bool) {
	scIcon := "✗"
	if sc.Passed {
		scIcon = "✓"
	}
	fmt.Printf("  %s %s (%d/%d steps)\n", scIcon, sc.Name, sc.StepsPassed, sc.StepsTotal)
	if sc.Passed && !verbose {
		return
	}
	for _, step := range sc.Steps {
		if !step.Passed || verbose {
			certifyPrintStep(step, verbose)
		}
	}
}

func certifyPrintStep(step certifyStepResult, verbose bool) {
	icon := "  ✗"
	if step.Passed {
		icon = "  ✓"
	}
	desc := ""
	if step.Description != "" {
		desc = " — " + step.Description
	}
	detail := ""
	if verbose || !step.Passed {
		reason := ""
		if step.Reason != "" {
			reason = ", reason: " + step.Reason
		}
		detail = fmt.Sprintf(" [%s: expected %s, got %s%s]", step.ToolName, step.ExpectedDecision, step.ActualDecision, reason)
	}
	fmt.Printf("    %s step %d%s%s\n", icon, step.StepIndex, desc, detail)
}

var supportValidCategories = map[string]bool{
	"incident": true, "issue": true, "question": true, "feature_request": true,
}
var supportValidSeverities = map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true}

type supportCheckSlim struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type supportDiagnostics struct {
	Version    string             `json:"version"`
	Platform   string             `json:"platform"`
	Arch       string             `json:"arch"`
	Bun        string             `json:"bun"`
	InstallID  string             `json:"install_id"`
	MachineID  string             `json:"machine_id"`
	Doctor     []supportCheckSlim `json:"doctor"`
	FlightTail []string           `json:"flight_tail"`
}

type supportTicketPayload struct {
	Subject     string              `json:"subject"`
	BodyMD      string              `json:"body_md"`
	Category    string              `json:"category"`
	Severity    string              `json:"severity"`
	Tags        []string            `json:"tags,omitempty"`
	Diagnostics *supportDiagnostics `json:"diagnostics,omitempty"`
}

func newSupportCmd() *cobra.Command {
	var (
		title, body, category, severity string
		attachLogs, dryRun, jsonOut, ai bool
	)
	cmd := &cobra.Command{
		Use:   "support",
		Short: "File a support ticket (interactive or --ai/scripted)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runSupport(title, body, category, severity, attachLogs, dryRun, jsonOut, ai)
		},
	}
	f := cmd.Flags()
	f.StringVar(&title, "title", "", "ticket title (required in --ai mode)")
	f.StringVar(&body, "body", "", "description (required in --ai mode)")
	f.StringVar(&category, "category", "question", "incident|issue|question|feature_request")
	f.StringVar(&severity, "severity", "p3", "p1|p2|p3|p4")
	f.BoolVar(&attachLogs, "attach-logs", false, "attach redacted diagnostics + flight log")
	f.BoolVar(&dryRun, "dry-run", false, "preview without submitting")
	f.BoolVar(&jsonOut, "json", false, "machine-readable output")
	f.BoolVar(&ai, "ai", false, "non-interactive mode (all flags required)")
	return cmd
}

func runSupport(title, body, category, severity string, attachLogs, dryRun, jsonOut, ai bool) error {
	supportAPIURL := strings.TrimRight(supportEnvOr("SSG_SUPPORT_API_URL", ""), "/")

	var authToken string
	if st := authResolve(); st.Authenticated && st.Token != "" {
		authToken = st.Token
	}
	supportWarnUnauthenticated(authToken, dryRun)

	var payload supportTicketPayload

	if ai || !supportStdinIsTTY() {
		payload = supportScriptedPayload(title, body, category, severity, attachLogs)
	} else {
		fmt.Fprintln(os.Stderr, "[ssg] Interactive support flow is not available in this build.")
		fmt.Fprintln(os.Stderr, `[ssg] Re-run non-interactively, e.g.:`)
		fmt.Fprintln(os.Stderr, `      ssg support --ai --title="…" --body="…" --category=question --severity=p3`)
		osExit(1)
	}

	if dryRun {
		supportPrintDryRun(payload, authToken, supportAPIURL, jsonOut)
		return nil
	}

	if supportAPIURL == "" {
		fmt.Fprintln(os.Stderr, "[ssg] Support service not configured. Set SSG_SUPPORT_API_URL to the service URL. Nothing was sent.")
		osExit(1)
		return nil
	}

	if authToken == "" {
		fmt.Fprintln(os.Stderr, "[ssg] Authentication required to file a support ticket. Set SSG_API_KEY.")
		osExit(1)
	}

	if !ai && !jsonOut {
		fmt.Println("  Filing ticket…")
	}

	ticketID, ticketURL, err := supportPostTicket(payload, authToken, supportAPIURL)
	if err != nil {
		supportPrintPostError(err, jsonOut)
		osExit(1)
	}

	supportPrintTicketFiled(ticketID, ticketURL, jsonOut)
	return nil
}

func supportWarnUnauthenticated(authToken string, dryRun bool) {
	if authToken == "" && !dryRun {
		fmt.Fprintln(os.Stderr, "[ssg] You are not authenticated. Set SSG_API_KEY.")
		fmt.Fprintln(os.Stderr, "[ssg] Your ticket will be filed as an anonymous report (limited follow-up).")
	}
}

func supportScriptedPayload(title, body, category, severity string, attachLogs bool) supportTicketPayload {
	t := strings.TrimSpace(title)
	b := strings.TrimSpace(body)
	cat := strings.TrimSpace(category)
	sev := strings.TrimSpace(severity)
	if sev == "" {
		sev = "p3"
	}

	supportCheckScriptedFields(t, b, cat, sev)

	var diag *supportDiagnostics
	if attachLogs {
		d := supportCollectDiagnostics()
		diag = &d
	}
	return supportTicketPayload{
		Subject: t, BodyMD: b, Category: cat, Severity: sev, Diagnostics: diag,
	}
}

func supportCheckScriptedFields(t, b, cat, sev string) {
	if t == "" {
		fmt.Fprintln(os.Stderr, "[ssg] --title is required in AI/non-interactive mode.")
		fmt.Fprintln(os.Stderr, `[ssg] Example: ssg support --ai --title="Daemon crashes on startup" --body="…" --category=issue`)
		osExit(1)
	}
	if len(t) > 200 {
		fmt.Fprintln(os.Stderr, "[ssg] --title must be ≤ 200 characters.")
		osExit(1)
	}
	if b == "" || len(b) < 10 {
		fmt.Fprintln(os.Stderr, "[ssg] --body is required and must be at least 10 characters in AI/non-interactive mode.")
		osExit(1)
	}
	if len(b) > 10_000 {
		fmt.Fprintln(os.Stderr, "[ssg] --body must be ≤ 10000 characters.")
		osExit(1)
	}
	if !supportValidCategories[cat] {
		fmt.Fprintln(os.Stderr, "[ssg] --category must be one of: incident, issue, question, feature_request")
		osExit(1)
	}
	if !supportValidSeverities[sev] {
		fmt.Fprintln(os.Stderr, "[ssg] --severity must be one of: p1, p2, p3, p4")
		osExit(1)
	}
}

func supportPrintDryRun(payload supportTicketPayload, authToken, supportAPIURL string, jsonOut bool) {
	preview := map[string]any{
		"subject":         payload.Subject,
		"category":        payload.Category,
		"severity":        payload.Severity,
		"body_md_length":  len(payload.BodyMD),
		"has_diagnostics": payload.Diagnostics != nil,
		"endpoint":        supportAPIURL + "/user/tickets",
		"auth":            supportAuthLabel(authToken),
	}
	if jsonOut {
		b, _ := json.MarshalIndent(preview, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Println("\n[dry-run] Would POST to:", preview["endpoint"])
	fmt.Println("[dry-run] Payload preview:")
	fmt.Printf("  Subject:     %s\n", payload.Subject)
	fmt.Printf("  Category:    %s\n", payload.Category)
	fmt.Printf("  Severity:    %s\n", payload.Severity)
	fmt.Printf("  Body length: %d chars\n", len(payload.BodyMD))
	fmt.Printf("  Diagnostics: %s\n", supportYesNo(payload.Diagnostics != nil))
	fmt.Printf("  Auth token:  %s\n", supportAuthLabel(authToken))
}

func supportPrintPostError(err error, jsonOut bool) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "[ssg] Failed to file ticket: %v\n", err)
}

func supportPrintTicketFiled(ticketID, ticketURL string, jsonOut bool) {
	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{"ok": true, "ticket_id": ticketID, "url": ticketURL}, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Printf("\n  ✓ Ticket filed: %s\n", ticketID)
	fmt.Printf("    %s\n", ticketURL)
	fmt.Println("    Our team will respond via email.")
}

func supportPostTicket(payload supportTicketPayload, authToken, supportAPIURL string) (ticketID, url string, err error) {
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, supportAPIURL+"/user/tickets", strings.NewReader(string(body)))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+authToken)
	req.Header.Set("User-Agent", "ssg/"+Version)

	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var data struct {
		TicketID string `json:"ticket_id"`
		URL      string `json:"url"`
		Error    string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&data)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if data.Error != "" {
			return "", "", fmt.Errorf("%s", data.Error)
		}
		return "", "", fmt.Errorf("HTTP %d from support server", resp.StatusCode)
	}
	return data.TicketID, data.URL, nil
}

func supportCollectDiagnostics() supportDiagnostics {
	installID := supportInstallID()
	machineID := supportMachineID()

	var checks []supportCheckSlim
	checks = append(checks, supportCheckSlim{
		Name: "Version", Status: "ok",
		Detail: fmt.Sprintf("ssg v%s on %s/%s (Go)", Version, runtime.GOOS, runtime.GOARCH),
	})

	var flightTail []string
	if data, err := os.ReadFile(config.Path("flight_logs.jsonl")); err == nil {
		var lines []string
		for _, l := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(l) != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) > 50 {
			lines = lines[len(lines)-50:]
		}
		flightTail = lines
	}
	if flightTail == nil {
		flightTail = []string{}
	}

	raw := supportDiagnostics{
		Version:    Version,
		Platform:   runtime.GOOS,
		Arch:       runtime.GOARCH,
		Bun:        "",
		InstallID:  installID,
		MachineID:  machineID,
		Doctor:     checks,
		FlightTail: flightTail,
	}
	return supportRedactDiagnostics(raw)
}

func supportInstallID() string {
	data, err := os.ReadFile(config.Path("telemetry.json"))
	if err != nil {
		return "unknown"
	}
	var t struct {
		InstallID string `json:"install_id"`
	}
	if json.Unmarshal(data, &t) == nil && t.InstallID != "" {
		return t.InstallID
	}
	return "unknown"
}

func supportMachineID() string {
	host, _ := os.Hostname()
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	sum := sha256.Sum256([]byte(host + ":" + user))
	return hex.EncodeToString(sum[:])[:16]
}

func supportStdinIsTTY() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func supportAuthLabel(token string) string {
	if token != "" {
		return "present"
	}
	return "missing"
}

func supportYesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func supportEnvOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

const supportMaxFieldLen = 500

var (
	supportJWTRE   = lazyRe(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	supportTokenRE = lazyRe(`\b(ssg_[A-Za-z0-9]{8,}|ssk_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{20,}|gho_[A-Za-z0-9]{8,}|ghp_[A-Za-z0-9]{8,}|glpat-[A-Za-z0-9_-]{8,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})`)
	supportUUIDRE  = lazyRe(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	supportEmailRE = lazyRe(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	supportIPv4RE  = lazyRe(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	supportIPv6RE  = lazyRe(`\b(?:[0-9a-fA-F]{1,4}:){2,7}[0-9a-fA-F]{1,4}\b`)
)

func supportRedactString(value string) string {
	s := value
	home := os.Getenv("HOME")
	if home == "" {
		home = os.Getenv("USERPROFILE")
	}
	if home != "" && home != "~" && home != "/root" {
		s = strings.ReplaceAll(s, home, "~")
	}
	s = supportJWTRE().ReplaceAllString(s, "[REDACTED_JWT]")
	s = supportTokenRE().ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = supportUUIDRE().ReplaceAllString(s, "[REDACTED_UUID]")
	s = supportEmailRE().ReplaceAllString(s, "[REDACTED_EMAIL]")
	s = supportIPv4RE().ReplaceAllStringFunc(s, func(m string) string {
		if m == "127.0.0.1" || m == "0.0.0.0" {
			return m
		}
		return "[REDACTED_IP]"
	})
	s = supportIPv6RE().ReplaceAllStringFunc(s, func(m string) string {
		if m == "0:0:0:0:0:0:0:1" {
			return m
		}
		return "[REDACTED_IP]"
	})
	if len(s) > supportMaxFieldLen {
		return s[:supportMaxFieldLen] + "…"
	}
	return s
}

func supportRedactDiagnostics(raw supportDiagnostics) supportDiagnostics {
	out := raw
	out.Version = supportRedactString(raw.Version)
	out.Doctor = make([]supportCheckSlim, len(raw.Doctor))
	for i, c := range raw.Doctor {
		out.Doctor[i] = supportCheckSlim{Name: c.Name, Status: c.Status, Detail: supportRedactString(c.Detail)}
	}
	out.FlightTail = make([]string, len(raw.FlightTail))
	for i, l := range raw.FlightTail {
		out.FlightTail[i] = supportRedactString(l)
	}
	return out
}

var profilePhaseOrder = []string{
	"stdin-read", "parse", "db-open", "rules-load", "evaluate", "audit", "session-stats",
}

const profileBaselineStartupNS = 73_000_000

type profilePhaseStats struct {
	Name       string `json:"name"`
	MedianNS   int64  `json:"median_ns"`
	P95NS      int64  `json:"p95_ns"`
	PctOfTotal int    `json:"pct_of_total"`
}

type profileAnomaly struct {
	Type        string `json:"type"`
	Count       int    `json:"count"`
	MaxNS       int64  `json:"max_ns"`
	LikelyCause string `json:"likely_cause"`
}

type profileRecommendation struct {
	Type       string `json:"type"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	FixCommand string `json:"fix_command"`
}

type profileDiagnosis struct {
	SchemaVersion     int                     `json:"schema_version"`
	AnalyzedEvals     int                     `json:"analyzed_evals"`
	EvalsWithPhases   int                     `json:"evals_with_phases"`
	BaselineStartupNS int64                   `json:"baseline_startup_ns"`
	MedianEvalNS      int64                   `json:"median_eval_ns"`
	P99EvalNS         int64                   `json:"p99_eval_ns"`
	Bottleneck        *string                 `json:"bottleneck"`
	Phases            []profilePhaseStats     `json:"phases"`
	Anomalies         []profileAnomaly        `json:"anomalies"`
	Recommendations   []profileRecommendation `json:"recommendations"`
	Daemon            json.RawMessage         `json:"daemon"`
}

type profileEvalRecord struct {
	DurationNS   int64
	PhaseTimings map[string]float64
	MemoryPeakMB float64
}

func newProfileCmd() *cobra.Command {
	var (
		ai      bool
		jsonOut bool
		last    int
	)
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Analyze eval latency profile from the flight log",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProfile(ai, jsonOut, last)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&ai, "ai", false, "emit JSON diagnosis for triage (same as --json)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.IntVar(&last, "last", 0, "analyze only the last N entries (0 = all)")
	return cmd
}

func runProfile(ai, jsonOut bool, last int) error {
	entries := profileLoadEvalEntries(last)
	diag := profileBuildDiagnosis(entries)

	if m := watchQueryDaemonMetrics(); m != nil && len(m.raw) > 0 {
		diag.Daemon = m.raw
	}

	if ai || jsonOut {
		b, _ := json.MarshalIndent(diag, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	profileRenderTerminal(entries, diag)
	return nil
}

func profileLoadEvalEntries(last int) []profileEvalRecord {
	f, err := os.Open(config.Path("flight_logs.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()

	var entries []profileEvalRecord
	seq := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		if seq >= flightMaxEntries {
			break
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e flightEntry
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		if e.Command != "eval" {
			continue
		}
		seq++
		entries = append(entries, profileEvalRecord{
			DurationNS:   e.DurationNS,
			PhaseTimings: e.PhaseTimings,
			MemoryPeakMB: e.MemoryPeakMB,
		})
	}
	if last > 0 && len(entries) > last {
		entries = entries[len(entries)-last:]
	}
	return entries
}

func profileExtractPhaseDurations(timings map[string]float64) map[string]int64 {
	out := map[string]int64{}
	prev := 0.0
	for _, phase := range profilePhaseOrder {
		if ts, ok := timings[phase]; ok {
			d := ts - prev
			if d < 0 {
				d = 0
			}
			out[phase] = int64(math.Round(d))
			prev = ts
		}
	}
	return out
}

func profileBuildDiagnosis(entries []profileEvalRecord) profileDiagnosis {
	if len(entries) == 0 {
		return profileDiagnosis{
			SchemaVersion:     2,
			BaselineStartupNS: profileBaselineStartupNS,
			Bottleneck:        nil,
			Phases:            []profilePhaseStats{},
			Anomalies:         []profileAnomaly{},
			Recommendations:   []profileRecommendation{},
			Daemon:            json.RawMessage("null"),
		}
	}

	allDurations := make([]int64, len(entries))
	for i, e := range entries {
		allDurations[i] = e.DurationNS
	}
	sort.Slice(allDurations, func(a, b int) bool { return allDurations[a] < allDurations[b] })
	medianEval := percentileInt64(allDurations, 50)
	p99Eval := percentileInt64(allDurations, 99)

	var withPhases []profileEvalRecord
	for _, e := range entries {
		if len(e.PhaseTimings) > 0 {
			withPhases = append(withPhases, e)
		}
	}

	phases := profileBuildPhaseStats(profileCollectPhaseDurations(withPhases))
	anomalies, longEvalCount := profileBuildAnomalies(entries)
	recommendations := profileBuildRecommendations(phases, longEvalCount)

	return profileDiagnosis{
		SchemaVersion:     2,
		AnalyzedEvals:     len(entries),
		EvalsWithPhases:   len(withPhases),
		BaselineStartupNS: profileBaselineStartupNS,
		MedianEvalNS:      medianEval,
		P99EvalNS:         p99Eval,
		Bottleneck:        profileBottleneckName(phases),
		Phases:            phases,
		Anomalies:         anomalies,
		Recommendations:   recommendations,
		Daemon:            json.RawMessage("null"),
	}
}

func profileCollectPhaseDurations(withPhases []profileEvalRecord) map[string][]int64 {
	phaseDurations := map[string][]int64{}
	for _, p := range profilePhaseOrder {
		phaseDurations[p] = nil
	}
	for _, e := range withPhases {
		durs := profileExtractPhaseDurations(e.PhaseTimings)
		for _, p := range profilePhaseOrder {
			if d, ok := durs[p]; ok {
				phaseDurations[p] = append(phaseDurations[p], d)
			}
		}
	}
	return phaseDurations
}

func profileSortedCopy(arr []int64) []int64 {
	c := append([]int64(nil), arr...)
	sort.Slice(c, func(a, b int) bool { return c[a] < c[b] })
	return c
}

func profileBuildPhaseStats(phaseDurations map[string][]int64) []profilePhaseStats {
	var totalMedian int64
	for _, p := range profilePhaseOrder {
		totalMedian += percentileInt64(profileSortedCopy(phaseDurations[p]), 50)
	}

	phases := make([]profilePhaseStats, 0, len(profilePhaseOrder))
	for _, p := range profilePhaseOrder {
		c := profileSortedCopy(phaseDurations[p])
		med := percentileInt64(c, 50)
		p95 := percentileInt64(c, 95)
		pct := 0
		if totalMedian > 0 {
			pct = int(math.Round(float64(med) / float64(totalMedian) * 100))
		}
		phases = append(phases, profilePhaseStats{Name: p, MedianNS: med, P95NS: p95, PctOfTotal: pct})
	}
	return phases
}

func profileBottleneckName(phases []profilePhaseStats) *string {
	if len(phases) == 0 {
		return nil
	}
	maxIdx := 0
	for i, ph := range phases {
		if ph.MedianNS > phases[maxIdx].MedianNS {
			maxIdx = i
		}
	}
	name := phases[maxIdx].Name
	return &name
}

func profileBuildAnomalies(entries []profileEvalRecord) ([]profileAnomaly, int) {
	anomalies := []profileAnomaly{}
	longCount := 0
	var maxNS int64
	for _, e := range entries {
		if e.DurationNS > 1_000_000_000 {
			longCount++
			if e.DurationNS > maxNS {
				maxNS = e.DurationNS
			}
		}
	}
	if longCount > 0 {
		anomalies = append(anomalies, profileAnomaly{
			Type: "ask-timeout", Count: longCount, MaxNS: maxNS,
			LikelyCause: "ASK decision with dashboard unreachable — eval blocked waiting for human approval",
		})
	}
	highMem := 0
	for _, e := range entries {
		if e.MemoryPeakMB > 150 {
			highMem++
		}
	}
	if highMem > 0 {
		anomalies = append(anomalies, profileAnomaly{
			Type: "high-memory", Count: highMem, MaxNS: 0,
			LikelyCause: fmt.Sprintf("Peak RSS > 150MB — %d evals exceeded memory threshold", highMem),
		})
	}
	return anomalies, longCount
}

func profileSeverity(v, highAbove int64) string {
	if v > highAbove {
		return "high"
	}
	return "medium"
}

func profileBuildRecommendations(phases []profilePhaseStats, longEvalCount int) []profileRecommendation {
	recommendations := []profileRecommendation{}
	phaseByName := map[string]profilePhaseStats{}
	for _, ph := range phases {
		phaseByName[ph.Name] = ph
	}
	if dbOpen, ok := phaseByName["db-open"]; ok && dbOpen.MedianNS > 15_000_000 {
		recommendations = append(recommendations, profileRecommendation{
			Type: "slow-db-open", Severity: profileSeverity(dbOpen.MedianNS, 30_000_000),
			Message:    fmt.Sprintf("Database open is slow (median %s, target <15ms). This may indicate the audit database is large or needs tuning.", fmtNS(dbOpen.MedianNS)),
			FixCommand: "ssg serve  # The persistent daemon keeps the DB connection open, eliminating this cost",
		})
	}
	if rl, ok := phaseByName["rules-load"]; ok && rl.MedianNS > 20_000_000 {
		recommendations = append(recommendations, profileRecommendation{
			Type: "slow-rules-load", Severity: profileSeverity(rl.MedianNS, 40_000_000),
			Message:    fmt.Sprintf("Rule loading is slow (median %s, target <20ms). The eval daemon caches rules in memory — make sure it is running.", fmtNS(rl.MedianNS)),
			FixCommand: "ssg serve  # Start the dashboard/daemon to enable in-memory rule caching",
		})
	}
	if longEvalCount > 0 {
		recommendations = append(recommendations, profileRecommendation{
			Type: "ask-timeout-spike", Severity: profileSeverity(int64(longEvalCount), 5),
			Message:    fmt.Sprintf("%d eval(s) exceeded 1s — likely ASK decisions with dashboard unreachable.", longEvalCount),
			FixCommand: "ssg serve  # Start dashboard, or verify ssg hook eval auto-start logic",
		})
	}
	if ss, ok := phaseByName["session-stats"]; ok && ss.MedianNS > 20_000_000 {
		recommendations = append(recommendations, profileRecommendation{
			Type: "rule-count-scaling", Severity: "low",
			Message:    fmt.Sprintf("session-stats phase median %s — getSessionStats() + readSessionStart() are the tail cost.", fmtNS(ss.MedianNS)),
			FixCommand: "bun run tools/oracle/index.ts getSessionStats  # Investigate query or index coverage",
		})
	}
	return recommendations
}

func profileRenderTerminal(entries []profileEvalRecord, diag profileDiagnosis) {
	fmt.Printf("\nssg Eval Profile  (%d evals analyzed)\n\n", diag.AnalyzedEvals)
	if diag.AnalyzedEvals == 0 {
		fmt.Println("  No eval data yet. Run any ssg eval to start recording.")
		return
	}

	profilePrintLatency(entries)

	if diag.EvalsWithPhases > 0 {
		profilePrintPhaseBreakdown(diag)
	} else {
		fmt.Println("\n  No phase data yet — run one more eval with the new binary to populate.")
	}

	profilePrintAnomalies(diag.Anomalies)
	profilePrintRecommendations(diag.Recommendations)
	fmt.Println()
}

func profilePrintAnomalies(anomalies []profileAnomaly) {
	if len(anomalies) == 0 {
		return
	}
	fmt.Println("\nAnomalies")
	for _, a := range anomalies {
		maxStr := ""
		if a.MaxNS > 0 {
			maxStr = fmt.Sprintf(" (max %s)", fmtNS(a.MaxNS))
		}
		fmt.Printf("  %d× %s: %s%s\n", a.Count, a.Type, a.LikelyCause, maxStr)
	}
}

func profilePrintRecommendations(recommendations []profileRecommendation) {
	if len(recommendations) == 0 {
		return
	}
	fmt.Println("\nRecommendations")
	for _, r := range recommendations {
		sev := "[" + r.Severity + "]"
		if r.Severity == "critical" || r.Severity == "high" {
			sev = "[" + strings.ToUpper(r.Severity) + "]"
		}
		fmt.Printf("  %s %s\n", sev, r.Message)
		fmt.Printf("    fix: %s\n", r.FixCommand)
	}
}

type profileLatencyBucket struct {
	label    string
	min, max int64
}

func profilePrintLatency(entries []profileEvalRecord) {
	durs := make([]int64, len(entries))
	for i, e := range entries {
		durs[i] = e.DurationNS
	}
	buckets := []profileLatencyBucket{
		{"<1ms", 0, 1_000_000},
		{"1-10ms", 1_000_000, 10_000_000},
		{"10-50ms", 10_000_000, 50_000_000},
		{"50-200ms", 50_000_000, 200_000_000},
		{">200ms", 200_000_000, math.MaxInt64},
	}
	fmt.Println("Latency Distribution")
	maxCount := 0
	counts := make([]int, len(buckets))
	for i, b := range buckets {
		for _, d := range durs {
			if d >= b.min && d < b.max {
				counts[i]++
			}
		}
		if counts[i] > maxCount {
			maxCount = counts[i]
		}
	}
	for i, b := range buckets {
		bar := flightBar(counts[i], maxCount, 20)
		suffix := ""
		if b.min >= 200_000_000 && counts[i] > 0 {
			suffix = "  ← OUTLIERS"
		}
		fmt.Printf("  %s %s %4d%s\n", profilePadEnd(b.label, 10), bar, counts[i], suffix)
	}
}

func profilePrintPhaseBreakdown(diag profileDiagnosis) {
	fmt.Printf("\nPhase Breakdown  (median across %d instrumented evals)\n\n", diag.EvalsWithPhases)
	maxNS := int64(1)
	for _, p := range diag.Phases {
		if p.MedianNS > maxNS {
			maxNS = p.MedianNS
		}
	}
	for _, p := range diag.Phases {
		bar := flightBar(int(p.MedianNS), int(maxNS), 20)
		mark := ""
		if diag.Bottleneck != nil && p.Name == *diag.Bottleneck {
			mark = " ← bottleneck"
		}
		fmt.Printf("  %s %s %8s %s%s\n", profilePadEnd(p.Name, 14), bar, fmtNS(p.MedianNS), profilePadEnd(fmt.Sprintf("(%d%%)", p.PctOfTotal), 6), mark)
	}
	fmt.Printf("\n  [startup overhead ~%s — process launch, not capturable inside process]\n", fmtNS(diag.BaselineStartupNS))
}

func profilePadEnd(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

func newMetricsCmd() *cobra.Command {
	var (
		jsonOut bool
		inline  bool
		blocked bool
	)
	cmd := &cobra.Command{
		Use:   "metrics",
		Short: "Show session metrics (evals, blocks, forced, asked)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runMetrics(jsonOut, inline, blocked)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&inline, "inline", false, "one-line summary")
	f.BoolVar(&blocked, "blocked", false, "include blocked-command list")
	return cmd
}

func runMetrics(jsonOut, inline, showBlocked bool) error {
	sessionStart := metricsSessionStart(0)

	database, err := db.Open(config.DBPath())
	if err != nil {
		if inline {
			fmt.Println("session: unavailable")
		} else {
			fmt.Fprintf(os.Stderr, "Failed to retrieve metrics: %v\n", err)
		}
		return nil
	}
	defer database.Close()

	stats := metricsSessionStats(database, sessionStart)

	if inline {
		fmt.Printf("session: %d evals · %d blocked · %d forced\n", stats.evals, stats.blocked, stats.forced)
		return nil
	}

	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"evals":   stats.evals,
			"allowed": stats.allowed,
			"blocked": stats.blocked,
			"forced":  stats.forced,
			"asked":   stats.asked,
			"avg_ns":  stats.avgNS,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Print("\nssg Session Metrics\n\n")
	fmt.Printf("  Evals:    %d\n", stats.evals)
	fmt.Printf("  Allowed:  %d\n", stats.allowed)
	fmt.Printf("  Blocked:  %d\n", stats.blocked)
	fmt.Printf("  Forced:   %d\n", stats.forced)
	fmt.Printf("  Pending:  %d\n\n", stats.asked)

	if showBlocked && (stats.blocked > 0 || stats.forced > 0) {
		metricsPrintBlocked(metricsBlockedCommands(database, sessionStart, 50))
	}
	return nil
}

func metricsPrintBlocked(rows []metricsBlockedRow) {
	if len(rows) == 0 {
		return
	}
	fmt.Print("Blocked Commands:\n\n")
	for i, r := range rows {
		cmd := metricsSummarizeInput(r.input, 80)
		rule := ""
		if r.ruleID != "" {
			rule = " (" + r.ruleID + ")"
		}
		fmt.Printf("  %d. [%s] %s%s\n", i+1, r.decision, cmd, rule)
	}
	fmt.Println()
}

type metricsStats struct {
	evals, allowed, blocked, forced, asked, avgNS int64
}

func metricsSessionStats(database *db.DB, since int64) metricsStats {
	row := database.SQLDB().QueryRowContext(context.Background(), `
		SELECT COUNT(*) AS evals,
		  SUM(CASE WHEN decision IN ('allow','log','shadow') THEN 1 ELSE 0 END) AS allowed,
		  SUM(CASE WHEN decision='block' THEN 1 ELSE 0 END) AS blocked,
		  SUM(CASE WHEN decision='force' THEN 1 ELSE 0 END) AS forced,
		  SUM(CASE WHEN decision='ask' THEN 1 ELSE 0 END) AS asked,
		  COALESCE(CAST(AVG(COALESCE(duration_ns, duration_ms * 1000000)) AS INTEGER), 0) AS avg_ns
		FROM audit_log WHERE timestamp >= ? AND source = 'daemon'`, since)
	var s metricsStats
	var allowed, blocked, forced, asked *int64
	if err := row.Scan(&s.evals, &allowed, &blocked, &forced, &asked, &s.avgNS); err != nil {
		return metricsStats{}
	}
	s.allowed = metricsDeref(allowed)
	s.blocked = metricsDeref(blocked)
	s.forced = metricsDeref(forced)
	s.asked = metricsDeref(asked)
	return s
}

func metricsDeref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

type metricsBlockedRow struct {
	tool, input, ruleID, decision string
}

func metricsBlockedCommands(database *db.DB, since int64, limit int) []metricsBlockedRow {
	rows, err := database.SQLDB().QueryContext(context.Background(), `
		SELECT tool, input, rule_id, decision
		FROM audit_log
		WHERE decision IN ('block', 'force') AND timestamp >= ?
		ORDER BY timestamp DESC, rowid DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []metricsBlockedRow
	for rows.Next() {
		var r metricsBlockedRow
		var ruleID *string
		if err := rows.Scan(&r.tool, &r.input, &ruleID, &r.decision); err != nil {
			continue
		}
		if ruleID != nil {
			r.ruleID = *ruleID
		}
		out = append(out, r)
	}
	return out
}

func metricsSessionStart(fallback int64) int64 {
	if v := os.Getenv("SSG_SESSION_START"); v != "" {
		if ts, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && ts > 0 {
			return ts
		}
	}
	if data, err := os.ReadFile(filepath.Join(os.TempDir(), "ssg-session-start")); err == nil {
		if ts, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && ts > 0 {
			return ts
		}
	}
	return fallback
}

func metricsSummarizeInput(inputJSON string, maxLen int) string {
	var parsed map[string]any
	if json.Unmarshal([]byte(inputJSON), &parsed) != nil || parsed == nil {
		return metricsTruncate(inputJSON, maxLen)
	}
	pattern := metricsStr(parsed["pattern"])
	pathFields := []string{"file_path", "path", "target", "filePath", "notebook_path", "edits"}
	cmdFields := []string{"command", "cmd"}
	pathLike := metricsFirstString(parsed, pathFields)
	if pattern != "" && pathLike != "" {
		return metricsTruncate(pattern+" in "+pathLike, maxLen)
	}
	if cmd := metricsFirstString(parsed, cmdFields); cmd != "" {
		return metricsTruncate(cmd, maxLen)
	}
	if pathLike != "" {
		return metricsTruncate(pathLike, maxLen)
	}
	for _, v := range parsed {
		if s, ok := v.(string); ok && s != "" {
			return metricsTruncate(s, maxLen)
		}
	}
	return metricsTruncate(inputJSON, maxLen)
}

func metricsStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func metricsFirstString(m map[string]any, keys []string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func metricsTruncate(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen-1] + "…"
	}
	return s
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

func newDoctorCmd() *cobra.Command {
	var (
		jsonOut bool
		crashes bool
		fix     bool
		share   bool
	)
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Full system health diagnostic",
		Long: `Full system health diagnostic.

  ssg doctor            full health table (version, hook, rules, daemon, …)
  ssg doctor --share    a compact, copy-paste-ready block to drop into chat or
                        Discord when reporting an issue — the easy way to hand
                        your state to support without retyping cryptic output.
  ssg doctor --json     machine-readable
  ssg doctor --fix      apply idempotent repairs (wire hook, sync rules→DB)`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runDoctor(jsonOut, crashes, fix, share)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&crashes, "crashes", false, "show daemon lifecycle history (audit_log tool=__daemon)")
	f.BoolVar(&fix, "fix", false, "apply idempotent repairs (wire hook, sync rules→DB)")
	f.BoolVar(&share, "share", false, "print a compact, copy-paste-ready report for chat/Discord issue reports")
	return cmd
}

func doctorDaemonRunning(checks []doctorCheck) bool {
	for _, c := range checks {
		if c.Name == "Daemon" && (c.Status == "ok" || c.Status == "warn") {
			return true
		}
	}
	return false
}

func runDoctor(jsonOut, crashes, fix, share bool) error {
	if crashes {
		return doctorCrashHistory(jsonOut)
	}

	cwd, _ := os.Getwd()
	var checks []doctorCheck

	checks = append(checks, doctorCheck{
		Name: "Version", Status: "ok",
		Detail: fmt.Sprintf("ssg v%s on %s/%s (Go)", Version, runtime.GOOS, runtime.GOARCH),
	})

	detectedRoot := config.FindProjectRoot(cwd)
	checks = append(checks, doctorWorkdirDriftChecks(cwd, detectedRoot)...)

	rulesDir := findRulesDir(cwd)
	if rulesDir == "" {
		rulesDir = filepath.Join(cwd, ".sigmashake", "rules")
	}
	checks = append(checks, doctorRuleChecks(rulesDir)...)

	checks = append(checks, doctorHookWiringCheck(cwd))

	checks = append(checks, doctorSQLiteCheck())

	checks = append(checks, doctorDaemonCheck())

	checks = append(checks, doctorAutostartDriftCheck())

	checks = append(checks, doctorDashboardCheck())

	checks = append(checks, doctorCheck{
		Name:   "Process Audit",
		Status: "skip",
		Detail: "Not built into this binary — orphan and duplicate ssg processes are not counted here",
		Fix:    "Check by hand: ps -eo pid,args | grep ssg",
	})

	checks = append(checks, doctorAdapterChecks(cwd, detectedRoot)...)

	checks = append(checks, doctorEngineChecks()...)

	checks = append(checks, doctorHubConnectivity())

	checks = append(checks, doctorLifecycleMarkerCheck())

	checks = append(checks, doctorHubRulesetsCheck())

	dbRuleCount := doctorDBRuleCount()
	_, lintErrFiles, _, _ := doctorLintSummary(rulesDir)
	policyInvalid, lastKnownGood, policyCheck := doctorPolicyCheck(lintErrFiles, dbRuleCount, lintErrFiles > 0 && doctorStarterParseFailed(rulesDir))
	checks = append(checks, policyCheck)
	checks = append(checks, doctorRulesetSignature(rulesDir))
	agentHooks := doctorCollectAgentHooks(cwd, detectedRoot)
	checks = append(checks, agentHooks.Checks...)
	checks = append(checks, doctorAuditAndLastEval()...)

	headline := computeDoctorHeadline(doctorHeadlineInput{
		HookWired:     agentHooks.AnyWired,
		DaemonRunning: doctorDaemonRunning(checks),
		FailClosed:    config.FailClosed(),
		PolicyInvalid: policyInvalid,
		LastKnownGood: lastKnownGood,
	})

	if share {
		doctorRenderShare(checks, headline)
		return nil
	}

	if fix {
		checks = append(checks, doctorApplyFixes(checks, cwd)...)
	}

	doctorEmitReport(checks, headline, jsonOut)
	return nil
}

func doctorWorkdirDriftChecks(cwd, detectedRoot string) []doctorCheck {
	if detectedRoot == "" || detectedRoot == cwd {
		return nil
	}
	rel := cwd
	if strings.HasPrefix(cwd, detectedRoot+string(os.PathSeparator)) {
		rel = filepath.ToSlash(cwd[len(detectedRoot)+1:])
	}
	return []doctorCheck{{
		Name: "Working Directory", Status: "warn",
		Detail: fmt.Sprintf("Shell is in ./%s — project root: %s", rel, detectedRoot),
		Fix:    fmt.Sprintf("Run: cd %s  (or open a new terminal)", detectedRoot),
	}}
}

func doctorRuleChecks(rulesDir string) []doctorCheck {
	localCount := doctorCountRuleFiles(rulesDir)
	checks := []doctorCheck{{
		Name: "Rules (local)", Status: doctorOkWarn(localCount > 0),
		Detail: fmt.Sprintf("%d %s in %s", localCount, doctorPlural("file", localCount), rulesDir),
		Fix:    doctorFixIf(localCount == 0, "Run: ssg init"),
	}}

	globalRulesDir := config.Path("rules")
	globalCount := doctorCountRuleFiles(globalRulesDir)
	checks = append(checks, doctorCheck{
		Name: "Rules (global)", Status: doctorOkWarn(globalCount > 0),
		Detail: fmt.Sprintf("%d %s in %s", globalCount, doctorPlural("file", globalCount), globalRulesDir),
		Fix:    doctorFixIf(globalCount == 0, "Run: ssg hub pull <ruleset-id>"),
	})

	if lintTotal, lintErrFiles, lintWarnVol, lintNonNative := doctorLintSummary(rulesDir); lintTotal > 0 {
		checks = append(checks, doctorLintCheck(lintTotal, lintErrFiles, lintWarnVol, lintNonNative))
	}
	return checks
}

func doctorLintCheck(lintTotal, lintErrFiles, lintWarnVol, lintNonNative int) doctorCheck {
	switch {
	case lintErrFiles > 0:
		return doctorCheck{
			Name: "Rules (lint)", Status: "fail",
			Detail: fmt.Sprintf("%d %s with parse errors", lintErrFiles, doctorPlural("file", lintErrFiles)),
			Fix:    "Run: ssg lint",
		}
	case lintNonNative > 0:
		nativeOK := lintTotal - lintNonNative
		return doctorCheck{
			Name: "Rules (lint)", Status: "warn",
			Detail: fmt.Sprintf("%d/%d native-compatible (%d%%), %d REGEX %s",
				nativeOK, lintTotal, nativeOK*100/lintTotal, lintWarnVol, doctorPlural("warning", lintWarnVol)),
			Fix: "REGEX rules still work — they fall back to the interpreter (not sub-ms native). Run: ssg lint",
		}
	default:
		return doctorCheck{
			Name: "Rules (lint)", Status: "ok",
			Detail: fmt.Sprintf("%d/%d native-compatible (100%%)", lintTotal, lintTotal),
		}
	}
}

func doctorHookWiringCheck(cwd string) doctorCheck {
	wiring := config.CheckHookWiring(cwd)
	switch {
	case wiring.Global:
		return doctorCheck{
			Name: "Governance hook", Status: "ok",
			Detail: "Wired globally (~/.claude/settings.json) — governs Claude Code in every directory",
		}
	case wiring.Project || wiring.ProjectLocal:
		file := wiring.ProjectFile
		if wiring.ProjectLocal && !wiring.Project {
			if wiring.ProjectLocalFile != "" {
				file = wiring.ProjectLocalFile
			}
		}
		return doctorCheck{
			Name: "Governance hook", Status: "ok",
			Detail: fmt.Sprintf("Wired for this project (%s)", file),
			Fix:    "Tip: `ssg init` (without --project-only) wires it globally so the launch directory never matters",
		}
	case doctorClaudeCodePresent():
		return doctorCheck{
			Name: "Governance hook", Status: "fail",
			Detail: "Claude Code is installed but no SSG hook is wired here — tool calls are NOT being governed",
			Fix:    "Run: ssg doctor --fix   (wires it globally; or run `ssg init`)",
		}
	default:
		return doctorCheck{
			Name: "Governance hook", Status: "skip",
			Detail: "No Claude Code install detected (other clients use MCP — see Adapter checks)",
			Fix:    "Only if you use Claude Code: install it, then run: ssg init",
		}
	}
}

func doctorSQLiteCheck() doctorCheck {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return doctorCheck{
			Name: "SQLite DB", Status: "fail",
			Detail: fmt.Sprintf("Cannot open: %v", err),
			Fix:    "Run: ssg init --reset-db",
		}
	}
	var count int64
	_ = database.SQLDB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM rules`).Scan(&count)
	database.Close()
	return doctorCheck{
		Name: "SQLite DB", Status: doctorOkWarn(count > 0),
		Detail: fmt.Sprintf("%d %s in %s", count, doctorPlural("rule", int(count)), config.DBPath()),
		Fix:    doctorFixIf(count == 0, "Run: ssg sync  (or visit Observability → Sync Files → DB)"),
	}
}

func doctorDashboardCheck() doctorCheck {
	up, detail := probeDashboard()
	if up {
		return doctorCheck{Name: "Dashboard", Status: "ok", Detail: detail}
	}
	return doctorCheck{
		Name: "Dashboard", Status: "skip", Detail: detail,
		Fix: "Run: ssg serve   (the dashboard listens on 127.0.0.1:5599; skip is fine if you do not use it)",
	}
}

func doctorEngineChecks() []doctorCheck {
	checks := []doctorCheck{{Name: "Eval Engine", Status: "ok", Detail: "Pure-Go engine (shipped)"}}
	if _, err := exec.LookPath("ssg-eval-server"); err == nil {
		return append(checks, doctorCheck{Name: "Native Engine", Status: "ok", Detail: "Loaded — sub-ms eval available"})
	}
	return append(checks, doctorCheck{Name: "Native Engine", Status: "skip", Detail: "Not found — using Go engine", Fix: "Run: ssg update"})
}

func doctorHubRulesetsCheck() doctorCheck {
	pins, err := doctorReadHubPins()
	if err != nil {
		return doctorCheck{
			Name: "Hub rulesets", Status: "skip",
			Detail: "No hub rulesets installed yet",
			Fix:    "Run: ssg hub pull <ruleset-id>",
		}
	}
	count := len(pins)
	return doctorCheck{
		Name: "Hub rulesets", Status: doctorOkSkip(count > 0),
		Detail: fmt.Sprintf("%d installed (hub-pins.json)", count),
		Fix:    doctorFixIf(count == 0, "Run: ssg hub pull <ruleset-id>"),
	}
}

func doctorDBRuleCount() int64 {
	var dbRuleCount int64
	if database, err := db.Open(config.DBPath()); err == nil {
		_ = database.SQLDB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM rules`).Scan(&dbRuleCount)
		database.Close()
	}
	return dbRuleCount
}

func doctorEmitReport(checks []doctorCheck, headline doctorHeadline, jsonOut bool) {
	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"version":  Version,
			"state":    headline.State,
			"degraded": headline.Degraded,
			"reason":   headline.Reason,
			"checks":   checks,
		}, "", "  ")
		fmt.Println(string(b))
	} else {
		doctorRenderTable(checks, headline)
	}
	if headline.State == "UNGUARDED" || doctorAnyFail(checks) {
		osExit(1)
	}
}

func doctorRenderTable(checks []doctorCheck, headline doctorHeadline) {
	const width = 22
	icons := map[string]string{"ok": "✓", "warn": "⚠", "fail": "✗", "skip": "–"}
	tag := headline.State
	if headline.Degraded {
		tag = headline.State + " (degraded)"
	}
	fmt.Printf("\nssg doctor  v%s\n", Version)
	fmt.Printf("  %s  %s\n\n", tag, headline.Reason)
	for _, c := range checks {
		pad := width - len(c.Name)
		if pad < 1 {
			pad = 1
		}
		fmt.Printf("  %s %s%s%s\n", icons[c.Status], c.Name, strings.Repeat(" ", pad), c.Detail)
		if c.Fix != "" {
			fmt.Printf("     %s  %s\n", strings.Repeat(" ", width), c.Fix)
		}
	}
	fmt.Println(doctorSummaryLine(checks) + "\n")
}

func doctorSummaryLine(checks []doctorCheck) string {
	ok, warn, fail, skip := doctorCountStatuses(checks)
	line := fmt.Sprintf("\n  %d ok", ok)
	if warn > 0 {
		line += fmt.Sprintf(", %d %s", warn, doctorPlural("warning", warn))
	}
	if fail > 0 {
		line += fmt.Sprintf(", %d %s", fail, doctorPlural("failure", fail))
	}
	if skip > 0 {
		line += fmt.Sprintf(", %d skipped", skip)
	}
	return line
}

func doctorCountStatuses(checks []doctorCheck) (ok, warn, fail, skip int) {
	for _, c := range checks {
		switch c.Status {
		case "ok":
			ok++
		case "warn":
			warn++
		case "fail":
			fail++
		case "skip":
			skip++
		}
	}
	return ok, warn, fail, skip
}

func doctorAdapterChecks(cwd, detectedRoot string) []doctorCheck {
	home := config.Home()
	active := config.DetectClient()
	defs := doctorAdapterDefs(home, cwd, detectedRoot)
	var out []doctorCheck
	for _, d := range defs {
		envDetected := active == d.name
		installDetected := d.installed()
		var status, detail, fix string
		switch {
		case envDetected:
			status, detail = "ok", "Active session"
		case installDetected:
			status, detail = "ok", "Installed (not in active session)"
		default:
			status, detail = "skip", "Not detected"
			fix = "Only if you use " + d.name + ": install it, then start a session with it"
		}
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		out = append(out, doctorCheck{Name: "Adapter: " + d.name, Status: status, Detail: detail, Fix: fix})
	}
	return out
}

type doctorAdapterDef struct {
	name      string
	installed func() bool
}

func doctorBinOnPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func doctorAdapterDefs(home, cwd, detectedRoot string) []doctorAdapterDef {
	return []doctorAdapterDef{
		{"claude-code", func() bool { return doctorBinOnPath("claude") || doctorExists(filepath.Join(home, ".claude")) }},
		{"antigravity", func() bool { return doctorAntigravityInstalled(home, cwd, detectedRoot) }},
		{"codex", func() bool { return doctorBinOnPath("codex") || doctorExists(filepath.Join(home, ".codex")) }},
		{"cursor", func() bool { return doctorExists(filepath.Join(home, ".cursor")) }},
		{"grok-bot", func() bool {
			return doctorExists(filepath.Join(home, ".cursor")) || os.Getenv("GROK_BOT") != "" || os.Getenv("CURSOR_SESSION_ID") != ""
		}},
	}
}

func doctorAntigravityInstalled(home, cwd, detectedRoot string) bool {
	base := detectedRoot
	if base == "" {
		base = cwd
	}
	cands := []string{filepath.Join(home, ".gemini", "antigravity")}
	if v := os.Getenv("APPDATA"); v != "" {
		cands = append(cands, filepath.Join(v, "Google", "Antigravity"))
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		cands = append(cands, filepath.Join(v, "Google", "Antigravity"))
	}
	for _, c := range cands {
		if doctorExists(c) {
			return true
		}
	}
	return doctorExists(filepath.Join(base, ".gemini", "settings.json"))
}

func doctorHubConnectivity() doctorCheck {
	url := os.Getenv("SSG_HUB_API_URL")
	if url == "" {
		return doctorCheck{Name: "Hub connectivity", Status: "skip", Detail: "No hub API configured (SSG_HUB_API_URL is unset)"}
	}
	const hubFix = "Check network access to the hub API in SSG_HUB_API_URL. Hub pulls need it; local rules still work"
	req, err := http.NewRequest(http.MethodGet, url+"/rulesets?limit=1", nil)
	if err != nil {
		return doctorCheck{Name: "Hub connectivity", Status: "warn", Detail: "request build failed", Fix: hubFix}
	}
	req.Header.Set("User-Agent", "ssg/"+Version)
	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		return doctorCheck{Name: "Hub connectivity", Status: "warn", Detail: fmt.Sprintf("Unreachable: %v", err), Fix: hubFix}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return doctorCheck{Name: "Hub connectivity", Status: "ok", Detail: fmt.Sprintf("hub API reachable (%d)", resp.StatusCode)}
	}
	return doctorCheck{Name: "Hub connectivity", Status: "warn", Detail: fmt.Sprintf("HTTP %d from the hub API", resp.StatusCode), Fix: hubFix}
}

func doctorReadHubPins() (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(config.Path("hub-pins.json"))
	if err != nil {
		return nil, err
	}
	var pins map[string]json.RawMessage
	if err := json.Unmarshal(data, &pins); err != nil {
		return nil, err
	}
	return pins, nil
}

func doctorApplyFixes(checks []doctorCheck, cwd string) []doctorCheck {
	var actions []doctorCheck

	hookFailed, dbNotOk := doctorFixFlags(checks)

	if hookFailed {
		actions = append(actions, doctorCheck{
			Name: "Fix: governance hook", Status: "warn",
			Detail: "Hook wiring repair not available in this build — run `ssg init` to wire the hook",
			Fix:    "Run: ssg init",
		})
	}

	if dbNotOk {
		actions = append(actions, doctorFixRulesToDB(cwd)...)
	}

	if lcAction := doctorRepairLifecycleMarker(); lcAction != nil {
		actions = append(actions, *lcAction)
	}

	if len(actions) == 0 {
		actions = append(actions, doctorCheck{
			Name: "Fix", Status: "ok",
			Detail: "Nothing to repair — governance hook and rules look healthy.",
		})
	}
	return actions
}

func doctorFixFlags(checks []doctorCheck) (hookFailed, dbNotOk bool) {
	for _, c := range checks {
		if c.Name == "Governance hook" && c.Status == "fail" {
			hookFailed = true
		}
		if c.Name == "SQLite DB" && c.Status != "ok" {
			dbNotOk = true
		}
	}
	return hookFailed, dbNotOk
}

func doctorFixRulesToDB(cwd string) []doctorCheck {
	rd := findRulesDir(cwd)
	if rd == "" {
		return nil
	}
	fileRules := certifyLoadRulesFromDir(rd)
	if len(fileRules) == 0 {
		return nil
	}
	database, err := db.Open(config.DBPath())
	if err != nil {
		return []doctorCheck{{Name: "Fix: rules → DB", Status: "fail", Detail: err.Error(), Fix: doctorSupportFix}}
	}
	n := 0
	for _, r := range fileRules {
		if database.UpsertRule(context.Background(), r) == nil {
			n++
		}
	}
	database.Close()
	return []doctorCheck{{
		Name: "Fix: rules → DB", Status: "ok",
		Detail: fmt.Sprintf("Synced %d %s from %s", n, doctorPlural("rule", n), rd),
	}}
}

func doctorLifecycleMarkerCheck() doctorCheck {
	read := lifecycle.ReadForAdoptSpawn()
	switch {
	case read.FailClosed:
		return doctorCheck{
			Name: "Lifecycle marker", Status: "fail",
			Detail: fmt.Sprintf("Unreadable/corrupt (%v)", read.Err),
			Fix:    "Run: ssg doctor --fix",
		}
	case read.LegacyNormal, read.Marker.State == lifecycle.StateNormal:
		return doctorCheck{Name: "Lifecycle marker", Status: "ok", Detail: "NORMAL"}
	case read.Marker.State == lifecycle.StateQuiescing:
		return doctorCheck{
			Name: "Lifecycle marker", Status: "warn",
			Detail: fmt.Sprintf("QUIESCING (operation %s, owner pid %d)", read.Marker.OperationID, read.Marker.OwnerPID),
			Fix:    "If the owning uninstall crashed, run: ssg doctor --fix",
		}
	default:
		return doctorCheck{Name: "Lifecycle marker", Status: "warn", Detail: string(read.Marker.State), Fix: doctorSupportFix}
	}
}

const doctorSupportFix = "Run: ssg doctor --share and send the block to support"

func doctorRepairLifecycleMarker() *doctorCheck {
	result, err := lifecycle.RepairAbandonedQuiescing(doctorResumeCleanupSteps)
	if err != nil {
		return &doctorCheck{Name: "Fix: lifecycle marker", Status: "fail", Detail: err.Error(), Fix: doctorSupportFix}
	}
	switch result.Action {
	case "not-applicable":
		return nil
	case "refused-corrupt":
		return &doctorCheck{
			Name: "Fix: lifecycle marker", Status: "fail",
			Detail: "Marker is corrupt/unreadable — refusing to guess a state: " + result.Detail,
			Fix:    doctorSupportFix,
		}
	case "refused-owner-alive":
		return &doctorCheck{
			Name: "Fix: lifecycle marker", Status: "warn",
			Detail: "Not repairing — " + result.Detail,
			Fix:    "Wait for the owning ssg process to exit, then run: ssg doctor --fix",
		}
	case "resumed-cleanup":
		detail := "Abandoned QUIESCING operation resumed and completed → REMOVED"
		if result.Detail != "" {
			detail += " (caveat: " + result.Detail + ")"
		}
		return &doctorCheck{Name: "Fix: lifecycle marker", Status: "ok", Detail: detail}
	case "resume-failed":
		return &doctorCheck{
			Name: "Fix: lifecycle marker", Status: "fail",
			Detail: "Resume attempted but cleanup failed (marker stays QUIESCING): " + result.Detail,
			Fix:    doctorSupportFix,
		}
	default:
		return &doctorCheck{Name: "Fix: lifecycle marker", Status: "warn", Detail: result.Action, Fix: doctorSupportFix}
	}
}

func doctorResumeCleanupSteps(steps []string) (caveat string, err error) {
	cwd, cwdErr := uninstallGetwd()
	if cwdErr != nil {
		return "", fmt.Errorf("determine current project directory: %w", cwdErr)
	}
	home := config.Home()
	caveats := make([]string, 0, len(steps))

	for _, step := range steps {
		caveats = append(caveats, doctorResumeOneStep(step, home, cwd)...)
	}
	return strings.Join(caveats, "; "), nil
}

func doctorResumeOneStep(step, home, cwd string) []string {
	switch step {
	case lifecycle.StepHookStrip:
		for _, f := range uninstallDiscoverSettingsFiles(nil) {
			uninstallRemoveSsgHooksFromSettings(f)
			uninstallUnmergeClaudeCodePermissions(f)
		}
		uninstallRemoveGeminiMcpEntry(home)
		if _, codexErr := codexUninstallNativeTOML(cwd); codexErr != nil {
			return []string{fmt.Sprintf("hook-strip (codex): %v", codexErr)}
		}
	case lifecycle.StepAutostartDisable:
		uninstallDisableSystemdUnitStep(home)
		uninstallRemoveAutostartEntry(home)
		uninstallRemoveWindowsDesktopAutostartStep()
	case lifecycle.StepEvalDaemonStop:
		if daemonErr := uninstallDaemonStopStep(); daemonErr != nil {
			return []string{fmt.Sprintf("eval-daemon-stop: %v", daemonErr)}
		}
	case lifecycle.StepServeStopAttempt:
		if ok, serveCaveat := uninstallServeShutdownStep(serveDefaultPort, "doctor-resume"); !ok {
			return []string{"serve-stop-attempt: " + serveCaveat}
		}
	default:
	}
	return nil
}

func certifyLoadRulesFromDir(dir string) []db.Rule {
	return loadGatingDBRules(certifyResolveRulesDir(dir), false)
}

func certifyResolveRulesDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

func doctorCrashHistory(jsonOut bool) error {
	database, err := db.Open(config.DBPath())
	if err != nil {
		doctorCrashReadFailed(err, jsonOut)
		osExit(1)
	}
	defer database.Close()

	rows, err := database.SQLDB().QueryContext(context.Background(), `
		SELECT timestamp, input FROM audit_log
		WHERE tool = '__daemon'
		ORDER BY timestamp DESC
		LIMIT 50`)
	if err != nil {
		doctorCrashReadFailed(err, jsonOut)
		osExit(1)
	}
	defer rows.Close()

	var lr []doctorLifecycleRow
	for rows.Next() {
		var r doctorLifecycleRow
		if err := rows.Scan(&r.ts, &r.input); err == nil {
			lr = append(lr, r)
		}
	}

	if jsonOut {
		doctorCrashPrintJSON(lr)
		return nil
	}

	doctorCrashPrintText(lr)
	return nil
}

func doctorCrashPrintText(lr []doctorLifecycleRow) {
	fmt.Print("\nssg doctor --crashes  daemon lifecycle history\n\n")
	if len(lr) == 0 {
		fmt.Print("  No daemon lifecycle events found in audit_log.\n\n")
		return
	}
	for _, r := range lr {
		date := time.Unix(r.ts, 0).Format("2006-01-02 15:04:05")
		detail := doctorParseLifecycle(r.input)
		icon := "✓"
		if strings.Contains(detail, "crash") || strings.Contains(detail, "panic") || strings.Contains(detail, "unhandled") {
			icon = "✗"
		}
		fmt.Printf("  %s  %s  %s\n", icon, date, detail)
	}
	fmt.Println()
}

type doctorLifecycleRow struct {
	ts    int64
	input *string
}

func doctorCrashReadFailed(err error, jsonOut bool) {
	msg := fmt.Sprintf("Cannot read audit_log: %v", err)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"error": msg, "events": []any{}})
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
	}
}

func doctorCrashPrintJSON(lr []doctorLifecycleRow) {
	events := make([]map[string]any, 0, len(lr))
	for _, r := range lr {
		events = append(events, map[string]any{
			"timestamp": r.ts,
			"date":      time.Unix(r.ts, 0).UTC().Format(time.RFC3339),
			"detail":    doctorParseLifecycle(r.input),
		})
	}
	if events == nil {
		events = []map[string]any{}
	}
	b, _ := json.MarshalIndent(map[string]any{"events": events}, "", "  ")
	fmt.Println(string(b))
}

func doctorParseLifecycle(input *string) string {
	if input == nil || *input == "" {
		return "(no detail)"
	}
	var p struct {
		Event  string `json:"event"`
		Detail string `json:"detail"`
		PID    int    `json:"pid"`
	}
	if json.Unmarshal([]byte(*input), &p) != nil {
		return *input
	}
	var parts []string
	if p.Event != "" {
		parts = append(parts, p.Event)
	}
	if p.Detail != "" {
		parts = append(parts, p.Detail)
	}
	if p.PID != 0 {
		parts = append(parts, fmt.Sprintf("pid=%d", p.PID))
	}
	if len(parts) == 0 {
		return *input
	}
	return strings.Join(parts, " — ")
}

func doctorCountRuleFiles(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".rules") {
			count++
		}
	}
	return count
}

func doctorClaudeCodePresent() bool {
	if _, err := exec.LookPath("claude"); err == nil {
		return true
	}
	return doctorExists(filepath.Join(config.Home(), ".claude"))
}

func doctorExists(p string) bool { _, err := os.Stat(p); return err == nil }

func doctorOkWarn(b bool) string {
	if b {
		return "ok"
	}
	return "warn"
}

func doctorOkSkip(b bool) string {
	if b {
		return "ok"
	}
	return "skip"
}

func doctorFixIf(cond bool, fix string) string {
	if cond {
		return fix
	}
	return ""
}

func doctorPlural(word string, n int) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func doctorAnyFail(checks []doctorCheck) bool {
	for _, c := range checks {
		if c.Status == "fail" {
			return true
		}
	}
	return false
}

func doctorLintSummary(rulesDir string) (totalRules, errFiles, warnVol, nonNative int) {
	if rulesDir == "" {
		return 0, 0, 0, 0
	}
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return 0, 0, 0, 0
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		res := lintFile(filepath.Join(rulesDir, e.Name()))
		totalRules += res.Rules
		if len(res.Errors) > 0 {
			errFiles++
		}
		warnVol += len(res.Warnings)
		nonNative += res.NonNative
	}
	return totalRules, errFiles, warnVol, nonNative
}

func doctorRenderShare(checks []doctorCheck, headline doctorHeadline) {
	home := config.Home()
	redact := func(s string) string {
		if home != "" {
			s = strings.ReplaceAll(s, home, "~")
		}
		return s
	}

	ok, warn, fail, skip := doctorCountStatuses(checks)

	var b strings.Builder
	b.WriteString("```\n")
	fmt.Fprintf(&b, "SSG doctor · %s · v%s · %s/%s · mode: %s\n",
		headline.State, Version, runtime.GOOS, runtime.GOARCH, strings.ToUpper(readModeState()))
	doctorShareStatusLine(&b, ok, warn, fail, skip)

	likely := doctorShareProblemLines(&b, checks, redact)

	for _, c := range checks {
		if c.Name == "Rules (lint)" && c.Status == "ok" {
			fmt.Fprintf(&b, "✓ %s — %s\n", c.Name, redact(c.Detail))
		}
	}
	if fail == 0 && warn == 0 {
		b.WriteString("✓ all checks pass\n")
	}
	if likely != "" {
		fmt.Fprintf(&b, "likely: %s\n", likely)
	}
	fmt.Fprintf(&b, "ref: %s · %s\n", doctorShareFingerprint(checks), time.Now().UTC().Format("2006-01-02T15:04Z"))
	b.WriteString("```")

	fmt.Fprintln(os.Stderr, "Copy the block below into chat / Discord to report your issue:")
	fmt.Fprintln(os.Stdout, b.String())
}

func doctorShareStatusLine(b *strings.Builder, ok, warn, fail, skip int) {
	fmt.Fprintf(b, "status: %d ok", ok)
	if warn > 0 {
		fmt.Fprintf(b, " · %d warn", warn)
	}
	if fail > 0 {
		fmt.Fprintf(b, " · %d fail", fail)
	}
	if skip > 0 {
		fmt.Fprintf(b, " · %d skip", skip)
	}
	b.WriteByte('\n')
}

func doctorShareProblemLines(b *strings.Builder, checks []doctorCheck, redact func(string) string) string {
	icons := map[string]string{"fail": "✗", "warn": "⚠"}
	likely := ""
	for _, want := range []string{"fail", "warn"} {
		for _, c := range checks {
			if c.Status != want {
				continue
			}
			fmt.Fprintf(b, "%s %s — %s\n", icons[want], c.Name, redact(c.Detail))
			if likely == "" && c.Fix != "" {
				likely = redact(c.Fix)
			}
		}
	}
	return likely
}

func doctorShareFingerprint(checks []doctorCheck) string {
	h := sha256.New()
	fmt.Fprintf(h, "v%s/%s/%s", Version, runtime.GOOS, runtime.GOARCH)
	for _, c := range checks {
		fmt.Fprintf(h, "|%s=%s", c.Name, c.Status)
	}
	return "d-" + hex.EncodeToString(h.Sum(nil))[:6]
}

type tuneRuleHealth struct {
	Name          string `json:"name"`
	FilePath      string `json:"file_path"`
	Enabled       bool   `json:"enabled"`
	Triggers      int64  `json:"triggers"`
	Overrides     int64  `json:"overrides"`
	LastTriggerTs *int64 `json:"last_trigger_ts"`
	CreatedTs     *int64 `json:"created_ts"`
	Category      string `json:"category"`
}

func newTuneCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "tune",
		Short: "Rule health check — effective / noisy / dormant / new rules",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runTune(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func runTune(jsonOut bool) error {
	rules := tuneLoadRuleHealth()

	if jsonOut {
		if rules == nil {
			rules = []tuneRuleHealth{}
		}
		b, _ := json.MarshalIndent(map[string]any{"rules": rules}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	rulesDir := defaultRulesDir()
	if len(rules) == 0 {
		fmt.Printf("No rules found in %s/\n", rulesDir)
		fmt.Println("Run ssg setup to install rulesets.")
		return nil
	}

	fmt.Println("ssg tune  Rule Health Check")
	fmt.Println("(non-interactive snapshot — TUI navigation not available in this build)")
	fmt.Println()
	for _, r := range rules {
		icon := tuneCategoryIcon(r.Category)
		triggerStr := "0 triggers"
		if r.Triggers > 0 {
			triggerStr = fmt.Sprintf("%d %s", r.Triggers, doctorPlural("trigger", int(r.Triggers)))
		}
		overStr := ""
		if r.Overrides > 0 {
			overStr = fmt.Sprintf(", %d %s", r.Overrides, doctorPlural("override", int(r.Overrides)))
		}
		label := tuneCategoryLabel(r)
		fmt.Printf("  %s %s%s%s  [%s]\n", icon, profilePadEnd(r.Name, 36), triggerStr, overStr, label)
	}
	fmt.Println()
	fmt.Println("Run ssg sync to reload rules into the engine.")
	return nil
}

func tuneCategoryIcon(cat string) string {
	switch cat {
	case "effective":
		return "✅"
	case "noisy":
		return "🟡"
	case "dormant":
		return "⚫"
	case "new":
		return "🆕"
	default:
		return "◌"
	}
}

func tuneCategoryLabel(r tuneRuleHealth) string {
	switch r.Category {
	case "effective":
		return "effective"
	case "noisy":
		return fmt.Sprintf("noisy — force-allowed %d/%d", r.Overrides, r.Triggers)
	case "dormant":
		return "dormant — never fired"
	case "new":
		return "new — no signal yet"
	default:
		return "disabled"
	}
}

func tuneLoadRuleHealth() []tuneRuleHealth {
	dir := defaultRulesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	nowS := time.Now().Unix()
	rules := tuneReadRuleFiles(dir, entries)

	if database, err := db.Open(config.DBPath()); err == nil {
		tuneOverlayAuditStats(database, rules, nowS)
		database.Close()
	}

	for i := range rules {
		rules[i].Category = tuneCategoryFor(&rules[i], nowS)
	}

	order := map[string]int{"noisy": 0, "effective": 1, "dormant": 2, "new": 3, "disabled": 4}
	sort.SliceStable(rules, func(a, b int) bool {
		if order[rules[a].Category] != order[rules[b].Category] {
			return order[rules[a].Category] < order[rules[b].Category]
		}
		return rules[a].Name < rules[b].Name
	})
	return rules
}

func tuneReadRuleFiles(dir string, entries []os.DirEntry) []tuneRuleHealth {
	var rules []tuneRuleHealth
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		filePath := filepath.Join(dir, e.Name())
		data, rerr := os.ReadFile(filePath)
		if rerr != nil {
			continue
		}
		var createdTs *int64
		if fi, serr := os.Stat(filePath); serr == nil {
			t := fi.ModTime().Unix()
			createdTs = &t
		}
		for _, parsed := range parseRuleHeaders(string(data), filePath) {
			cat := "dormant"
			if !parsed.Enabled {
				cat = "disabled"
			}
			rules = append(rules, tuneRuleHealth{
				Name:      parsed.ID,
				FilePath:  filePath,
				Enabled:   parsed.Enabled,
				CreatedTs: createdTs,
				Category:  cat,
			})
		}
	}
	return rules
}

type tuneTriggerAgg struct {
	triggers, overrides, lastTs int64
}

func tuneOverlayAuditStats(database *db.DB, rules []tuneRuleHealth, nowS int64) {
	weekStart := nowS - 7*24*60*60
	rows, qerr := database.SQLDB().QueryContext(context.Background(), `
			SELECT rule_id, decision, COUNT(*) as cnt, MAX(timestamp) as last_ts
			FROM audit_log
			WHERE timestamp >= ? AND rule_id IS NOT NULL
			GROUP BY rule_id, decision`, weekStart)
	if qerr != nil {
		return
	}
	triggerMap := map[string]*tuneTriggerAgg{}
	for rows.Next() {
		var ruleID, decision string
		var cnt, lastTs int64
		if rows.Scan(&ruleID, &decision, &cnt, &lastTs) != nil {
			continue
		}
		a := triggerMap[ruleID]
		if a == nil {
			a = &tuneTriggerAgg{}
			triggerMap[ruleID] = a
		}
		if decision != "allow" {
			a.triggers += cnt
		}
		if decision == "force" {
			a.overrides += cnt
		}
		if lastTs > a.lastTs {
			a.lastTs = lastTs
		}
	}
	rows.Close()
	for i := range rules {
		if a := triggerMap[rules[i].Name]; a != nil {
			rules[i].Triggers = a.triggers
			rules[i].Overrides = a.overrides
			ts := a.lastTs
			rules[i].LastTriggerTs = &ts
		}
	}
}

func tuneCategoryFor(r *tuneRuleHealth, nowS int64) string {
	const oneDayS = int64(24 * 60 * 60)
	switch {
	case !r.Enabled:
		return "disabled"
	case r.CreatedTs != nil && nowS-*r.CreatedTs < oneDayS && r.Triggers == 0:
		return "new"
	case r.Triggers > 0 && float64(r.Overrides)/float64(r.Triggers) >= 0.5:
		return "noisy"
	case r.Triggers > 0:
		return "effective"
	default:
		return "dormant"
	}
}

const (
	bundleKind          = "ssg-config-bundle"
	bundleFormatVersion = 1
	bundleDefaultFile   = "ssg-config-bundle.json"
)

type bundleFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type configBundle struct {
	Kind          string          `json:"kind"`
	FormatVersion int             `json:"formatVersion"`
	SSGVersion    string          `json:"ssgVersion"`
	ExportedAt    string          `json:"exportedAt"`
	Label         string          `json:"label,omitempty"`
	Config        *string         `json:"config"`
	Rules         []bundleFile    `json:"rules"`
	Presets       []bundleFile    `json:"presets"`
	HubPins       json.RawMessage `json:"hubPins"`
}

var bundleRuleFileNameRE = lazyRe(`^[A-Za-z0-9][A-Za-z0-9._-]*\.rules$`)

type bundlePaths struct {
	sigmashakeDir string
	rulesDir      string
	presetsDir    string
	configPath    string
}

func cliProjectCwd() string {
	if v := os.Getenv("SSG_PROJECT_CWD"); v != "" {
		return v
	}
	cwd, _ := os.Getwd()
	return cwd
}

func bundleResolvePaths() bundlePaths {
	cwd := cliProjectCwd()
	rulesDir := findRulesDir(cwd)
	if rulesDir == "" {
		rulesDir = filepath.Join(cwd, ".sigmashake", "rules")
	}
	abs, err := filepath.Abs(rulesDir)
	if err == nil {
		rulesDir = abs
	}
	sigmashakeDir := filepath.Dir(rulesDir)
	return bundlePaths{
		sigmashakeDir: sigmashakeDir,
		rulesDir:      rulesDir,
		presetsDir:    filepath.Join(sigmashakeDir, "presets"),
		configPath:    filepath.Join(sigmashakeDir, "config.toml"),
	}
}

func newExportCmd() *cobra.Command {
	var (
		label                      string
		noConfig, noPresets, noHub bool
		jsonOut                    bool
		out                        string
		fleetPayload               bool
		fleetDir                   string
	)
	cmd := &cobra.Command{
		Use:   "export [file]",
		Short: "Bundle config.toml + rules + presets + hub-pins to a JSON file (no secrets)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if fleetPayload {
				if len(args) > 0 || out != "" || jsonOut {
					return fmt.Errorf("export: --fleet-payload takes only --fleet-dir (not a file, --out or --json)")
				}
				return exportFleetPayload(fleetDir)
			}
			var positional string
			if len(args) > 0 {
				positional = args[0]
			}
			return runExport(positional, label, !noConfig, !noPresets, !noHub, jsonOut, out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&label, "label", "", "embed a human label")
	f.BoolVar(&noConfig, "no-config", false, "exclude config.toml")
	f.BoolVar(&noPresets, "no-presets", false, "exclude presets/")
	f.BoolVar(&noHub, "no-hub", false, "exclude the installed hub-pin list")
	f.BoolVar(&jsonOut, "json", false, "print a machine-readable result line")
	f.StringVar(&out, "out", "", "output path (alternative to the positional arg)")
	f.BoolVar(&fleetPayload, "fleet-payload", false, "write the effective rules as fleet policy payloads (policies/*.json, all-rules.json, manifest.json)")
	f.StringVar(&fleetDir, "fleet-dir", "", "output dir for --fleet-payload (default ~/.sigmashake/fleet-migration)")
	return cmd
}

func runExport(positional, label string, includeConfig, includePresets, includeHub, jsonOut bool, out string) error {
	bundle := bundleBuild(includeConfig, includePresets, includeHub, label)
	b, _ := json.MarshalIndent(bundle, "", "  ")
	jsonStr := string(b) + "\n"

	toStdout := positional == "-" || out == "-"
	if toStdout {
		fmt.Print(jsonStr)
		return nil
	}

	outArg := out
	if outArg == "" {
		outArg = positional
	}
	if outArg == "" {
		outArg = bundleDefaultFile
	}
	outPath, _ := filepath.Abs(outArg)

	if err := os.WriteFile(outPath, []byte(jsonStr), 0o644); err != nil {
		if jsonOut {
			j, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			fmt.Println(string(j))
		} else {
			fmt.Fprintf(os.Stderr, "[ssg] export failed: %v\n", err)
		}
		osExit(1)
	}

	if jsonOut {
		j, _ := json.Marshal(map[string]any{
			"ok":      true,
			"path":    outPath,
			"rules":   len(bundle.Rules),
			"presets": len(bundle.Presets),
			"config":  bundle.Config != nil,
		})
		fmt.Println(string(j))
		return nil
	}

	fmt.Printf("[ssg] Exported your SSG settings → %s\n\n", outPath)
	fmt.Println(bundleSummarize(bundle))
	fmt.Println()
	fmt.Printf("Share this file. The recipient applies it with:\n  ssg import %s\n", outArg)
	return nil
}

func bundleBuild(includeConfig, includePresets, includeHub bool, label string) configBundle {
	paths := bundleResolvePaths()

	var config *string
	if includeConfig {
		if data, err := os.ReadFile(paths.configPath); err == nil {
			s := string(data)
			config = &s
		}
	}

	hubPins := json.RawMessage("null")
	if includeHub {
		if data, err := os.ReadFile(bundleHubPinsPath()); err == nil {
			var probe any
			if json.Unmarshal(data, &probe) == nil {
				hubPins = json.RawMessage(data)
			}
		}
	}

	presets := []bundleFile{}
	if includePresets {
		presets = bundleReadRuleFiles(paths.presetsDir)
	}

	return configBundle{
		Kind:          bundleKind,
		FormatVersion: bundleFormatVersion,
		SSGVersion:    Version,
		ExportedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		Label:         label,
		Config:        config,
		Rules:         bundleReadRuleFiles(paths.rulesDir),
		Presets:       presets,
		HubPins:       hubPins,
	}
}

func bundleHubPinsPath() string { return config.Path("hub-pins.json") }

func bundleReadRuleFiles(dir string) []bundleFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []bundleFile{}
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && bundleRuleFileNameRE().MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := []bundleFile{}
	for _, name := range names {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			out = append(out, bundleFile{Name: name, Content: string(data)})
		}
	}
	return out
}

func bundleHubPinIDs(hubPins json.RawMessage) []string {
	var ids []string
	pushFrom := func(arr []json.RawMessage) {
		for _, entry := range arr {
			var s string
			if json.Unmarshal(entry, &s) == nil {
				ids = append(ids, s)
				continue
			}
			var obj struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			}
			if json.Unmarshal(entry, &obj) == nil {
				if obj.ID != "" {
					ids = append(ids, obj.ID)
				} else if obj.Slug != "" {
					ids = append(ids, obj.Slug)
				}
			}
		}
	}
	var asArray []json.RawMessage
	if json.Unmarshal(hubPins, &asArray) == nil {
		pushFrom(asArray)
		return ids
	}
	var asObj struct {
		Pins []json.RawMessage `json:"pins"`
	}
	if json.Unmarshal(hubPins, &asObj) == nil {
		pushFrom(asObj.Pins)
	}
	return ids
}

func bundleSummarize(b configBundle) string {
	pins := bundleHubPinIDs(b.HubPins)
	cfg := "—"
	if b.Config != nil {
		cfg = "included"
	}
	pinDetail := ""
	if len(pins) > 0 {
		pinDetail = " (" + strings.Join(pins, ", ") + ")"
	}
	return strings.Join([]string{
		fmt.Sprintf("config.toml : %s", cfg),
		fmt.Sprintf("rules       : %d", len(b.Rules)),
		fmt.Sprintf("presets     : %d", len(b.Presets)),
		fmt.Sprintf("hub rulesets: %d%s", len(pins), pinDetail),
	}, "\n")
}

type bundleApplyPlanItem struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

type bundleApplyResult struct {
	DryRun    bool                  `json:"dryRun"`
	Mode      string                `json:"mode"`
	Plan      []bundleApplyPlanItem `json:"plan"`
	BackupDir *string               `json:"backupDir"`
	Counts    struct {
		Added   int `json:"added"`
		Updated int `json:"updated"`
		Removed int `json:"removed"`
		Skipped int `json:"skipped"`
	} `json:"counts"`
}

func newImportCmd() *cobra.Command {
	var (
		dryRun, replace, yes       bool
		noConfig, noPresets, stdin bool
		jsonOut                    bool
	)
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Apply a shared config bundle from ssg export",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var src string
			if len(args) > 0 {
				src = args[0]
			}
			return runImport(src, dryRun, replace, yes, !noConfig, !noPresets, stdin, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&dryRun, "dry-run", "n", false, "preview without applying")
	f.BoolVar(&replace, "replace", false, "mirror the bundle (prune local-only rules)")
	f.BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	f.BoolVar(&noConfig, "no-config", false, "do not apply config.toml")
	f.BoolVar(&noPresets, "no-presets", false, "do not apply presets")
	f.BoolVar(&stdin, "stdin", false, "read the bundle from stdin")
	f.BoolVar(&jsonOut, "json", false, "machine-readable output")
	return cmd
}

func exitOnInvalidBundleRules(bundle *configBundle) {
	msg := bundleInvalidRules("rules", bundle.Rules) + bundleInvalidRules("presets", bundle.Presets)
	if msg != "" {
		fmt.Fprintf(os.Stderr, "[ssg] invalid bundle: %s\n", msg)
		osExit(1)
	}
}

func runImport(src string, dryRun, replace, yes, includeConfig, includePresets, stdinFlag, jsonOut bool) error {
	raw, err := bundleReadImportSource(src, stdinFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] cannot read bundle: %v\n", err)
		osExit(1)
	}

	bundle, verr := bundleValidate(raw)
	if verr != "" {
		fmt.Fprintf(os.Stderr, "[ssg] invalid bundle: %s\n", verr)
		osExit(1)
	}
	exitOnInvalidBundleRules(bundle)

	mode := bundleImportMode(replace)

	preview := bundleApply(*bundle, mode, true, includeConfig, includePresets)
	changes := preview.Counts.Added + preview.Counts.Updated + preview.Counts.Removed

	if jsonOut && dryRun {
		j, _ := json.Marshal(bundleResultWithOK(preview))
		fmt.Println(string(j))
		return nil
	}

	fmt.Printf("Plan (%s):\n%s\n", mode, bundleFmtPlan(preview.Plan))

	if dryRun {
		fmt.Printf("\n(dry run — nothing written; %d change(s) would apply)\n", changes)
		bundlePrintHubHint(bundle.HubPins)
		return nil
	}

	if changes == 0 {
		fmt.Println("\nAlready up to date — nothing to apply.")
		bundlePrintHubHint(bundle.HubPins)
		return nil
	}

	if !yes && !bundleConfirmTTY(fmt.Sprintf("\nApply %d change(s) to your SSG setup?", changes)) {
		fmt.Fprintln(os.Stderr, "[ssg] Aborted.")
		return nil
	}

	result := bundleApply(*bundle, mode, false, includeConfig, includePresets)
	bundlePrintImportResult(result, bundle, jsonOut)
	return nil
}

func bundleReadImportSource(src string, stdinFlag bool) ([]byte, error) {
	if stdinFlag || src == "-" || src == "" {
		return bundleReadStdin()
	}
	abs, _ := filepath.Abs(src)
	return os.ReadFile(abs)
}

func bundleImportMode(replace bool) string {
	if replace {
		return "replace"
	}
	return "merge"
}

func bundlePrintImportResult(result bundleApplyResult, bundle *configBundle, jsonOut bool) {
	upserted, _, recErr := bundleReconcileImportedRules()

	if jsonOut {
		out := bundleResultWithOK(result)
		out["reconcile"] = map[string]any{"ok": recErr == nil, "upserted": upserted, "error": bundleErrStr(recErr)}
		j, _ := json.Marshal(out)
		fmt.Println(string(j))
		return
	}

	fmt.Printf("\n[ssg] Imported: %d added, %d updated, %d removed.\n",
		result.Counts.Added, result.Counts.Updated, result.Counts.Removed)
	if result.BackupDir != nil {
		fmt.Printf("Backed up replaced files → %s\n", *result.BackupDir)
	}
	if recErr == nil {
		fmt.Printf("Synced %d rule(s) into the dashboard store.\n", upserted)
	} else {
		fmt.Printf("Note: rules written, but DB sync failed (%v). Run 'ssg rule sync'.\n", recErr)
	}
	bundlePrintHubHint(bundle.HubPins)
}

func bundleResultWithOK(r bundleApplyResult) map[string]any {
	return map[string]any{
		"ok":        true,
		"dryRun":    r.DryRun,
		"mode":      r.Mode,
		"plan":      r.Plan,
		"backupDir": r.BackupDir,
		"counts":    r.Counts,
	}
}

func bundleErrStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func bundleReadStdin() ([]byte, error) {
	var buf strings.Builder
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		buf.WriteString(sc.Text())
		buf.WriteByte('\n')
	}
	return []byte(buf.String()), sc.Err()
}

func bundleValidate(raw []byte) (*configBundle, string) {
	formatVersion, msg := bundleCheckHeader(raw)
	if msg != "" {
		return nil, msg
	}

	var b configBundle
	if json.Unmarshal(raw, &b) != nil {
		return nil, "config must be a string or null"
	}
	if b.Rules == nil {
		return nil, "rules must be an array of {name, content}"
	}
	if b.Presets == nil {
		b.Presets = []bundleFile{}
	}
	for _, f := range append(append([]bundleFile{}, b.Rules...), b.Presets...) {
		if !bundleRuleFileNameRE().MatchString(f.Name) {
			return nil, fmt.Sprintf("Illegal file name in bundle: %q", f.Name)
		}
	}
	b.Kind = bundleKind
	b.FormatVersion = formatVersion
	if b.SSGVersion == "" {
		b.SSGVersion = "unknown"
	}
	if len(b.HubPins) == 0 {
		b.HubPins = json.RawMessage("null")
	}
	return &b, ""
}

func bundleCheckHeader(raw []byte) (formatVersion int, msg string) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return 0, "Not a JSON object"
	}
	var kind string
	_ = json.Unmarshal(probe["kind"], &kind)
	if kind != bundleKind {
		return 0, fmt.Sprintf("Not an SSG config bundle (kind=%q)", kind)
	}
	if json.Unmarshal(probe["formatVersion"], &formatVersion) != nil || formatVersion < 1 || formatVersion > bundleFormatVersion {
		return 0, fmt.Sprintf("Unsupported bundle formatVersion %d — this ssg understands up to %d; run 'ssg update'", formatVersion, bundleFormatVersion)
	}
	return formatVersion, ""
}

func bundleApply(bundle configBundle, mode string, dryRun, includeConfig, includePresets bool) bundleApplyResult {
	if mode != "replace" {
		mode = "merge"
	}
	paths := bundleResolvePaths()
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(time.Now().UTC().Format(time.RFC3339Nano))
	backupRoot := filepath.Join(paths.sigmashakeDir, "import-backups", stamp)

	ap := &bundleApplier{mode: mode, dryRun: dryRun, backupRoot: backupRoot}

	if includeConfig && bundle.Config != nil {
		ap.applyConfig(paths, *bundle.Config)
	}

	ap.applyFiles("rule", bundle.Rules, paths.rulesDir, "rules")
	if includePresets {
		ap.applyFiles("preset", bundle.Presets, paths.presetsDir, "presets")
	}

	var result bundleApplyResult
	result.DryRun = dryRun
	result.Mode = mode
	result.Plan = ap.plan
	if ap.usedBackup {
		result.BackupDir = &backupRoot
	}
	for _, p := range ap.plan {
		switch p.Action {
		case "add":
			result.Counts.Added++
		case "update":
			result.Counts.Updated++
		case "remove":
			result.Counts.Removed++
		default:
			result.Counts.Skipped++
		}
	}
	return result
}

type bundleApplier struct {
	plan       []bundleApplyPlanItem
	mode       string
	backupRoot string
	dryRun     bool
	usedBackup bool
}

func (ap *bundleApplier) backup(absPath, rel string) {
	ap.usedBackup = true
	if ap.dryRun {
		return
	}
	dest := filepath.Join(ap.backupRoot, rel)
	_ = os.MkdirAll(filepath.Dir(dest), 0o755)
	if data, err := os.ReadFile(absPath); err == nil {
		_ = os.WriteFile(dest, data, 0o644)
	}
}

func (ap *bundleApplier) applyConfig(paths bundlePaths, cfg string) {
	if !doctorExists(paths.configPath) {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: "config", Name: "config.toml", Action: "add"})
		if !ap.dryRun {
			_ = os.MkdirAll(paths.sigmashakeDir, 0o755)
			_ = os.WriteFile(paths.configPath, []byte(cfg), 0o644)
		}
		return
	}
	if ap.mode != "replace" {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: "config", Name: "config.toml", Action: "skip", Reason: "kept local (use --replace to overwrite)"})
		return
	}
	if existing, _ := os.ReadFile(paths.configPath); string(existing) == cfg {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: "config", Name: "config.toml", Action: "skip", Reason: "unchanged"})
		return
	}
	ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: "config", Name: "config.toml", Action: "update"})
	ap.backup(paths.configPath, "config.toml")
	if !ap.dryRun {
		_ = os.WriteFile(paths.configPath, []byte(cfg), 0o644)
	}
}

func (ap *bundleApplier) applyFiles(kind string, files []bundleFile, destDir, relRoot string) {
	incoming := map[string]string{}
	for _, f := range files {
		incoming[f.Name] = f.Content
	}
	for _, f := range files {
		ap.applyFile(kind, f, destDir, relRoot)
	}

	if ap.mode == "replace" && doctorExists(destDir) {
		ap.removeExtraFiles(kind, incoming, destDir, relRoot)
	}
}

func (ap *bundleApplier) applyFile(kind string, f bundleFile, destDir, relRoot string) {
	target := bundleSafeTarget(destDir, f.Name)
	if target == "" {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: kind, Name: f.Name, Action: "skip", Reason: "illegal name"})
		return
	}
	if !doctorExists(target) {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: kind, Name: f.Name, Action: "add"})
		if !ap.dryRun {
			_ = os.MkdirAll(destDir, 0o755)
			_ = os.WriteFile(target, []byte(f.Content), 0o644)
		}
		return
	}
	if existing, _ := os.ReadFile(target); string(existing) == f.Content {
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: kind, Name: f.Name, Action: "skip", Reason: "unchanged"})
		return
	}
	ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: kind, Name: f.Name, Action: "update"})
	ap.backup(target, filepath.Join(relRoot, f.Name))
	if !ap.dryRun {
		_ = os.WriteFile(target, []byte(f.Content), 0o644)
	}
}

func (ap *bundleApplier) removeExtraFiles(kind string, incoming map[string]string, destDir, relRoot string) {
	entries, err := os.ReadDir(destDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !bundleRuleFileNameRE().MatchString(e.Name()) {
			continue
		}
		if _, ok := incoming[e.Name()]; ok {
			continue
		}
		target := bundleSafeTarget(destDir, e.Name())
		if target == "" {
			continue
		}
		ap.plan = append(ap.plan, bundleApplyPlanItem{Kind: kind, Name: e.Name(), Action: "remove"})
		ap.backup(target, filepath.Join(relRoot, e.Name()))
		if !ap.dryRun {
			_ = os.Remove(target)
		}
	}
}

func bundleSafeTarget(dir, name string) string {
	if !bundleRuleFileNameRE().MatchString(name) {
		return ""
	}
	base, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	target := filepath.Join(base, name)
	if target != filepath.Join(base, name) {
		return ""
	}
	if !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return ""
	}
	return target
}

func bundleReconcileImportedRules() (upserted, pruned int, err error) {
	cwd := cliProjectCwd()
	dir := findRulesDir(cwd)
	if dir == "" {
		dir = filepath.Join(cwd, ".sigmashake", "rules")
	}
	if rulesync.TouchesFleetRootResolved(dir) {
		return 0, 0, fmt.Errorf("rules dir %s is the fleet rules root, inside it, or a parent of it; the import does not reconcile it", dir)
	}
	fileRules := certifyLoadRulesFromDir(dir)
	database, err := db.Open(config.DBPath())
	if err != nil {
		return 0, 0, err
	}
	defer database.Close()
	res, err := rulesync.ReconcileScoped(database, []string{dir}, []string{dir}, rulesync.Options{})
	if err != nil {
		return 0, 0, err
	}
	upserted = res.Upserted + bundleUpsertFileAllows(database, fileRules)
	return upserted, len(res.Pruned), nil
}

func bundleUpsertFileAllows(database *db.DB, fileRules []db.Rule) int {
	written := 0
	for _, r := range fileRules {
		if !strings.EqualFold(strings.TrimSpace(r.Decision), "allow") || rulesync.IsKernelID(r.ID) {
			continue
		}
		if bundleUpsertFileAllow(database, r) {
			written++
		}
	}
	return written
}

func bundleUpsertFileAllow(database *db.DB, r db.Rule) bool {
	if refusal := allowrule.RefuseOwnedRule(r.Groups); refusal != nil {
		fmt.Fprintf(os.Stderr, "ssg import: skipped rule %s: %s\n", r.ID, refusal)
		return false
	}
	uerr := database.UpsertRule(context.Background(), r)
	if uerr == nil {
		return true
	}
	if allowrule.IsOwnedRefusal(uerr) {
		fmt.Fprintf(os.Stderr, "ssg import: skipped rule %s: %s\n", r.ID, allowrule.OwnedChangeRefusal)
	}
	return false
}

func bundleFmtPlan(plan []bundleApplyPlanItem) string {
	labels := map[string]string{"add": "+ add", "update": "~ update", "remove": "- remove", "skip": "· skip"}
	var shown []bundleApplyPlanItem
	for _, p := range plan {
		if p.Action != "skip" {
			shown = append(shown, p)
		}
	}
	if len(shown) == 0 {
		return "  (no changes)"
	}
	lines := make([]string, 0, len(shown))
	for _, p := range shown {
		label := labels[p.Action]
		if label == "" {
			label = p.Action
		}
		where := ""
		if p.Kind != "config" {
			where = p.Kind + "/"
		}
		lines = append(lines, fmt.Sprintf("  %s %s%s", profilePadEnd(label, 10), where, p.Name))
	}
	return strings.Join(lines, "\n")
}

func bundlePrintHubHint(hubPins json.RawMessage) {
	ids := bundleHubPinIDs(hubPins)
	if len(ids) == 0 {
		return
	}
	fmt.Printf("\nThe bundle lists %d hub ruleset(s). To install them, run:\n", len(ids))
	for _, id := range ids {
		fmt.Printf("  ssg hub pull %s\n", id)
	}
}

func bundleConfirmTTY(question string) bool {
	fi, err := os.Stderr.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		fmt.Fprintln(os.Stderr, "[ssg] Refusing to prompt: stderr is not a TTY. Re-run with --yes, or --dry-run to preview.")
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

func newSyncCmd() *cobra.Command {
	var (
		jsonOut bool
		url     string
		org     string
	)
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Pull rules from the edge API into local SQLite",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runSync(jsonOut, url, org)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable output")
	f.StringVar(&url, "url", "", "override the edge API endpoint")
	f.StringVar(&org, "org", "", "organization scope")
	return cmd
}

func runSync(jsonOut bool, url, org string) error {
	endpoint := url
	if endpoint == "" {
		endpoint = os.Getenv("SSG_API_URL")
	}
	key := os.Getenv("SSG_API_KEY")

	if endpoint == "" {
		syncPrintSkipped(jsonOut)
		return nil
	}

	reqURL := strings.TrimRight(endpoint, "/") + "/api/v1/sync"
	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if org != "" {
		req.Header.Set("X-SSG-Org", org)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		syncPrintEdgeError(jsonOut, err.Error())
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		syncPrintEdgeError(jsonOut, fmt.Sprintf("HTTP %d %s from %s", resp.StatusCode, resp.Status, reqURL))
		return nil
	}

	var apiRules []syncAPIRule
	if err := json.NewDecoder(resp.Body).Decode(&apiRules); err != nil {
		syncPrintEdgeError(jsonOut, "schema validation failed: "+err.Error())
		return nil
	}

	return syncStoreRules(apiRules, jsonOut)
}

func syncPrintSkipped(jsonOut bool) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": true, "synced": 0, "skipped": "SSG_API_URL not set"})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintln(os.Stderr, "SSG_API_URL not set. Skipping edge API sync.")
	fmt.Fprintln(os.Stderr, "Local rules still work.")
}

func syncPrintEdgeError(jsonOut bool, msg string) {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": msg})
		fmt.Println(string(b))
		return
	}
	fmt.Fprintf(os.Stderr, "Edge API error: %s\n", msg)
}

func syncStoreRules(apiRules []syncAPIRule, jsonOut bool) error {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return fmt.Errorf("sync: open db: %w", err)
	}
	defer database.Close()
	for _, ar := range apiRules {
		_ = database.UpsertRule(context.Background(), ar.toDBRule())
	}

	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": true, "synced": len(apiRules)})
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("Synced %d rules\n", len(apiRules))
	return nil
}

type syncAPIRule struct {
	ID         string          `json:"id"`
	Priority   *int            `json:"priority"`
	Severity   string          `json:"severity"`
	Decision   string          `json:"decision"`
	Target     string          `json:"target"`
	Groups     json.RawMessage `json:"groups"`
	Message    string          `json:"message"`
	Prompt     *string         `json:"prompt"`
	Substitute *string         `json:"substitute"`
	Context    *string         `json:"context"`
	Enabled    *bool           `json:"enabled"`
	Exceptions json.RawMessage `json:"exceptions"`
	Category   *string         `json:"category"`
	Tags       json.RawMessage `json:"tags"`
}

func (a syncAPIRule) toDBRule() db.Rule {
	r := db.Rule{
		ID:       a.ID,
		Priority: 50,
		Severity: "warning",
		Decision: "log",
		Target:   "any",
		Groups:   "[]",
		Message:  a.Message,
		Enabled:  1,
	}
	if a.Priority != nil {
		r.Priority = *a.Priority
	}
	if a.Severity != "" {
		r.Severity = a.Severity
	}
	if a.Decision != "" {
		r.Decision = a.Decision
	}
	if a.Target != "" {
		r.Target = a.Target
	}
	if len(a.Groups) > 0 {
		r.Groups = string(a.Groups)
	}
	if a.Enabled != nil && !*a.Enabled {
		r.Enabled = 0
	}
	r.Prompt = a.Prompt
	r.Substitute = a.Substitute
	r.Context = a.Context
	r.Category = a.Category
	if len(a.Exceptions) > 0 {
		s := string(a.Exceptions)
		r.ExceptionsJSON = &s
	}
	if len(a.Tags) > 0 {
		s := string(a.Tags)
		r.Tags = &s
	}
	return r
}

func newTrustCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "trust <rule-id>",
		Short: "Record an autopilot allow for a rule's most recent call shape",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var ruleID string
			if len(args) > 0 {
				ruleID = args[0]
			}
			return runTrust(ruleID, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable output")
	return cmd
}

func runTrust(ruleID string, jsonOut bool) error {
	ruleID = strings.TrimSpace(ruleID)
	if ruleID == "" {
		fmt.Fprintln(os.Stderr, "ssg trust: missing rule id.")
		fmt.Fprintln(os.Stderr, "Usage: ssg trust <rule-id> [--json]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Finds the most recent invocation of <rule-id> in the audit log and")
		fmt.Fprintln(os.Stderr, "records an autopilot allow entry for that call shape so future")
		fmt.Fprintln(os.Stderr, "matching calls flow without prompting.")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "To turn the rule off entirely instead: ssg rule disable <rule-id>")
		osExit(1)
	}

	database, err := db.Open(config.DBPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg trust: failed to open audit database: %v\n", err)
		osExit(1)
	}
	defer database.Close()

	var tool, input string
	var sampleAt int64
	row := database.SQLDB().QueryRowContext(context.Background(), `
		SELECT tool, input, timestamp FROM audit_log
		WHERE rule_id = ?
		ORDER BY timestamp DESC, rowid DESC LIMIT 1`, ruleID)
	if err := row.Scan(&tool, &input, &sampleAt); err != nil {
		fmt.Fprintf(os.Stderr, "ssg trust: no recent invocations of '%s' found in the audit log.\n", ruleID)
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Trust needs a sample call to learn what shape to allow. Either:")
		fmt.Fprintf(os.Stderr, "  - Run the workflow once so the rule fires, then re-run ssg trust %s\n", ruleID)
		fmt.Fprintf(os.Stderr, "  - Or disable the rule outright: ssg rule disable %s\n", ruleID)
		osExit(1)
	}

	rule, written := trustWriteAutopilotRule(tool, input)
	summary := metricsSummarizeInput(input, 200)

	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"ruleId":         ruleID,
			"autopilotEntry": rule.name,
			"written":        written,
			"sampleAt":       sampleAt,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if written {
		fmt.Printf("Trusted '%s'.\n", ruleID)
		fmt.Printf("  recorded: %s (matched on %s / %s)\n", rule.name, tool, summary)
		fmt.Println("  next matching call won't prompt.")
	} else {
		fmt.Printf("'%s' was already trusted (%s already recorded).\n", ruleID, rule.name)
	}
	return nil
}

type trustSynthesizedRule struct {
	name    string
	content string
}

func trustWriteAutopilotRule(tool, inputJSON string) (trustSynthesizedRule, bool) {
	rule := trustSynthesizeRule(tool, inputJSON)
	dir := defaultRulesDir()
	if dir == "" {
		cwd, _ := os.Getwd()
		dir = filepath.Join(cwd, ".sigmashake", "rules")
	}
	rulesPath := filepath.Join(dir, "autopilot.rules")
	_ = os.MkdirAll(filepath.Dir(rulesPath), 0o755)

	if existing, err := os.ReadFile(rulesPath); err == nil {
		if strings.Contains(string(existing), "rule "+rule.name) {
			return rule, false
		}
	}

	f, err := os.OpenFile(rulesPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return rule, false
	}
	defer f.Close()
	if _, werr := f.WriteString(rule.content); werr != nil {
		return rule, false
	}
	return rule, true
}

func trustSynthesizeRule(tool, inputJSON string) trustSynthesizedRule {
	capability := trustToolCapabilityFor(tool)
	field, op, value := trustExtractCondition(tool, inputJSON, capability)
	key := fmt.Sprintf("allow:%s:%s:%s", capability, field, value)
	hash := trustHashStr(key)
	name := "autopilot-allow-" + hash

	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	message := fmt.Sprintf("Autopilot: auto-allowed %s.", capability)

	content := strings.Join([]string{
		"rule " + name + " {",
		"  enabled true",
		"  priority 80",
		"  severity info",
		"  ALLOW " + capability,
		fmt.Sprintf(`  IF %s %s "%s"`, field, op, escaped),
		fmt.Sprintf(`  MESSAGE "%s"`, message),
		"}",
		"",
	}, "\n")

	return trustSynthesizedRule{name: name, content: content}
}

func trustHashStr(s string) string {
	var h uint32 = 5381
	for i := 0; i < len(s); i++ {
		h = ((h << 5) + h) ^ uint32(s[i])
	}
	return fmt.Sprintf("%08x", h)
}

func trustToolCapabilityFor(tool string) string {
	t := strings.ToLower(tool)
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(t, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("bash", "shell", "exec", "run"):
		return "execution"
	case contains("read", "cat", "head", "tail"):
		return "read"
	case contains("write", "edit", "multiedit", "create", "patch"):
		return "write"
	case contains("glob", "grep", "find", "rg", "search"):
		return "search"
	case contains("agent", "spawn", "subprocess"):
		return "agent"
	case contains("fetch", "curl", "web", "http"):
		return "network"
	default:
		return "execution"
	}
}

func trustExtractCondition(tool, inputJSON, capability string) (field, op, value string) {
	var input map[string]any
	_ = json.Unmarshal([]byte(inputJSON), &input)

	switch capability {
	case "execution":
		return "command", "CONTAINS", trustOrDefault(trustSliceTo(trustFirstString(input, "command", "cmd"), 80), tool)
	case "read", "write":
		return "path", "GLOB", trustOrDefault(strings.TrimSpace(trustFirstString(input, "file_path", "path", "target")), "*")
	case "search":
		return "pattern", "CONTAINS", trustOrDefault(trustSliceTo(trustFirstString(input, "pattern", "query"), 60), "*")
	case "network":
		return "url", "CONTAINS", trustOrDefault(trustSliceTo(trustFirstString(input, "url", "query"), 80), "*")
	default:
		return "command", "CONTAINS", tool
	}
}

func trustFirstString(input map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := input[k].(string); ok {
			return s
		}
	}
	return ""
}

func trustSliceTo(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

func trustOrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

var adminTokenRE = lazyRe(`^ssg_admin_[0-9a-f]{32}$`)

type adminJSON struct {
	Token     string `json:"token"`
	Prefix    string `json:"prefix"`
	ExpiresAt int64  `json:"expires_at"`
}

func adminTokenPath() string { return config.Path("admin.token") }
func adminMetaPath() string  { return config.Path("admin.meta") }
func adminJSONPath() string  { return config.Path("admin.json") }
func adminAPIURL() string {
	return strings.TrimSpace(os.Getenv("SSG_ADMIN_API_URL"))
}

var errAdminHostedDiscontinued = errors.New("ssg admin: no admin server is configured. To use an admin server that you run, set SSG_ADMIN_API_URL")

func adminHostedGuard(*cobra.Command, []string) error {
	if adminAPIURL() == "" {
		return errAdminHostedDiscontinued
	}
	return nil
}

func newAdminCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "admin <subcommand>",
		Short:  "Admin-only operations (hidden)",
		Hidden: true,
	}

	resend := &cobra.Command{
		Use:    "resend-onboarding",
		Short:  "Re-send the onboarding message",
		Hidden: true,
		RunE: func(c *cobra.Command, _ []string) error {
			email, _ := c.Flags().GetString("email")
			jsonOut, _ := c.Flags().GetBool("json")
			return adminRunSimpleEmailPost("resend-onboarding", "/api/admin/resend-onboarding", email, jsonOut)
		},
	}
	resend.Flags().String("email", "", "recipient email")
	resend.Flags().Bool("json", false, "machine-readable output")

	tokens := &cobra.Command{Use: "tokens <issue|rotate|revoke|list>", Short: "Manage admin tokens", Hidden: true}
	tokensIssue := &cobra.Command{
		Use: "issue", Short: "Mint a new operator token (bootstrap required)", Hidden: true,
		RunE: func(c *cobra.Command, _ []string) error {
			label, _ := c.Flags().GetString("label")
			return adminTokensIssue(label)
		},
	}
	tokensIssue.Flags().String("label", "", "who the token is for")
	tokensRotate := &cobra.Command{
		Use: "rotate", Short: "Auto-rotate the current operator token", Hidden: true,
		RunE: func(_ *cobra.Command, _ []string) error { return adminTokensRotate() },
	}
	tokensRevoke := &cobra.Command{
		Use: "revoke", Short: "Revoke a token by prefix", Hidden: true,
		RunE: func(c *cobra.Command, _ []string) error {
			prefix, _ := c.Flags().GetString("prefix")
			return adminTokensRevoke(prefix)
		},
	}
	tokensRevoke.Flags().String("prefix", "", "8-char token prefix")
	tokensList := &cobra.Command{
		Use: "list", Short: "List all tokens (bootstrap required)", Hidden: true,
		RunE: func(c *cobra.Command, _ []string) error {
			unmask, _ := c.Flags().GetBool("unmask")
			return adminTokensList(unmask)
		},
	}
	tokensList.Flags().Bool("unmask", false, "show labels (default redacted)")
	tokens.AddCommand(tokensIssue, tokensRotate, tokensRevoke, tokensList)

	for _, leaf := range []*cobra.Command{resend, tokensIssue, tokensRotate, tokensRevoke, tokensList} {
		leaf.PreRunE = adminHostedGuard
	}

	cmd.AddCommand(resend, tokens)
	return cmd
}

func adminEnsureSafeStorage() error {
	dir := config.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(dir); err == nil && fi.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(dir, 0o700)
		}
		for _, fp := range []string{adminJSONPath(), adminTokenPath()} {
			fi, err := os.Stat(fp)
			if err != nil {
				continue
			}
			if fi.Mode().Perm()&0o077 != 0 {
				_ = os.Chmod(fp, 0o600)
			}
		}
	}
	return nil
}

func adminReadToken() string {
	var raw string
	if v := os.Getenv("SSG_ADMIN_TOKEN"); v != "" {
		raw = strings.TrimSpace(v)
		_ = os.Unsetenv("SSG_ADMIN_TOKEN")
	} else if data, err := os.ReadFile(adminJSONPath()); err == nil {
		var parsed adminJSON
		if json.Unmarshal(data, &parsed) == nil {
			raw = strings.TrimSpace(parsed.Token)
		}
	} else if data, err := os.ReadFile(adminTokenPath()); err == nil {
		raw = strings.TrimSpace(string(data))
	}

	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "ssg_admin_") && !adminTokenRE().MatchString(raw) {
		fmt.Fprintln(os.Stderr, "ssg admin: operator token is malformed — expected ssg_admin_<32 hex chars>.")
		fmt.Fprintln(os.Stderr, "  Re-issue a fresh token:")
		fmt.Fprintln(os.Stderr, "  SSG_ADMIN_BOOTSTRAP_TOKEN=<bs> ssg admin tokens issue --label=<who>")
		osExit(1)
	}
	return raw
}

type adminMeta struct {
	Prefix    string `json:"prefix"`
	ExpiresAt int64  `json:"expires_at"`
}

func adminReadMeta() *adminMeta {
	if data, err := os.ReadFile(adminJSONPath()); err == nil {
		var parsed adminJSON
		if json.Unmarshal(data, &parsed) == nil && parsed.Prefix != "" && parsed.ExpiresAt != 0 {
			return &adminMeta{Prefix: parsed.Prefix, ExpiresAt: parsed.ExpiresAt}
		}
	}
	if data, err := os.ReadFile(adminMetaPath()); err == nil {
		var m adminMeta
		if json.Unmarshal(data, &m) == nil {
			return &m
		}
	}
	return nil
}

func adminWriteTokenAtomic(plaintext, prefix string, expiresAt int64) error {
	combined := adminJSON{Token: plaintext, Prefix: prefix, ExpiresAt: expiresAt}
	data, _ := json.Marshal(combined)
	dest := adminJSONPath()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", dest, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Rename(tmp, tmp+".dead")
		return err
	}
	return nil
}

func adminEnsureMeta(token string) *adminMeta {
	if existing := adminReadMeta(); existing != nil {
		return existing
	}
	req, err := http.NewRequest(http.MethodGet, adminAPIURL()+"/api/admin/whoami", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var data struct {
		Prefix    string `json:"prefix"`
		ExpiresAt int64  `json:"expires_at"`
		Kind      string `json:"kind"`
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil {
		return nil
	}
	if data.Kind == "legacy" {
		fmt.Fprintln(os.Stderr, "warning: SSG_ADMIN_TOKEN (legacy env) is deprecated and does not auto-rotate.")
		fmt.Fprintln(os.Stderr, "  Mint a rotating operator token and store it on disk:")
		fmt.Fprintln(os.Stderr, "  SSG_ADMIN_BOOTSTRAP_TOKEN=<bs> ssg admin tokens issue --label=<who>")
		return nil
	}
	if data.Prefix == "" || data.ExpiresAt == 0 {
		return nil
	}
	_ = adminEnsureSafeStorage()
	_ = adminWriteTokenAtomic(token, data.Prefix, data.ExpiresAt)
	return &adminMeta{Prefix: data.Prefix, ExpiresAt: data.ExpiresAt}
}

func adminMaybeRotate(token string) string {
	meta := adminEnsureMeta(token)
	if meta == nil {
		return token
	}
	remainingMS := meta.ExpiresAt - time.Now().UnixMilli()
	if remainingMS > 7*24*60*60*1000 {
		return token
	}
	req, err := http.NewRequest(http.MethodPost, adminAPIURL()+"/api/admin/tokens/rotate", nil)
	if err != nil {
		return token
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		return token
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return token
	}
	var data adminJSON
	if json.NewDecoder(resp.Body).Decode(&data) != nil || data.Token == "" {
		return token
	}
	_ = adminWriteTokenAtomic(data.Token, data.Prefix, data.ExpiresAt)
	return data.Token
}

func adminAuthorizedToken(subcmd string, jsonOut bool) string {
	_ = adminEnsureSafeStorage()

	adminToken := adminReadToken()
	if adminToken == "" {
		adminTokenMissing(subcmd, jsonOut)
	}
	return adminMaybeRotate(adminToken)
}

func adminRequireEmail(subcmd, email string, jsonOut bool) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		if jsonOut {
			adminEmitJSON(map[string]any{"ok": false, "error": "email_required"})
		} else {
			fmt.Fprintf(os.Stderr, "ssg admin %s: --email=<addr> required\n", subcmd)
		}
		osExit(1)
	}
	if !adminValidEmail(email) {
		if jsonOut {
			adminEmitJSON(map[string]any{"ok": false, "error": "invalid_email"})
		} else {
			fmt.Fprintf(os.Stderr, "ssg admin %s: valid email required\n", subcmd)
		}
		osExit(1)
	}
	return email
}

func adminRunSimpleEmailPost(subcmd, path, email string, jsonOut bool) error {
	effective := adminAuthorizedToken(subcmd, jsonOut)

	email = adminRequireEmail(subcmd, email, jsonOut)

	status, data, err := adminPostJSON(path, effective, map[string]any{"email": email})
	if err != nil {
		adminNetworkError(subcmd, err, jsonOut)
	}
	if status < 200 || status >= 300 {
		errCode, _ := data["error"].(string)
		adminRequestFailed(subcmd, status, errCode, jsonOut)
	}

	adminPrintSimpleEmailResult(subcmd, data, jsonOut)
	return nil
}

func adminPrintSimpleEmailResult(subcmd string, data map[string]any, jsonOut bool) {
	if jsonOut {
		adminEmitJSON(map[string]any{"ok": true, "expires_at": data["expires_at"]})
	} else {
		fmt.Println("✓ Onboarding link re-sent (expires 15 min)")
	}
}

func adminTokensIssue(label string) error {
	bootstrap := os.Getenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	_ = os.Unsetenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	if bootstrap == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens issue: SSG_ADMIN_BOOTSTRAP_TOKEN not set.")
		fmt.Fprintln(os.Stderr, "Obtain the bootstrap token from 1Password/age-encrypted file and set it via env:")
		fmt.Fprintln(os.Stderr, `  SSG_ADMIN_BOOTSTRAP_TOKEN=<bootstrap> ssg admin tokens issue --label="you@example.com"`)
		osExit(1)
	}
	label = strings.TrimSpace(label)
	if label == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens issue: --label=<who> required")
		osExit(1)
	}

	status, data, err := adminPostJSON("/api/admin/tokens/issue", bootstrap, map[string]any{"label": label})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg admin tokens issue: network error — %s\n", adminScrub(err.Error()))
		osExit(1)
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(os.Stderr, "ssg admin tokens issue: failed — %s\n", adminErrOrStatus(data, status))
		osExit(1)
	}
	token, _ := data["token"].(string)
	prefix, _ := data["prefix"].(string)
	expF, _ := data["expires_at"].(float64)
	if token == "" || prefix == "" || expF == 0 {
		fmt.Fprintln(os.Stderr, "ssg admin tokens issue: unexpected response from server")
		osExit(1)
	}
	_ = adminEnsureSafeStorage()
	_ = adminWriteTokenAtomic(token, prefix, int64(expF))

	expDate := time.UnixMilli(int64(expF)).UTC().Format("2006-01-02")
	fmt.Printf("✓ Operator token issued (prefix: %s, expires: %s)\n", prefix, expDate)
	fmt.Printf("  Saved to: %s\n", adminTokenPath())
	return nil
}

func adminTokensRotate() error {
	_ = adminEnsureSafeStorage()
	token := adminReadToken()
	if token == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens rotate: no operator token found at ~/.sigmashake/admin.token")
		osExit(1)
	}
	status, data, err := adminPostJSON("/api/admin/tokens/rotate", token, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg admin tokens rotate: network error — %s\n", adminScrub(err.Error()))
		osExit(1)
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(os.Stderr, "ssg admin tokens rotate: failed — %s\n", adminErrOrStatus(data, status))
		osExit(1)
	}
	newToken, _ := data["token"].(string)
	prefix, _ := data["prefix"].(string)
	expF, _ := data["expires_at"].(float64)
	oldRevF, _ := data["old_revokes_at"].(float64)
	if newToken == "" || prefix == "" || expF == 0 || oldRevF == 0 {
		fmt.Fprintln(os.Stderr, "ssg admin tokens rotate: unexpected response from server")
		osExit(1)
	}
	_ = adminWriteTokenAtomic(newToken, prefix, int64(expF))
	expDate := time.UnixMilli(int64(expF)).UTC().Format("2006-01-02")
	overlapSec := int64(math.Round((oldRevF - float64(time.Now().UnixMilli())) / 1000))
	fmt.Printf("✓ Token rotated (prefix: %s, expires: %s, old valid for: %ds)\n", prefix, expDate, overlapSec)
	return nil
}

func adminTokensRevoke(prefix string) error {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens revoke: --prefix=<8-char-prefix> required")
		osExit(1)
	}
	bootstrap := os.Getenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	_ = os.Unsetenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	bearer := bootstrap
	if bearer == "" {
		bearer = adminReadToken()
	}
	if bearer == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens revoke: no token available — set SSG_ADMIN_BOOTSTRAP_TOKEN or ensure ~/.sigmashake/admin.token exists")
		osExit(1)
	}
	status, data, err := adminPostJSON("/api/admin/tokens/revoke", bearer, map[string]any{"prefix": prefix})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg admin tokens revoke: network error — %s\n", adminScrub(err.Error()))
		osExit(1)
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(os.Stderr, "ssg admin tokens revoke: failed — %s\n", adminErrOrStatus(data, status))
		osExit(1)
	}
	fmt.Printf("✓ Token revoked: prefix=%s\n", prefix)
	return nil
}

func adminTokensList(unmask bool) error {
	bootstrap := os.Getenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	_ = os.Unsetenv("SSG_ADMIN_BOOTSTRAP_TOKEN")
	if bootstrap == "" {
		fmt.Fprintln(os.Stderr, "ssg admin tokens list: SSG_ADMIN_BOOTSTRAP_TOKEN not set (list requires bootstrap auth)")
		osExit(1)
	}

	data := adminFetchTokens(bootstrap)

	if len(data.Tokens) == 0 {
		fmt.Println(`No admin tokens found. Issue one with: ssg admin tokens issue --label="<who>"`)
		return nil
	}

	labelHint := "  (use --unmask to show labels)"
	if unmask {
		labelHint = ""
	}
	fmt.Printf("\n  Prefix    Label                          Expires     Last used   Status%s\n", labelHint)
	fmt.Println("  ──────────────────────────────────────────────────────────────────────")
	now := time.Now().UnixMilli()
	for _, t := range data.Tokens {
		adminPrintTokenRow(t, unmask, now)
	}
	fmt.Println()
	return nil
}

type adminTokenInfo struct {
	Prefix     string `json:"prefix"`
	Label      string `json:"label"`
	ExpiresAt  int64  `json:"expires_at"`
	RevokedAt  *int64 `json:"revoked_at"`
	LastUsedAt *int64 `json:"last_used_at"`
}

type adminTokensResponse struct {
	Tokens []adminTokenInfo `json:"tokens"`
	Error  string           `json:"error"`
}

func adminFetchTokens(bootstrap string) adminTokensResponse {
	req, err := http.NewRequest(http.MethodGet, adminAPIURL()+"/api/admin/tokens", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg admin tokens list: %v\n", err)
		osExit(1)
	}
	req.Header.Set("Authorization", "Bearer "+bootstrap)
	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg admin tokens list: network error — %s\n", adminScrub(err.Error()))
		osExit(1)
	}
	defer resp.Body.Close()
	var data adminTokensResponse
	_ = json.NewDecoder(resp.Body).Decode(&data)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errMsg := data.Error
		if errMsg == "" {
			errMsg = strconv.Itoa(resp.StatusCode)
		}
		fmt.Fprintf(os.Stderr, "ssg admin tokens list: failed — %s\n", errMsg)
		osExit(1)
	}
	return data
}

func adminPrintTokenRow(t adminTokenInfo, unmask bool, now int64) {
	expires := time.UnixMilli(t.ExpiresAt).UTC().Format("2006-01-02")
	lastUsed := "never"
	if t.LastUsedAt != nil {
		lastUsed = time.UnixMilli(*t.LastUsedAt).UTC().Format("2006-01-02")
	}
	status := "active"
	if t.RevokedAt != nil {
		status = "revoked"
	} else if t.ExpiresAt < now {
		status = "expired"
	}
	label := "<redacted>"
	if unmask {
		label = t.Label
	}
	label = profilePadEnd(label, 30)
	if len(label) > 30 {
		label = label[:30]
	}
	fmt.Printf("  %s  %s  %s  %s  %s\n", t.Prefix, label, expires, lastUsed, status)
}

func adminPostJSON(path, bearer string, body map[string]any) (status int, data map[string]any, err error) {
	var reader *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = strings.NewReader(string(b))
	} else {
		reader = strings.NewReader("")
	}
	req, err := http.NewRequest(http.MethodPost, adminAPIURL()+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := (&http.Client{Timeout: entAPITimeout}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data = map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&data)
	return resp.StatusCode, data, nil
}

func adminTokenMissing(subcmd string, jsonOut bool) {
	if jsonOut {
		adminEmitJSON(map[string]any{"ok": false, "error": "admin_token_missing"})
	} else {
		fmt.Fprintf(os.Stderr, "ssg admin %s: admin token not found. Run: ssg admin tokens issue --label=\"<who>\"\n", subcmd)
	}
	osExit(1)
}

func adminNetworkError(subcmd string, err error, jsonOut bool) {
	if jsonOut {
		adminEmitJSON(map[string]any{"ok": false, "error_code": "network_error"})
	} else {
		fmt.Fprintf(os.Stderr, "ssg admin %s: network error — %s\n", subcmd, adminScrub(err.Error()))
	}
	osExit(1)
}

func adminRequestFailed(subcmd string, status int, errCode string, jsonOut bool) {
	if errCode == "" {
		errCode = strconv.Itoa(status)
	}
	if jsonOut {
		adminEmitJSON(map[string]any{"ok": false, "error": errCode})
	} else {
		fmt.Fprintf(os.Stderr, "ssg admin %s: request failed — %s\n", subcmd, errCode)
	}
	osExit(1)
}

func adminErrOrStatus(data map[string]any, status int) string {
	if e, ok := data["error"].(string); ok && e != "" {
		return e
	}
	return strconv.Itoa(status)
}

func adminEmitJSON(v map[string]any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

var adminBearerRE = lazyRe(`(?i)Bearer\s+\S+`)

func adminScrub(msg string) string {
	return adminBearerRE().ReplaceAllString(msg, "Bearer [redacted]")
}

func adminValidEmail(email string) bool {
	if !strings.Contains(email, "@") || len(email) > 254 {
		return false
	}
	for _, c := range email {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}
