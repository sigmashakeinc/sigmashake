package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
	"github.com/spf13/cobra"
)

func newProbeCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "probe <subcommand>",
		Short: "Preflight probes for safe development (read-only, JSON output)",
		Long: `ssg probe — preflight probes for safe development

All probes are read-only and return JSON to stdout.
Envelope: { probe, ok, findings[], hints[], ms }

Subcommands:
  hook   --tool=<name> --input=<json>   Dry-run a tool call through hook rules
  cwd    [--json]                        Workspace map: scripts, worktree, project root
  stat   <path...>                       File freshness: sha, mtime, GTS-rewrite risk
  render <url> [--selector=<css,...>]    Fetch a local URL, return structure summary
  check  --files=<a,b,...> [--since=HEAD] Scoped TypeScript diagnostics
  state  [--target=daemon|sqlite|ports]  Runtime snapshot: daemon pid, DB, ports
  impact <symbol|file>                   Symbol blast radius via oracle index
  health [--all] [--json]                Concurrent health check of all dev servers
  desktop                                SigmaShake Desktop health: ssg binary, daemon, dashboard, updater, wizard
  onboard                                CLI onboarding verdict: version, daemon, dashboard, detected host artifacts`,
		RunE: unknownSubcommandRunE,
	}
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output (every probe already emits JSON; accepted for parity)")
	cmd.AddCommand(
		newProbeHookCmd(),
		newProbeCwdCmd(),
		newProbeStatCmd(),
		newProbeRenderCmd(),
		newProbeCheckCmd(),
		newProbeStateCmd(),
		newProbeImpactCmd(),
		newProbeHealthCmd(),
		newProbeDesktopCmd(),
		newProbeOnboardCmd(),
	)
	return cmd
}

type probeEnvelope struct {
	Probe    string   `json:"probe"`
	OK       bool     `json:"ok"`
	Findings []string `json:"findings"`
	Hints    []string `json:"hints"`
	MS       int64    `json:"ms"`
}

func probeEmit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(os.Stdout, "{\"probe\":\"unknown\",\"ok\":false}\n")
		return
	}
	fmt.Fprintf(os.Stdout, "%s\n", string(b))
}

func probeStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func newProbeHookCmd() *cobra.Command {
	var (
		tool  string
		input string
		ctx   wire.AgentContext
	)
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Dry-run a tool call through hook rules — same decision as the real PreToolUse hook",
		RunE: func(c *cobra.Command, _ []string) error {
			defer overrideStreamLive(c)()
			return runProbeHookCtx(tool, input, ctx)
		},
	}
	f := cmd.Flags()
	f.StringVar(&tool, "tool", "", "tool name to evaluate (required)")
	f.StringVar(&input, "input", "{}", "tool input as a JSON object")
	f.StringVar(&ctx.AgentID, "agent-id", "", "agent id, read by rules as input.ssg_agent_id")
	f.StringVar(&ctx.AgentType, "agent-type", "", "agent type, read by rules as input.ssg_agent_type")
	f.StringVar(&ctx.SeatRole, "seat-role", "", "seat role, read by rules as input.ssg_seat_role (default: SSG_SEAT_ROLE and .wt-seat.json)")
	f.StringVar(&ctx.SeatID, "seat-id", "", "seat id, read by rules as input.ssg_seat_id (default: SSG_SEAT_ID)")
	addStreamLiveFlag(cmd)
	return cmd
}

func dryRunContext(explicit wire.AgentContext) wire.AgentContext {
	if explicit.SeatRole == "" && explicit.SeatID == "" {
		explicit.SeatRole, explicit.SeatID = wire.SeatFromProcess("")
	}
	return explicit
}

type probeHookEnvelope struct {
	probeEnvelope
	Decision      string  `json:"decision"`
	RuleID        *string `json:"rule_id"`
	Message       *string `json:"message"`
	SourceFile    *string `json:"source_file"`
	Substitute    *string `json:"substitute"`
	VerdictSource string  `json:"verdict_source"`
}

const probeVerdictSourceLocal = "local_rulesync"

func runProbeHook(tool, inputRaw string) error {
	return runProbeHookCtx(tool, inputRaw, wire.AgentContext{})
}

func runProbeHookCtx(tool, inputRaw string, explicit wire.AgentContext) error {
	t0 := time.Now()

	if tool == "" {
		fmt.Fprint(os.Stderr, "ssg probe hook: --tool=<name> required\n")
		osExit(1)
	}
	if inputRaw == "" {
		inputRaw = "{}"
	}

	probeHookCheckInput(inputRaw)

	var database *db.DB
	if d, openErr := db.Open(config.DBPath()); openErr == nil {
		database = d
		defer func() { _ = database.Close() }()
	}
	rules := oneShotEffectiveRules("probe hook", database, true)
	result := probeHookEvaluate(tool, inputRaw, explicit, rules)
	blocked := result.decision != "allow" && result.decision != "log"

	findings, hints := probeHookFindings(result, blocked, rules)
	if note := realPathNote(tool, json.RawMessage(inputRaw)); note != "" {
		hints = append(hints, note)
	}

	env := probeHookEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "hook",
			OK:       !blocked,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Decision:      result.decision,
		RuleID:        probeNilStr(result.ruleID),
		Message:       probeNilStr(result.message),
		SourceFile:    probeNilStr(result.sourceFile),
		Substitute:    probeNilStr(result.substitute),
		VerdictSource: probeVerdictSourceLocal,
	}
	probeEmit(env)
	return nil
}

func probeHookCheckInput(inputRaw string) {
	var inputParsed map[string]any
	if err := json.Unmarshal([]byte(inputRaw), &inputParsed); err != nil || inputParsed == nil {
		reason := "input must be a JSON object"
		if err != nil {
			reason = err.Error()
		}
		fmt.Fprintf(os.Stderr, "ssg probe hook: --input must be valid JSON object: %s\n", reason)
		osExit(1)
	}
}

func probeHookEvaluate(tool, inputRaw string, explicit wire.AgentContext, rules []db.Rule) probeEvalOutcome {
	ac := dryRunContext(explicit)
	ac.StreamLive = evalStreamLive()
	inputRaw = string(wire.InjectAgentContext(json.RawMessage(inputRaw), ac))
	result, _ := probeEvalViaEngine(tool, inputRaw, rules)
	return result
}

func probeHookFindings(result probeEvalOutcome, blocked bool, rules []db.Rule) (findings, hints []string) {
	if blocked {
		ruleID := result.ruleID
		if ruleID == "" {
			ruleID = "unknown"
		}
		findings = append(findings, "BLOCKED by rule: "+ruleID)
		if result.message != "" {
			findings = append(findings, "Message: "+result.message)
		}
	}
	if result.ruleID != "" {
		hints = append(hints, "Rule: "+result.ruleID)
	}
	if result.substitute != "" {
		hints = append(hints, "Substitute: "+result.substitute)
	}
	if !probeHasUserRules(rules) {
		hints = append(hints, "No rules loaded (only the sealed kernel rules apply) — result may not reflect production hook behavior")
	}
	if result.loadErr != "" {
		hints = append(hints, "Rules failed to load: "+result.loadErr)
	}
	if _, _, live := probeResolvedLiveDaemon(); live {
		hints = append(hints, "Live daemon found: the probe did not query it. Verdict is from the local rulesync load")
	}
	return findings, hints
}

func probeHasUserRules(rules []db.Rule) bool {
	for _, r := range rules {
		if !rulesync.IsKernelID(r.ID) {
			return true
		}
	}
	return false
}

func probeNilStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type probeEvalOutcome struct {
	decision   string
	ruleID     string
	message    string
	substitute string
	sourceFile string
	loadErr    string
}

func probeEvalViaEngine(tool, inputRaw string, rules []db.Rule) (probeEvalOutcome, bool) {
	mode := modeReadFull().Mode
	if mode == "off" {
		return probeEvalOutcome{decision: wire.Allow}, true
	}
	req := probeEngineRequest(tool, inputRaw)
	if len(rules) == 0 {
		out, _ := probeHardBlockStage(req, mode)
		return out, true
	}
	rules = guardrails.ApplyToRules(rules)

	_, _, ruleMeta, _, serErr := serialize.BuildWire(rules)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(rules))
	}
	eng := goengine.NewConfigured()
	if loadErr := goEngineLoadRules(eng, rules, ruleMeta); loadErr != nil {
		return probeLoadFailure(req, mode, loadErr), true
	}
	resp := eng.Evaluate(req)
	if !resp.Matched || resp.Result == nil {
		return probeEvalOutcome{decision: wire.Allow}, true
	}
	return probeOutcomeOf(resp.Result, mode), true
}

func probeEngineRequest(tool, inputRaw string) goengine.EvalRequest {
	cwd, _ := os.Getwd()
	return goengine.EvalRequest{
		Tool:                 tool,
		Input:                json.RawMessage(inputRaw),
		PID:                  os.Getppid(),
		Cwd:                  cwd,
		RuleWriteEnforcement: config.HookRuleWriteEnforcement(),
	}
}

func probeHardBlockStage(req goengine.EvalRequest, mode string) (probeEvalOutcome, bool) {
	resp := goengine.New().Evaluate(req)
	if !resp.Matched || resp.Result == nil {
		return probeEvalOutcome{decision: wire.Allow}, false
	}
	return probeOutcomeOf(resp.Result, mode), true
}

func probeLoadFailure(req goengine.EvalRequest, mode string, loadErr error) probeEvalOutcome {
	out, hit := probeHardBlockStage(req, mode)
	if config.FailClosed() {
		if hit && out.decision == wire.Block {
			out.loadErr = loadErr.Error()
			return out
		}
		blocked := probeEvalOutcome{
			decision: wire.Block,
			message:  "governance rules failed to load (fail-closed)",
			loadErr:  loadErr.Error(),
		}
		if hit {
			blocked.ruleID = out.ruleID
			blocked.sourceFile = out.sourceFile
		}
		return blocked
	}
	if hit {
		out.loadErr = loadErr.Error()
		return out
	}
	return probeEvalOutcome{decision: wire.Allow, loadErr: loadErr.Error()}
}

func probeOutcomeOf(res *wire.EvalResult, mode string) probeEvalOutcome {
	evalApplyMode(res, mode)
	return probeEvalOutcome{
		decision:   res.Decision,
		ruleID:     res.RuleID,
		message:    res.Reason,
		substitute: res.Substitute,
		sourceFile: res.SourceFile,
	}
}

func newProbeCwdCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "cwd",
		Short: "Workspace map: scripts, worktree, project root",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeCwd()
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output (output is always JSON)")
	return cmd
}

type probeWorktree struct {
	IsWorktree   bool    `json:"isWorktree"`
	MainWorktree *string `json:"mainWorktree"`
	Branch       *string `json:"branch"`
}

type probeCwdEnvelope struct {
	probeEnvelope
	Cwd             string            `json:"cwd"`
	ProjectRoot     *string           `json:"projectRoot"`
	Worktree        probeWorktree     `json:"worktree"`
	PackageJsonPath *string           `json:"packageJsonPath"`
	Scripts         map[string]string `json:"scripts"`
	SuggestedRun    map[string]string `json:"suggestedRun"`
	NearestRulesDir *string           `json:"nearestRulesDir"`
	SettingsFile    *string           `json:"settingsFile"`
}

func runProbeCwd() error {
	t0 := time.Now()
	cwd, _ := os.Getwd()

	projectRoot := probeFindProjectRoot(cwd)
	worktree := probeDetectWorktree(cwd)
	pkgPath := probeFindNearestPackageJSON(cwd)
	scripts := map[string]string{}
	if pkgPath != "" {
		scripts = probeReadScripts(pkgPath)
	}
	suggested := probeBuildSuggestedRun(scripts)
	nearestRulesDir := probeFindNearestRulesDir(cwd)
	settingsFile := probeFindSettingsFile(cwd)

	var findings []string
	var hints []string
	warnings := 0

	if projectRoot == "" {
		findings = append(findings, "No project root found (.claude/settings.json or .sigmashake/config.toml)")
	}
	if worktree.IsWorktree {
		findings = append(findings, "Running inside a git worktree — some monorepo scripts may be unavailable")
		warnings++
		mw := "unknown"
		if worktree.MainWorktree != nil {
			mw = *worktree.MainWorktree
		}
		hints = append(hints, "Main worktree: "+mw)
	}
	if pkgPath == "" {
		findings = append(findings, "No package.json found — bun run commands may fail")
	} else if len(scripts) == 0 {
		hints = append(hints, "package.json has no scripts")
	}
	if len(suggested) > 0 {
		b, _ := json.Marshal(suggested)
		hints = append(hints, "Preferred run commands: "+string(b))
	}

	env := probeCwdEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "cwd",
			OK:       len(findings) == warnings,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Cwd:             cwd,
		ProjectRoot:     probeNilStr(projectRoot),
		Worktree:        worktree,
		PackageJsonPath: probeNilStr(pkgPath),
		Scripts:         scripts,
		SuggestedRun:    suggested,
		NearestRulesDir: probeNilStr(nearestRulesDir),
		SettingsFile:    probeNilStr(settingsFile),
	}
	probeEmit(env)
	return nil
}

func probeFindProjectRoot(cwd string) string {
	dir := cwd
	for i := 0; i < 50; i++ {
		if probeFileExists(filepath.Join(dir, ".claude", "settings.json")) ||
			probeFileExists(filepath.Join(dir, ".sigmashake", "config.toml")) ||
			probeFileExists(filepath.Join(dir, ".git")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func probeFindSettingsFile(cwd string) string {
	dir := cwd
	for i := 0; i < 50; i++ {
		claude := filepath.Join(dir, ".claude", "settings.json")
		if probeFileExists(claude) {
			return claude
		}
		cfg := filepath.Join(dir, ".sigmashake", "config.toml")
		if probeFileExists(cfg) {
			return cfg
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func probeDetectWorktree(cwd string) probeWorktree {
	out := probeWorktree{}
	gitDir, code := probeGitOutput(cwd, "rev-parse", "--git-dir")
	if code != 0 {
		return out
	}
	gitDir = strings.TrimSpace(gitDir)
	out.IsWorktree = filepath.Base(filepath.Dir(gitDir)) == "worktrees"

	if branch, bc := probeGitOutput(cwd, "rev-parse", "--abbrev-ref", "HEAD"); bc == 0 {
		b := strings.TrimSpace(branch)
		out.Branch = probeNilStr(b)
	}

	if out.IsWorktree {
		if listOut, lc := probeGitOutput(cwd, "worktree", "list", "--porcelain"); lc == 0 {
			for _, line := range strings.Split(listOut, "\n") {
				if strings.HasPrefix(line, "worktree ") {
					mw := strings.TrimSpace(line[len("worktree "):])
					out.MainWorktree = probeNilStr(mw)
					break
				}
			}
		}
	}
	return out
}

func probeGitOutput(cwd string, args ...string) (string, int) {
	cmd := exec.Command("git", args...)
	winhide.Hide(cmd)
	cmd.Dir = cwd
	var buf strings.Builder
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return buf.String(), ee.ExitCode()
		}
		return "", -1
	}
	return buf.String(), 0
}

func probeFindNearestPackageJSON(cwd string) string {
	current, _ := filepath.Abs(cwd)
	for i := 0; i < 20; i++ {
		candidate := filepath.Join(current, "package.json")
		if probeFileExists(candidate) {
			return candidate
		}
		parent := filepath.Dir(current)
		if parent == current || parent == string(filepath.Separator) {
			break
		}
		current = parent
	}
	return ""
}

func probeReadScripts(pkgPath string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return out
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return out
	}
	for k, v := range pkg.Scripts {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
		}
	}
	return out
}

func probeBuildSuggestedRun(scripts map[string]string) map[string]string {
	suggestions := map[string]string{}
	mappings := [][2]string{
		{"test", "run test"},
		{"typecheck", "run typecheck"},
		{"build", "run build"},
		{"dev", "run dev"},
		{"lint", "run lint"},
		{"fix", "run fix"},
	}
	for _, m := range mappings {
		intent, cmd := m[0], m[1]
		if _, ok := scripts[intent]; ok {
			suggestions[intent] = "bun " + cmd
			continue
		}
		keys := make([]string, 0, len(scripts))
		for k := range scripts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.HasSuffix(k, ":"+intent) {
				suggestions[intent] = "bun run " + k
				break
			}
		}
	}
	return suggestions
}

func probeFindNearestRulesDir(cwd string) string {
	current, _ := filepath.Abs(cwd)
	for i := 0; i < 20; i++ {
		candidate := filepath.Join(current, ".sigmashake", "rules")
		if probeFileExists(candidate) {
			return candidate
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return ""
}

func newProbeStatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stat <path...>",
		Short: "File freshness: sha, mtime, GTS-rewrite risk",
		RunE: func(_ *cobra.Command, args []string) error {
			return runProbeStat(args)
		},
	}
	return cmd
}

//goperf:ignore GP001 wire key order
type probeFileStat struct {
	Path           string   `json:"path"`
	Exists         bool     `json:"exists"`
	Sha            *string  `json:"sha"`
	Mtime          *int64   `json:"mtime"`
	Size           *int64   `json:"size"`
	LastReadEpoch  *int64   `json:"lastReadEpoch"`
	LastReadAgo    *string  `json:"lastReadAgo"`
	GtsWillRewrite bool     `json:"gtsWillRewrite"`
	Warnings       []string `json:"warnings"`
}

type probeStatEnvelope struct {
	probeEnvelope
	Files []probeFileStat `json:"files"`
}

var probeGtsRewritePatterns = lazyRes([]string{
	`'`,
	`,\s*[}\]]`,
	`console\.\w+\([^)]*\)\s*\n`,
})

func runProbeStat(paths []string) error {
	t0 := time.Now()

	if len(paths) == 0 {
		fmt.Fprint(os.Stderr, "ssg probe stat: at least one path required\n")
		osExit(1)
	}

	results := make([]probeFileStat, 0, len(paths))
	for _, p := range paths {
		results = append(results, probeStatPath(p))
	}

	findings := make([]string, 0, len(results))
	for _, r := range results {
		for _, w := range r.Warnings {
			findings = append(findings, r.Path+": "+w)
		}
	}

	hints := probeStatHints(results)

	env := probeStatEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "stat",
			OK:       len(findings) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Files: results,
	}
	probeEmit(env)
	return nil
}

func probeStatHints(results []probeFileStat) []string {
	var hints []string
	var missing []string
	var gts []string
	for _, r := range results {
		if !r.Exists {
			missing = append(missing, r.Path)
		}
		if r.GtsWillRewrite {
			gts = append(gts, r.Path)
		}
	}
	if len(missing) > 0 {
		hints = append(hints, "Missing files: "+strings.Join(missing, ", "))
	}
	if len(gts) > 0 {
		hints = append(hints, "Run npx gts fix before editing: "+strings.Join(gts, ", "))
	}
	return hints
}

func probeStatPath(rawPath string) probeFileStat {
	path, _ := filepath.Abs(rawPath)

	fi, err := os.Stat(path)
	if err != nil {
		return probeFileStat{
			Path:     path,
			Exists:   false,
			Warnings: []string{"File does not exist"},
		}
	}

	mtime := fi.ModTime().UnixMilli()
	size := fi.Size()

	sha := probeComputeSha(path)
	gtsWillRewrite := probeEstimateGtsRewrite(path)

	var lastReadEpoch *int64
	var lastReadAgo *string

	var warnings []string
	if gtsWillRewrite {
		warnings = append(warnings, "GTS will likely reformat this file — re-read after npx gts fix before editing")
	}

	mtimeCopy := mtime
	sizeCopy := size
	return probeFileStat{
		Path:           path,
		Exists:         true,
		Sha:            probeNilStr(sha),
		Mtime:          &mtimeCopy,
		Size:           &sizeCopy,
		LastReadEpoch:  lastReadEpoch,
		LastReadAgo:    lastReadAgo,
		GtsWillRewrite: gtsWillRewrite,
		Warnings:       probeStrings(warnings),
	}
}

func probeComputeSha(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

func probeEstimateGtsRewrite(filePath string) bool {
	if !strings.HasSuffix(filePath, ".ts") && !strings.HasSuffix(filePath, ".tsx") {
		return false
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	content := string(data)
	for _, re := range probeGtsRewritePatterns() {
		if re.MatchString(content) {
			return true
		}
	}
	return false
}

func newProbeRenderCmd() *cobra.Command {
	var selector string
	cmd := &cobra.Command{
		Use:   "render <url>",
		Short: "Fetch a local URL and return an HTML structure summary",
		RunE: func(_ *cobra.Command, args []string) error {
			return runProbeRender(args, selector)
		},
	}
	cmd.Flags().StringVar(&selector, "selector", "", "comma-separated CSS selector hints to count (e.g. h1,article,#main)")
	return cmd
}

type probeRenderResult struct {
	URL             string         `json:"url"`
	FinalURL        string         `json:"finalUrl"`
	Status          int            `json:"status"`
	ContentType     *string        `json:"contentType"`
	TitleText       *string        `json:"titleText"`
	TitleTextLen    int            `json:"titleTextLen"`
	SelectorHits    map[string]int `json:"selectorHits"`
	MetaDescription *string        `json:"metaDescription"`
	H1Texts         []string       `json:"h1Texts"`
	JsHydrationHint bool           `json:"jsHydrationHint"`
	BodyLength      int            `json:"bodyLength"`
	SourcePath      *string        `json:"sourcePath"`
}

type probeRenderEnvelope struct {
	probeEnvelope
	Render *probeRenderResult `json:"render"`
}

func runProbeRender(args []string, selectorFlag string) error {
	t0 := time.Now()
	if len(args) == 0 || args[0] == "" {
		fmt.Fprint(os.Stderr, "ssg probe render: <url> required\n")
		osExit(1)
	}
	url := args[0]

	selectors := probeParseSelectors(selectorFlag)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		probeEmitRenderFetchFailed(t0, err)
		return nil
	}

	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		probeEmitRenderFetchFailed(t0, err)
		return nil
	}
	defer res.Body.Close()

	result, findings, hints := probeRenderSummarize(res, url, selectors)

	env := probeRenderEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "render",
			OK:       len(findings) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Render: &result,
	}
	probeEmit(env)
	return nil
}

func probeParseSelectors(selectorFlag string) []string {
	var selectors []string
	if selectorFlag != "" {
		for _, s := range strings.Split(selectorFlag, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				selectors = append(selectors, s)
			}
		}
	}
	return selectors
}

func probeEmitRenderFetchFailed(t0 time.Time, err error) {
	var findings []string
	findings = append(findings, "Fetch failed: "+err.Error())
	env := probeRenderEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "render",
			OK:       false,
			Findings: probeStrings(findings),
			Hints:    []string{"Is the dev server running? Check: ssg probe health"},
			MS:       time.Since(t0).Milliseconds(),
		},
		Render: nil,
	}
	probeEmit(env)
}

func probeRenderSummarize(res *http.Response, url string, selectors []string) (result probeRenderResult, findings, hints []string) {
	status := res.StatusCode
	finalURL := url
	if res.Request != nil && res.Request.URL != nil {
		finalURL = res.Request.URL.String()
	}
	var contentType *string
	if ct := res.Header.Get("content-type"); ct != "" {
		contentType = probeNilStr(ct)
	}
	bodyBytes, _ := io.ReadAll(res.Body)
	html := string(bodyBytes)

	if status >= 400 {
		findings = append(findings, fmt.Sprintf("HTTP %d from %s", status, url))
	}

	selectorHits := map[string]int{}
	for _, sel := range selectors {
		selectorHits[sel] = probeCountSelector(html, sel)
	}

	title := probeExtractTitle(html)
	metaDesc := probeExtractMeta(html, "description")
	h1s := probeExtractH1s(html)
	hydration := probeDetectHydration(html)
	sourcePath := probeGuessSourcePath(html)

	if hydration {
		hints = append(hints, "Page uses client-side hydration — rendered HTML may differ from SSR output")
	}
	if len(h1s) == 0 && len(html) > 100 {
		hints = append(hints, "No <h1> found — check the page template")
	}

	result = probeRenderResult{
		URL:             url,
		FinalURL:        finalURL,
		Status:          status,
		ContentType:     contentType,
		TitleText:       probeNilStr(title),
		TitleTextLen:    len(title),
		SelectorHits:    selectorHits,
		MetaDescription: probeNilStr(metaDesc),
		H1Texts:         probeStrings(h1s),
		JsHydrationHint: hydration,
		BodyLength:      len(html),
		SourcePath:      probeNilStr(sourcePath),
	}
	return result, findings, hints
}

var probeSimpleTagRe = lazyRe(`^[a-zA-Z][a-zA-Z0-9]*$`)

func probeCountSelector(html, selector string) int {
	tag := strings.TrimLeft(selector, "#.")
	tag = strings.SplitN(tag, "[", 2)[0]
	if !probeSimpleTagRe().MatchString(tag) {
		return 0
	}
	re := regexp.MustCompile(`(?i)<` + regexp.QuoteMeta(tag) + `[\s>]`)
	return len(re.FindAllString(html, -1))
}

var (
	probeTitleRe = lazyRe(`(?i)<title[^>]*>([^<]*)</title>`)
	probeH1Re    = lazyRe(`(?is)<h1[^>]*>(.*?)</h1>`)
	probeTagRe   = lazyRe(`<[^>]+>`)
	probeSrcMap  = lazyRe(`//# sourceMappingURL=([^\s'"]+)`)
	probeNextPg  = lazyRe(`"page":"([^"]+)"`)
)

func probeExtractTitle(html string) string {
	m := probeTitleRe().FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func probeExtractMeta(html, name string) string {
	re := regexp.MustCompile(`(?i)<meta[^>]+name=["']` + regexp.QuoteMeta(name) + `["'][^>]+content=["']([^"']*)["']`)
	m := re.FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func probeExtractH1s(html string) []string {
	var out []string
	for _, m := range probeH1Re().FindAllStringSubmatch(html, -1) {
		if len(out) >= 5 {
			break
		}
		text := strings.TrimSpace(probeTagRe().ReplaceAllString(m[1], ""))
		if text != "" {
			out = append(out, text)
		}
	}
	return out
}

func probeDetectHydration(html string) bool {
	return strings.Contains(html, "__NEXT_DATA__") ||
		strings.Contains(html, "window.__NUXT__") ||
		strings.Contains(html, "data-reactroot") ||
		strings.Contains(html, "ng-version") ||
		strings.Contains(html, "data-svelte")
}

func probeGuessSourcePath(html string) string {
	if m := probeSrcMap().FindStringSubmatch(html); m != nil {
		return m[1]
	}
	if m := probeNextPg().FindStringSubmatch(html); m != nil {
		return "pages" + m[1] + ".tsx"
	}
	return ""
}

func newProbeCheckCmd() *cobra.Command {
	var (
		filesFlag string
		since     string
	)
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Scoped TypeScript diagnostics for specific files",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeCheck(filesFlag, since)
		},
	}
	f := cmd.Flags()
	f.StringVar(&filesFlag, "files", "", "comma-separated file list (a.ts,b.ts)")
	f.StringVar(&since, "since", "", "git ref — diff *.ts/*.tsx changed since this ref")
	return cmd
}

const probeCheckTimeout = 30 * time.Second

type probeDiagnostic struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type probeCheckResult struct {
	Files          []string          `json:"files"`
	Diagnostics    []probeDiagnostic `json:"diagnostics"`
	ScopedBudgetMs int64             `json:"scopedBudgetMs"`
	RanCommand     string            `json:"ranCommand"`
	Since          *string           `json:"since"`
}

type probeCheckEnvelope struct {
	probeEnvelope
	Check probeCheckResult `json:"check"`
}

var probeTscLineRe = lazyRe(`^(.+?)\((\d+),(\d+)\):\s+(?:error|warning)\s+(TS\d+):\s+(.+)$`)

func runProbeCheck(filesFlag, since string) error {
	t0 := time.Now()

	files := probeCheckFiles(filesFlag, since)

	if len(files) == 0 {
		fmt.Fprint(os.Stderr, "ssg probe check: --files=<a,b,...> or --since=<ref> required\n")
		osExit(1)
	}

	resolvedFiles := make([]string, 0, len(files))
	requestedSet := map[string]bool{}
	for _, f := range files {
		abs, _ := filepath.Abs(f)
		resolvedFiles = append(resolvedFiles, abs)
		requestedSet[abs] = true
	}

	firstFileDir := filepath.Dir(resolvedFiles[0])
	tsconfig := probeFindTsConfig(firstFileDir)

	var findings []string

	var nonExistent []string
	for _, f := range resolvedFiles {
		if !probeFileExists(f) {
			nonExistent = append(nonExistent, f)
		}
	}
	if len(nonExistent) > 0 {
		findings = append(findings, "Files not found: "+strings.Join(nonExistent, ", "))
	}

	ranCommand, diagnostics := probeCheckRunTypeChecker(files, tsconfig, requestedSet)

	findings, hints := probeCheckReport(findings, files, diagnostics, len(nonExistent))

	okCount := 0
	for _, f := range findings {
		if !strings.HasPrefix(f, "Files not found") {
			okCount++
		}
	}

	if diagnostics == nil {
		diagnostics = []probeDiagnostic{}
	}

	env := probeCheckEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "check",
			OK:       okCount == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Check: probeCheckResult{
			Files:          resolvedFiles,
			Diagnostics:    diagnostics,
			ScopedBudgetMs: time.Since(t0).Milliseconds(),
			RanCommand:     ranCommand,
			Since:          probeNilStr(since),
		},
	}
	probeEmit(env)
	return nil
}

func probeCheckFiles(filesFlag, since string) []string {
	var files []string
	if filesFlag != "" {
		for _, f := range strings.Split(filesFlag, ",") {
			f = strings.TrimSpace(f)
			if f != "" {
				files = append(files, f)
			}
		}
	} else if since != "" {
		files = probeGetSinceFiles(since)
	}
	return files
}

func probeLocalBin(dir, name string) string {
	p := filepath.Join(dir, "node_modules", ".bin", name)
	if runtime.GOOS == "windows" {
		if c := p + ".cmd"; probeFileExists(c) {
			return c
		}
	}
	return p
}

func probeCheckRunTypeChecker(files []string, tsconfig string, requestedSet map[string]bool) (string, []probeDiagnostic) {
	cwd, _ := os.Getwd()
	localGts := probeLocalBin(cwd, "gts")
	localTsc := probeLocalBin(cwd, "tsc")

	if probeFileExists(localGts) {
		args := append([]string{"check"}, files...)
		combined := probeRunCheck(localGts, args, probeCheckTimeout)
		return "gts check " + strings.Join(files, " "), probeParseTscOutput(combined, requestedSet)
	}
	tscBin := "tsc"
	if probeFileExists(localTsc) {
		tscBin = localTsc
	}
	if tsconfig != "" {
		combined := probeRunCheck(tscBin, []string{"--noEmit", "--project", tsconfig}, probeCheckTimeout)
		return "tsc --noEmit --project " + tsconfig, probeParseTscOutput(combined, requestedSet)
	}
	args := append([]string{"--noEmit"}, files...)
	combined := probeRunCheck(tscBin, args, probeCheckTimeout)
	return "tsc --noEmit " + strings.Join(files, " "), probeParseTscOutput(combined, requestedSet)
}

func probeCheckReport(findings, files []string, diagnostics []probeDiagnostic, nonExistentCount int) ([]string, []string) {
	var hints []string
	for _, d := range diagnostics {
		findings = append(findings, fmt.Sprintf("%s:%d:%d: %s: %s", d.File, d.Line, d.Col, d.Code, d.Message))
	}
	if len(diagnostics) == 0 && nonExistentCount == 0 {
		hints = append(hints, "No type errors in: "+strings.Join(files, ", "))
	}
	if len(diagnostics) > 0 {
		hints = append(hints, "Fix errors before editing to avoid compile-fail retry loops")
	}
	return findings, hints
}

func probeRunCheck(bin string, args []string, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	winhide.Hide(cmd)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	_ = cmd.Run()
	return out.String()
}

func probeFindTsConfig(startDir string) string {
	current, _ := filepath.Abs(startDir)
	for i := 0; i < 10; i++ {
		candidate := filepath.Join(current, "tsconfig.json")
		if probeFileExists(candidate) {
			return candidate
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return ""
}

func probeParseTscOutput(output string, requestedFiles map[string]bool) []probeDiagnostic {
	var diagnostics []probeDiagnostic
	for _, line := range strings.Split(output, "\n") {
		m := probeTscLineRe().FindStringSubmatch(line)
		if m == nil {
			continue
		}
		abs, _ := filepath.Abs(m[1])
		if len(requestedFiles) > 0 && !requestedFiles[abs] {
			continue
		}
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		diagnostics = append(diagnostics, probeDiagnostic{
			File:    m[1],
			Line:    ln,
			Col:     col,
			Code:    m[4],
			Message: strings.TrimSpace(m[5]),
		})
	}
	return diagnostics
}

func probeGetSinceFiles(since string) []string {
	out, code := probeGitOutputCwd("diff", "--name-only", "--diff-filter=ACM", since, "--", "*.ts", "*.tsx")
	if code != 0 {
		return nil
	}
	var files []string
	for _, f := range strings.Split(out, "\n") {
		f = strings.TrimSpace(f)
		if strings.HasSuffix(f, ".ts") || strings.HasSuffix(f, ".tsx") {
			files = append(files, f)
		}
	}
	return files
}

func probeGitOutputCwd(args ...string) (string, int) {
	cwd, _ := os.Getwd()
	return probeGitOutput(cwd, args...)
}

func newProbeStateCmd() *cobra.Command {
	var target string
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Runtime snapshot: daemon pid, SQLite, ports",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeState(target)
		},
	}
	cmd.Flags().StringVar(&target, "target", "all", "daemon|sqlite|ports|all")
	return cmd
}

//goperf:ignore GP001 wire key order
type probeDaemonState struct {
	PID          *int    `json:"pid"`
	Alive        bool    `json:"alive"`
	SocketPath   string  `json:"socketPath"`
	SocketExists bool    `json:"socketExists"`
	Uptime       *string `json:"uptime"`
}

type probeSqliteState struct {
	Path   string  `json:"path"`
	Exists bool    `json:"exists"`
	Busy   bool    `json:"busy"`
	Error  *string `json:"error"`
}

type probePortBinding struct {
	Port    int     `json:"port"`
	PID     *int    `json:"pid"`
	Process *string `json:"process"`
}

type probeStateEnvelope struct {
	probeEnvelope
	Daemon *probeDaemonState  `json:"daemon"`
	Sqlite *probeSqliteState  `json:"sqlite"`
	Ports  []probePortBinding `json:"ports"`
}

func runProbeState(target string) error {
	t0 := time.Now()
	if target == "" {
		target = "all"
	}
	all := target == "all"

	var findings []string
	var hints []string

	var daemonState *probeDaemonState
	var sqliteState *probeSqliteState
	var portBindings []probePortBinding

	if all || target == "daemon" {
		daemonState = probeStateDaemon(&findings, &hints)
	}

	if all || target == "sqlite" {
		sqliteState = probeStateSqlite(&findings, &hints)
	}

	if all || target == "ports" {
		portBindings = probeStatePorts(&hints)
	}

	env := probeStateEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "state",
			OK:       len(findings) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Daemon: daemonState,
		Sqlite: sqliteState,
		Ports:  portBindings,
	}
	probeEmit(env)
	return nil
}

func probeStateDaemon(findings, hints *[]string) *probeDaemonState {
	pid := readDaemonPID()
	alive := pid > 0 && procAlive(pid)
	socketPath := config.ResolveDaemonSocket()
	socketExists := probeFileExists(socketPath)
	if !alive {
		if _, livePID, ok := probeResolvedLiveDaemon(); ok {
			alive, pid = true, livePID
		}
	}
	var uptime *string
	if alive && pid > 0 {
		if u := probeProcessUptime(pid); u != "" {
			uptime = probeNilStr(u)
		}
	}
	var pidPtr *int
	if pid > 0 {
		p := pid
		pidPtr = &p
	}
	state := &probeDaemonState{
		PID:          pidPtr,
		Alive:        alive,
		SocketPath:   socketPath,
		SocketExists: socketExists,
		Uptime:       uptime,
	}
	probeStateDaemonNotes(alive, socketExists, findings, hints)
	return state
}

func probeStateDaemonNotes(alive, socketExists bool, findings, hints *[]string) {
	if alive {
		return
	}
	if socketExists {
		*findings = append(*findings, "Daemon socket exists but daemon is not running — stale socket")
		*hints = append(*hints, "Run: ssg daemon to restart")
		return
	}
	*hints = append(*hints, "Daemon not running — eval uses inline mode (slower)")
}

func probeStatePorts(hints *[]string) []probePortBinding {
	portBindings := probeScanPorts([]int{5599, 8787, 3333})
	for _, b := range portBindings {
		if b.Port == 5599 && b.PID == nil {
			*hints = append(*hints, "Dashboard port 5599 not in use — run: ssg serve")
		}
	}
	return portBindings
}

func probeStateSqlite(findings, hints *[]string) *probeSqliteState {
	st := probeSqlite(config.DBPath())
	if st.Busy {
		*findings = append(*findings, "SQLite rules.db is locked (SQLITE_BUSY) — concurrent access detected")
		*hints = append(*hints, "Wait for other ssg processes to finish or check: ssg daemon --status")
	}
	if !st.Exists {
		*hints = append(*hints, "rules.db not found — run: ssg setup")
	}
	return &st
}

func probeProcessUptime(pid int) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	out, code := probeCmdOutput("ps", "-o", "etime=", "-p", strconv.Itoa(pid))
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(out)
}

func probeSqlite(dbPath string) probeSqliteState {
	if !probeFileExists(dbPath) {
		return probeSqliteState{Path: dbPath, Exists: false, Busy: false, Error: nil}
	}
	database, err := db.Open(dbPath)
	if err != nil {
		msg := err.Error()
		busy := strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(strings.ToLower(msg), "database is locked")
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return probeSqliteState{Path: dbPath, Exists: true, Busy: busy, Error: &msg}
	}
	defer database.Close()
	if _, err := database.ListRules(context.Background()); err != nil {
		msg := err.Error()
		busy := strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(strings.ToLower(msg), "database is locked")
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return probeSqliteState{Path: dbPath, Exists: true, Busy: busy, Error: &msg}
	}
	return probeSqliteState{Path: dbPath, Exists: true, Busy: false, Error: nil}
}

func probeScanPorts(ports []int) []probePortBinding {
	results := make([]probePortBinding, 0, len(ports))
	for _, port := range ports {
		out, code := probeCmdOutput("lsof", "-ti", "tcp:"+strconv.Itoa(port), "-sTCP:LISTEN")
		trimmed := strings.TrimSpace(out)
		if code != 0 || trimmed == "" {
			results = append(results, probePortBinding{Port: port, PID: nil, Process: nil})
			continue
		}
		firstLine := strings.SplitN(trimmed, "\n", 2)[0]
		pid, err := strconv.Atoi(strings.TrimSpace(firstLine))
		if err != nil {
			results = append(results, probePortBinding{Port: port, PID: nil, Process: nil})
			continue
		}
		var procName *string
		if nameOut, nc := probeCmdOutput("ps", "-o", "comm=", "-p", strconv.Itoa(pid)); nc == 0 {
			n := strings.TrimSpace(nameOut)
			procName = probeNilStr(n)
		}
		p := pid
		results = append(results, probePortBinding{Port: port, PID: &p, Process: procName})
	}
	return results
}

func newProbeImpactCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "impact <symbol|file>",
		Short: "Symbol blast radius via the oracle index",
		RunE: func(_ *cobra.Command, args []string) error {
			return runProbeImpact(args)
		},
	}
	return cmd
}

type probeImpactEntry struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Kind      string `json:"kind"`
	Signature string `json:"signature"`
}

type probeImpactResult struct {
	Query            string             `json:"query"`
	Definitions      []probeImpactEntry `json:"definitions"`
	References       []probeImpactEntry `json:"references"`
	CrossPackageHits int                `json:"crossPackageHits"`
	RiskScore        string             `json:"riskScore"`
}

type probeImpactEnvelope struct {
	probeEnvelope
	Impact *probeImpactResult `json:"impact"`
}

func runProbeImpact(args []string) error {
	t0 := time.Now()
	if len(args) == 0 || args[0] == "" {
		fmt.Fprint(os.Stderr, "ssg probe impact: <symbol|file> required\n")
		osExit(1)
	}
	query := args[0]

	cwd, _ := os.Getwd()
	oraclePath := probeFindOracleTool(cwd)

	if oraclePath == "" {
		probeEmitImpactNoOracle(t0)
		return nil
	}

	oracleDir := filepath.Dir(filepath.Dir(oraclePath))
	indexPath := filepath.Join(filepath.Dir(oraclePath), "SYMBOLS.idx")

	searchQuery, isPath := probeImpactNormalizeQuery(query, probeImpactRoot(oraclePath, cwd))

	entries, findings, noResults := probeImpactRunOracle(oracleDir, oraclePath, searchQuery)
	var hints []string

	entries, noResults = probeImpactAdjustForPath(entries, searchQuery, isPath, len(findings), noResults)
	if noResults {
		findings, hints = probeImpactNoResultsNotes(query, isPath, findings, hints)
	}
	if len(entries) == 0 && !probeFileExists(indexPath) {
		hints = append(hints, "Symbol index not built — run: bun run tools/oracle/index.ts generate (expected at "+indexPath+")")
	}

	definitions, references := probeImpactSplit(entries)
	pkgCount, crossPackageHits := probeImpactPackages(entries)
	riskScore := probeImpactRisk(len(entries), crossPackageHits)

	findings, hints = probeImpactRiskNotes(riskScore, len(entries), pkgCount, findings, hints)

	definitions, references = probeImpactCap(definitions, references)

	env := probeImpactEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "impact",
			OK:       len(findings) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Impact: &probeImpactResult{
			Query:            query,
			Definitions:      definitions,
			References:       references,
			CrossPackageHits: crossPackageHits,
			RiskScore:        riskScore,
		},
	}
	probeEmit(env)
	return nil
}

func probeEmitImpactNoOracle(t0 time.Time) {
	env := probeImpactEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "impact",
			OK:       false,
			Findings: []string{"oracle tool not found — run from a sigmashake-gov directory"},
			Hints:    []string{"Run: bun run tools/oracle/index.ts generate to build the index"},
			MS:       time.Since(t0).Milliseconds(),
		},
		Impact: nil,
	}
	probeEmit(env)
}

func probeImpactRunOracle(oracleDir, oraclePath, searchQuery string) (entries []probeImpactEntry, findings []string, noResults bool) {
	rawOut, rawErr, code := probeRunOracle(oracleDir, oraclePath, searchQuery)
	rawOut = strings.TrimSpace(rawOut)
	rawErr = probeStripGateNoise(rawErr)

	if code != 0 || rawOut == "" {
		if rawErr == "" {
			noResults = true
		} else {
			if len(rawErr) > 200 {
				rawErr = rawErr[:200]
			}
			findings = append(findings, "oracle error: "+rawErr)
		}
	}

	return probeParseOracleEntries(rawOut), findings, noResults
}

func probeParseOracleEntries(rawOut string) []probeImpactEntry {
	var entries []probeImpactEntry
	if rawOut == "" {
		return entries
	}
	for _, l := range strings.Split(rawOut, "\n") {
		if l == "" {
			continue
		}
		if e, ok := probeParseOracleEntry(l); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

func probeImpactRiskNotes(riskScore string, entryCount, pkgCount int, findings, hints []string) ([]string, []string) {
	if riskScore == "high" {
		findings = append(findings, fmt.Sprintf("High blast radius: %d references across %d packages", entryCount, pkgCount))
		hints = append(hints, "Consider scoping your change to a single package first")
	}
	return findings, hints
}

func probeImpactCap(definitions, references []probeImpactEntry) ([]probeImpactEntry, []probeImpactEntry) {
	if len(definitions) > 20 {
		definitions = definitions[:20]
	}
	if len(references) > 30 {
		references = references[:30]
	}
	if definitions == nil {
		definitions = []probeImpactEntry{}
	}
	if references == nil {
		references = []probeImpactEntry{}
	}
	return definitions, references
}

func probeImpactAdjustForPath(entries []probeImpactEntry, searchQuery string, isPath bool, findingCount int, noResults bool) ([]probeImpactEntry, bool) {
	if !isPath {
		return entries, noResults
	}
	entries = probeImpactFilterByFile(entries, searchQuery)
	if len(entries) == 0 && findingCount == 0 {
		noResults = true
	}
	return entries, noResults
}

func probeImpactNoResultsNotes(query string, isPath bool, findings, hints []string) ([]string, []string) {
	if isPath {
		findings = append(findings, "File not in the oracle index: "+query)
		hints = append(hints, "impact takes a symbol name or a file that the oracle index covers (sigmashake-*/src, sigmashake-*/tools, shared/)")
	} else {
		findings = append(findings, "No results for: "+query)
	}
	return findings, hints
}

func probeImpactSplit(entries []probeImpactEntry) (definitions, references []probeImpactEntry) {
	defKinds := map[string]bool{
		"function": true, "class": true, "interface": true,
		"type": true, "const": true, "enum": true,
	}
	for _, e := range entries {
		if defKinds[strings.ToLower(e.Kind)] {
			definitions = append(definitions, e)
		} else {
			references = append(references, e)
		}
	}
	return definitions, references
}

func probeImpactPackages(entries []probeImpactEntry) (pkgCount, crossPackageHits int) {
	pkgs := map[string]bool{}
	for _, e := range entries {
		segs := regexp.MustCompile(`[/\\]`).Split(e.File, -1)
		if len(segs) > 2 {
			segs = segs[:2]
		}
		pkgs[strings.Join(segs, "/")] = true
	}
	if len(pkgs) > 1 {
		crossPackageHits = len(entries)
	}
	return len(pkgs), crossPackageHits
}

func probeImpactRisk(entryCount, crossPackageHits int) string {
	switch {
	case entryCount > 50 || crossPackageHits > 10:
		return "high"
	case entryCount > 10:
		return "medium"
	}
	return "low"
}

var probeImpactSourceExts = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true,
	".go": true, ".py": true, ".sh": true, ".json": true, ".md": true,
	".rs": true, ".toml": true,
}

func probeImpactRoot(oraclePath, cwd string) string {
	resolved, err := filepath.EvalSymlinks(oraclePath)
	if err != nil {
		return cwd
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(resolved)))
}

func probeImpactNormalizeQuery(query, root string) (string, bool) {
	isPath := strings.ContainsAny(query, `/\`) || probeImpactSourceExts[strings.ToLower(filepath.Ext(query))]
	if !isPath {
		return query, false
	}
	if filepath.IsAbs(query) && root != "" {
		if rel, err := filepath.Rel(root, query); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			query = rel
		}
	}
	return path.Clean(strings.ReplaceAll(filepath.ToSlash(query), `\`, "/")), true
}

func probeImpactFilterByFile(entries []probeImpactEntry, p string) []probeImpactEntry {
	p = strings.ToLower(p)
	var kept []probeImpactEntry
	for _, e := range entries {
		if strings.Contains(strings.ToLower(filepath.ToSlash(e.File)), p) {
			kept = append(kept, e)
		}
	}
	return kept
}

func probeFindOracleTool(cwd string) string {
	current, _ := filepath.Abs(cwd)
	for i := 0; i < 10; i++ {
		candidate := filepath.Join(current, "tools", "oracle", "index.ts")
		if probeFileExists(candidate) {
			return candidate
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return ""
}

func probeRunOracle(oracleDir, oraclePath, query string) (stdout, stderr string, code int) {
	cmd := exec.Command("bun", "run", oraclePath, query, "--plain")
	winhide.Hide(cmd)
	cmd.Dir = oracleDir
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), ee.ExitCode()
		}
		return outBuf.String(), errBuf.String(), -1
	}
	return outBuf.String(), errBuf.String(), 0
}

func probeStripGateNoise(stderr string) string {
	var kept []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "[powergate]") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func probeParseOracleEntry(line string) (probeImpactEntry, bool) {
	parts := strings.Split(line, "|")
	if len(parts) < 4 {
		return probeImpactEntry{}, false
	}
	fileLine := parts[1]
	colonIdx := strings.LastIndex(fileLine, ":")
	if colonIdx < 0 {
		return probeImpactEntry{}, false
	}
	lineNum, err := strconv.Atoi(fileLine[colonIdx+1:])
	if err != nil {
		return probeImpactEntry{}, false
	}
	return probeImpactEntry{
		File:      fileLine[:colonIdx],
		Line:      lineNum,
		Kind:      strings.TrimSpace(parts[2]),
		Signature: strings.TrimSpace(parts[3]),
	}, true
}

func newProbeHealthCmd() *cobra.Command {
	var (
		all     bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Concurrent health check of all dev servers in the service registry",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeHealth()
		},
	}
	f := cmd.Flags()
	f.BoolVar(&all, "all", false, "check all services (no-op — all services are always checked)")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output (output is always JSON)")
	return cmd
}

const probeHealthTimeout = 2 * time.Second

type probeService struct {
	name       string
	port       int
	healthPath string
}

var probeServiceRegistry = []probeService{
	{"gov-dashboard", 5599, "/api/health"},
	{"hub", 8787, "/api/health"},
	{"mcp", 8788, "/health"},
	{"siem", 8789, "/health"},
	{"build", 8790, "/health"},
	{"calendar", 8791, "/healthz"},
	{"compliance", 8792, "/healthz"},
	{"sso", 8793, "/healthz"},
	{"docs", 3333, "/"},
	{"web", 8794, "/"},
	{"support", 8795, "/"},
	{"emailer", 8796, "/"},
}

type probeServiceResult struct {
	Name   string  `json:"name"`
	URL    string  `json:"url"`
	OK     bool    `json:"ok"`
	Status *int    `json:"status"`
	MS     int64   `json:"ms"`
	Error  *string `json:"error"`
}

type probeHealthEnvelope struct {
	probeEnvelope
	Services     []probeServiceResult `json:"services"`
	FirstFailure *string              `json:"firstFailure"`
}

func runProbeHealth() error {
	t0 := time.Now()

	results := make([]probeServiceResult, len(probeServiceRegistry))
	var wg sync.WaitGroup
	for i, svc := range probeServiceRegistry {
		wg.Add(1)
		go func(idx int, s probeService) {
			defer wg.Done()
			results[idx] = probeCheckService(s)
		}(i, svc)
	}
	wg.Wait()

	findings, hints, down := probeHealthReport(results)

	var firstFailure *string
	if len(down) > 0 {
		firstFailure = probeNilStr(down[0].Name)
	}

	env := probeHealthEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "health",
			OK:       len(down) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Services:     results,
		FirstFailure: firstFailure,
	}
	probeEmit(env)
	return nil
}

func probeHealthReport(results []probeServiceResult) (findings, hints []string, down []probeServiceResult) {
	var up []probeServiceResult
	for _, r := range results {
		if r.OK {
			up = append(up, r)
		} else {
			down = append(down, r)
		}
	}
	for _, r := range down {
		findings = append(findings, r.Name+" ("+r.URL+"): "+probeServiceDownDetail(r))
	}
	if len(up) > 0 {
		names := make([]string, 0, len(up))
		for _, r := range up {
			names = append(names, r.Name)
		}
		hints = append(hints, fmt.Sprintf("%d service(s) healthy: %s", len(up), strings.Join(names, ", ")))
	}
	if len(down) > 0 {
		hints = append(hints, fmt.Sprintf("%d service(s) down — run `bun run <project>:dev` to start them", len(down)))
	}
	return findings, hints, down
}

func probeServiceDownDetail(r probeServiceResult) string {
	if r.Error != nil {
		return *r.Error
	}
	if r.Status != nil {
		return fmt.Sprintf("HTTP %d", *r.Status)
	}
	return "HTTP no response"
}

func probeCheckService(svc probeService) probeServiceResult {
	url := fmt.Sprintf("http://localhost:%d%s", svc.port, svc.healthPath)
	t0 := time.Now()

	ctx, cancel := context.WithTimeout(context.Background(), probeHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		e := err.Error()
		return probeServiceResult{Name: svc.name, URL: url, OK: false, Status: nil, MS: time.Since(t0).Milliseconds(), Error: &e}
	}
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		e := err.Error()
		if ctx.Err() == context.DeadlineExceeded || strings.Contains(strings.ToLower(e), "deadline") || strings.Contains(strings.ToLower(e), "context canceled") {
			e = "timeout"
		}
		return probeServiceResult{Name: svc.name, URL: url, OK: false, Status: nil, MS: time.Since(t0).Milliseconds(), Error: &e}
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	status := res.StatusCode
	ok := status >= 200 && status < 400
	return probeServiceResult{
		Name:   svc.name,
		URL:    url,
		OK:     ok,
		Status: &status,
		MS:     time.Since(t0).Milliseconds(),
		Error:  nil,
	}
}

func newProbeDesktopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "desktop",
		Short: "SigmaShake Desktop health: ssg binary, daemon, dashboard, updater, wizard",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeDesktop()
		},
	}
	return cmd
}

func probeUpdaterURLForGOOS(goos string) string {
	switch goos {
	case "darwin":
		return "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml"
	case "linux":
		return "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-linux-update.json"
	case "windows":
		return "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json"
	default:
		return ""
	}
}

var probeUpdaterURL = probeUpdaterURLForGOOS(runtime.GOOS)

var probeDashboardStrayPortRange = []int{5600, 5601, 5602, 5603, 5604, 5605, 5606, 5607, 5608, 5609, 5610}

type probeSsgBinaryInfo struct {
	Found      bool               `json:"found"`
	Path       *string            `json:"path"`
	Version    *string            `json:"version"`
	PathBinary *probeSsgBinaryRef `json:"pathBinary,omitempty"`
}

type probeSsgBinaryRef struct {
	Path    string  `json:"path"`
	Version *string `json:"version"`
}

//goperf:ignore GP001 wire key order
type probeDesktopDaemonInfo struct {
	PID          *int   `json:"pid"`
	Alive        bool   `json:"alive"`
	Unclear      string `json:"unclear,omitempty"`
	SocketExists bool   `json:"socketExists"`
	Namespace    string `json:"namespace"`
}

type probeDashboardInfo struct {
	Port         *int    `json:"port"`
	Reachable    bool    `json:"reachable"`
	StrayPort    *int    `json:"strayPort,omitempty"`
	StrayPID     *int    `json:"strayPid,omitempty"`
	StrayVersion *string `json:"strayVersion,omitempty"`
}

type probeUpdaterInfo struct {
	Reachable     bool    `json:"reachable"`
	LatestVersion *string `json:"latestVersion"`
	Error         *string `json:"error"`
}

//goperf:ignore GP001 wire key order
type probeWizardInfo struct {
	Exists         bool    `json:"exists"`
	Complete       bool    `json:"complete"`
	Profile        *string `json:"profile"`
	SetupCompleted bool    `json:"setupCompleted"`
}

type probeDesktopEnvelope struct {
	probeEnvelope
	SsgBinary probeSsgBinaryInfo     `json:"ssgBinary"`
	Daemon    probeDesktopDaemonInfo `json:"daemon"`
	Dashboard probeDashboardInfo     `json:"dashboard"`
	Updater   probeUpdaterInfo       `json:"updater"`
	Wizard    probeWizardInfo        `json:"wizard"`
	NextStep  *string                `json:"nextStep"`
}

func runProbeDesktop() error {
	t0 := time.Now()

	ssgBinary := probeFindSsgBinary()
	daemon := probeDesktopDaemon()
	dashboard := probeDesktopDashboard()
	updater := probeCheckUpdater()
	wizard := probeCheckWizard()

	var notes probeDesktopNotes
	notes.binary(ssgBinary)
	notes.bundledVsPath(ssgBinary)
	notes.daemon(ssgBinary, daemon)
	notes.dashboard(dashboard)
	notes.updater(updater)
	notes.wizard(wizard)

	env := probeDesktopEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "desktop",
			OK:       len(notes.findings) == 0,
			Findings: probeStrings(notes.findings),
			Hints:    probeStrings(notes.hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		SsgBinary: ssgBinary,
		Daemon:    daemon,
		Dashboard: dashboard,
		Updater:   updater,
		Wizard:    wizard,
		NextStep:  notes.nextStep,
	}
	probeEmit(env)
	return nil
}

type probeDesktopNotes struct {
	findings []string
	hints    []string
	nextStep *string
}

func (n *probeDesktopNotes) setNextStep(s string) {
	if n.nextStep == nil {
		n.nextStep = &s
	}
}

func (n *probeDesktopNotes) blocking(finding, hint string) {
	n.findings = append(n.findings, finding)
	n.hints = append(n.hints, hint)
	n.setNextStep(hint)
}

func (n *probeDesktopNotes) binary(b probeSsgBinaryInfo) {
	if b.Found {
		return
	}
	var hint string
	if runtime.GOOS == "windows" {
		hint = "Reinstall SigmaShake Desktop from https://sigmashake.com/desktop"
	} else {
		hint = "Install: download the CLI from https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh"
	}
	n.blocking("ssg binary not found in any expected location — desktop cannot start governance engine", hint)
}

func (n *probeDesktopNotes) bundledVsPath(b probeSsgBinaryInfo) {
	if !b.Found || b.PathBinary == nil {
		return
	}
	bundledVersion := "unknown"
	if b.Version != nil {
		bundledVersion = *b.Version
	}
	pathVersion := "unknown"
	if b.PathBinary.Version != nil {
		pathVersion = *b.PathBinary.Version
	}
	n.blocking("SigmaShake Desktop's bundled ssg ("+bundledVersion+" at "+*b.Path+
		") differs from the ssg on $PATH ("+pathVersion+" at "+b.PathBinary.Path+
		") — a terminal `ssg` command may run a different version than the Desktop app",
		"Update the PATH ssg to match (or reinstall SigmaShake Desktop) so both resolve to the same version")
}

func (n *probeDesktopNotes) daemon(b probeSsgBinaryInfo, d probeDesktopDaemonInfo) {
	if !b.Found || d.Alive {
		return
	}
	if d.Unclear != "" {
		n.blocking("Daemon not reachable and not shown to be the daemon of this user — "+d.Unclear,
			"Do not start a second daemon. Run: ssg daemon --status")
		return
	}
	if !d.SocketExists {
		n.hints = append(n.hints, "Daemon not running — eval uses inline mode (slower for desktop)")
		return
	}
	n.blocking("Stale daemon socket — the daemon is not running and left a stale pid/socket (it may be from an unclean stop or a reboot)",
		"Run: ssg daemon (or restart SigmaShake Desktop)")
}

func (n *probeDesktopNotes) dashboard(d probeDashboardInfo) {
	if d.Reachable {
		return
	}
	n.blocking("Dashboard not reachable on port 5599", "Run: ssg serve  (or open SigmaShake Desktop)")
	if strayFinding, ok := probeStrayDashboardFinding(d); ok {
		n.findings = append(n.findings, strayFinding)
	}
}

func (n *probeDesktopNotes) updater(u probeUpdaterInfo) {
	if u.Reachable {
		return
	}
	var hint string
	if u.Error != nil {
		hint = "Error: " + *u.Error
	} else {
		hint = "Check network connectivity or firewall rules"
	}
	n.blocking("Updater endpoint unreachable: "+probeUpdaterURL, hint)
}

func (n *probeDesktopNotes) wizard(w probeWizardInfo) {
	if w.Complete {
		return
	}
	if !w.Exists {
		n.hints = append(n.hints, "First-run wizard not completed — open SigmaShake Desktop to choose a profile")
		return
	}
	n.blocking("First-run wizard not finished — wizard.json exists but setupCompleted is not true",
		"Reopen SigmaShake Desktop and complete the first-run wizard")
}

type probeOnboardHostArtifactsInfo struct {
	Cwd      string   `json:"cwd"`
	Detected []string `json:"detected"`
}

type probeOnboardEnvelope struct {
	probeEnvelope
	Version   string                        `json:"version"`
	Daemon    probeDesktopDaemonInfo        `json:"daemon"`
	Dashboard probeDashboardInfo            `json:"dashboard"`
	Artifacts probeOnboardHostArtifactsInfo `json:"hostArtifacts"`
	NextStep  *string                       `json:"nextStep"`
}

func newProbeOnboardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "CLI onboarding verdict: version, daemon, dashboard, detected host artifacts",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runProbeOnboard()
		},
	}
	return cmd
}

func probeOnboardHostArtifacts() probeOnboardHostArtifactsInfo {
	root := config.ProjectRoot()
	var detected []string
	for _, p := range config.ConfigPaths() {
		if !probeFileExists(p) {
			continue
		}
		if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
			detected = append(detected, rel)
			continue
		}
		detected = append(detected, filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p))
	}
	return probeOnboardHostArtifactsInfo{Cwd: root, Detected: probeStrings(detected)}
}

func runProbeOnboard() error {
	t0 := time.Now()

	pid := readDaemonPID()
	var pidPtr *int
	alive := false
	if pid > 0 {
		p := pid
		pidPtr = &p
		alive = procAlive(pid)
	}
	resolvedSocket := config.ResolveDaemonSocket()
	daemon := probeDesktopDaemonInfo{
		PID:          pidPtr,
		Alive:        alive || config.SocketIsLive(resolvedSocket),
		SocketExists: probeFileExists(resolvedSocket),
		Namespace:    config.WorkspaceHash(),
	}
	probeMarkUnclear(&daemon, resolvedSocket)
	dashboard := probeDesktopDashboard()
	artifacts := probeOnboardHostArtifacts()

	var findings []string
	var hints []string
	var nextStep *string
	setNextStep := func(s string) {
		hints = append(hints, s)
		if nextStep == nil {
			nextStep = &s
		}
	}

	if !daemon.Alive {
		if daemon.Unclear != "" {
			findings = append(findings, "eval daemon not reachable and not shown to be the daemon of this user — "+daemon.Unclear)
			setNextStep("ssg daemon --status")
		} else if daemon.SocketExists {
			findings = append(findings, "stale daemon socket — the daemon is not running and left a stale socket (it may be from an unclean stop or a reboot)")
			setNextStep("ssg daemon --stop && ssg daemon")
		} else {
			findings = append(findings, "eval daemon not running")
			setNextStep("ssg daemon")
		}
	}
	if !dashboard.Reachable {
		findings = append(findings, "dashboard not reachable on port 5599")
		setNextStep("ssg serve")
		if strayFinding, ok := probeStrayDashboardFinding(dashboard); ok {
			findings = append(findings, strayFinding)
		}
	}

	env := probeOnboardEnvelope{
		probeEnvelope: probeEnvelope{
			Probe:    "onboard",
			OK:       len(findings) == 0,
			Findings: probeStrings(findings),
			Hints:    probeStrings(hints),
			MS:       time.Since(t0).Milliseconds(),
		},
		Version:   Version,
		Daemon:    daemon,
		Dashboard: dashboard,
		Artifacts: artifacts,
		NextStep:  nextStep,
	}
	probeEmit(env)
	return nil
}

var probeDarwinAppsRootOverride string

func probeDarwinAppsRoot() string {
	if probeDarwinAppsRootOverride != "" {
		return probeDarwinAppsRootOverride
	}
	return "/Applications"
}

func probeSetDarwinAppsRootForTest(dir string) (restore func()) {
	prev := probeDarwinAppsRootOverride
	probeDarwinAppsRootOverride = dir
	return func() { probeDarwinAppsRootOverride = prev }
}

func probeFindSsgBinary() probeSsgBinaryInfo {
	return probeFindSsgBinaryForGOOS(runtime.GOOS)
}

func probeFindSsgBinaryForGOOS(goos string) probeSsgBinaryInfo {
	exe := "ssg"
	if goos == "windows" {
		exe = "ssg.exe"
	}

	candidates, pathCandidates := probeSsgCandidates(goos, exe)

	winner := ""
	for _, candidate := range candidates {
		if p, ok := probeStatBinaryFile(candidate); ok {
			winner = p
			break
		}
	}
	if winner == "" {
		return probeSsgBinaryInfo{Found: false, Path: nil, Version: nil}
	}

	version := probeSsgVersion(winner)
	var vptr *string
	if version != "" {
		vptr = &version
	}
	w := winner
	info := probeSsgBinaryInfo{Found: true, Path: &w, Version: vptr}

	if goos == "darwin" {
		info.PathBinary = probeSsgPathBinaryRef(pathCandidates, winner)
	}

	return info
}

func probeStatBinaryFile(candidate string) (string, bool) {
	fi, err := os.Stat(candidate)
	if err != nil || fi.IsDir() {
		return "", false
	}
	return candidate, true
}

func probeSsgCandidates(goos, exe string) (candidates, pathCandidates []string) {
	if execPath, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(execPath), exe))
	}

	candidates = append(candidates, probeSsgDesktopDirs(goos, exe, config.Home())...)

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir != "" {
			pathCandidates = append(pathCandidates, filepath.Join(dir, exe))
		}
	}
	candidates = append(candidates, pathCandidates...)

	cwd, _ := os.Getwd()
	candidates = append(candidates,
		filepath.Join(cwd, "..", "sigmashake-gov", "dist", exe),
		filepath.Join(cwd, "..", "sigmashake-gov", exe),
	)
	return candidates, pathCandidates
}

func probeSsgDesktopDirs(goos, exe, home string) []string {
	switch goos {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return []string{
				filepath.Join(local, "SigmaShake Desktop", exe),
				filepath.Join(local, "sigmashake-desktop", exe),
			}
		}
		return nil
	case "darwin":
		return []string{
			filepath.Join(probeDarwinAppsRoot(), "SigmaShake Desktop.app", "Contents", "Resources", "binaries", "ssg"),
			filepath.Join(home, "Applications", "SigmaShake Desktop.app", "Contents", "Resources", "binaries", "ssg"),
		}
	default:
		return []string{
			"/usr/lib/SigmaShake Desktop/ssg",
			filepath.Join(home, ".local/share/SigmaShake Desktop/ssg"),
			"/usr/lib/sigmashake-desktop/ssg",
			filepath.Join(home, ".local/share/sigmashake-desktop/ssg"),
		}
	}
}

func probeSsgPathBinaryRef(pathCandidates []string, winner string) *probeSsgBinaryRef {
	for _, candidate := range pathCandidates {
		p, ok := probeStatBinaryFile(candidate)
		if !ok {
			continue
		}
		if p == winner {
			return nil
		}
		pv := probeSsgVersion(p)
		ref := probeSsgBinaryRef{Path: p}
		if pv != "" {
			ref.Version = &pv
		}
		return &ref
	}
	return nil
}

var probeSsgVerPrefixRe = lazyRe(`(?i)^ssg\s*v?`)

func probeSsgVersion(candidate string) string {
	out, code := probeCmdOutput(candidate, "--version")
	if code != 0 {
		return ""
	}
	v := strings.TrimSpace(out)
	v = probeSsgVerPrefixRe().ReplaceAllString(v, "")
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func probeDesktopHomeNamespace() string {
	sum := sha256.Sum256([]byte(config.Home()))
	return hex.EncodeToString(sum[:])[:12]
}

func probeDesktopNamespacedPIDPath(ns string) string {
	return config.Path("run", ns, "evald.pid")
}

func probeDesktopNamespacedSocketPath(ns string) string {
	return config.DaemonSocketPathForNS(ns)
}

func probeDesktopDaemon() probeDesktopDaemonInfo {
	homeNS := probeDesktopHomeNamespace()
	if pid := readDaemonPIDAt(probeDesktopNamespacedPIDPath(homeNS)); pid > 0 {
		p := pid
		sockPath := probeDesktopNamespacedSocketPath(homeNS)
		info := probeDesktopDaemonInfo{
			PID:          &p,
			Alive:        procAlive(pid) || config.SocketIsLive(sockPath),
			SocketExists: probeFileExists(sockPath),
			Namespace:    homeNS,
		}
		if !info.Alive {
			probeAdoptResolvedDaemon(&info)
		}
		probeMarkUnclear(&info, sockPath)
		probeMarkUnclear(&info, config.ResolveDaemonSocket())
		return info
	}

	pid := readDaemonPID()
	var pidPtr *int
	alive := false
	if pid > 0 {
		p := pid
		pidPtr = &p
		alive = procAlive(pid)
	}
	resolvedSocket := config.ResolveDaemonSocket()
	info := probeDesktopDaemonInfo{
		PID:          pidPtr,
		Alive:        alive || config.SocketIsLive(resolvedSocket),
		SocketExists: probeFileExists(resolvedSocket),
		Namespace:    config.WorkspaceHash(),
	}
	probeMarkUnclear(&info, resolvedSocket)
	return info
}

func probeMarkUnclear(info *probeDesktopDaemonInfo, sock string) {
	if info.Alive || info.Unclear != "" {
		return
	}
	if st, why := config.ProbeSocket(sock); st == config.SocketUnclear {
		info.Unclear = sock + ": " + why
	}
}

func probeResolvedLiveDaemon() (ns string, pid int, ok bool) {
	sock := config.ResolveDaemonSocket()
	if !config.SocketIsLive(sock) {
		return "", 0, false
	}
	real, err := filepath.EvalSymlinks(sock)
	if err != nil {
		return "", 0, true
	}
	dir := filepath.Dir(real)
	return filepath.Base(dir), readDaemonPIDAt(filepath.Join(dir, "evald.pid")), true
}

func probeAdoptResolvedDaemon(info *probeDesktopDaemonInfo) {
	ns, pid, ok := probeResolvedLiveDaemon()
	if !ok {
		return
	}
	info.Alive, info.SocketExists, info.PID = true, true, nil
	if ns != "" {
		info.Namespace = ns
	}
	if pid > 0 {
		info.PID = &pid
	}
}

var probeDesktopDashboardPort = serveDefaultPort

var probeDesktopDashboardTimeout = 1500 * time.Millisecond

const probeDesktopDashboardMaxBody = 64 << 10

func probeLoopbackHealth(port int) (string, bool) {
	client := &http.Client{
		Timeout: probeDesktopDashboardTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, probeDesktopDashboardMaxBody))
	if err != nil {
		return "", false
	}
	return string(body), true
}

func probeDesktopDashboard() probeDashboardInfo {
	defPort := probeDesktopDashboardPort
	if _, ok := probeLoopbackHealth(defPort); ok {
		return probeDashboardInfo{Port: &defPort, Reachable: true}
	}
	for _, port := range probeDashboardStrayPortRange {
		body, ok := probeLoopbackHealth(port)
		if !ok {
			continue
		}
		p := port
		info := probeDashboardInfo{Port: &defPort, Reachable: false, StrayPort: &p}
		var parsed struct {
			PID     int    `json:"pid"`
			Version string `json:"version"`
		}
		if json.Unmarshal([]byte(body), &parsed) == nil {
			if parsed.PID > 0 {
				info.StrayPID = &parsed.PID
			}
			if parsed.Version != "" {
				info.StrayVersion = &parsed.Version
			}
		}
		return info
	}
	return probeDashboardInfo{Port: &defPort, Reachable: false}
}

func probeStrayDashboardFinding(d probeDashboardInfo) (string, bool) {
	if d.StrayPort == nil {
		return "", false
	}
	pidStr := "unknown"
	if d.StrayPID != nil {
		pidStr = strconv.Itoa(*d.StrayPID)
	}
	verStr := "unknown"
	if d.StrayVersion != nil {
		verStr = *d.StrayVersion
	}
	return fmt.Sprintf(
		"stray dashboard on :%d (pid %s, version %s) — non-canonical; supervisor must recycle onto %d",
		*d.StrayPort, pidStr, verStr, serveDefaultPort), true
}

func probeSetCDNHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "sigmashake-ssg-probe/"+Version)
	req.Header.Set("X-Sigmashake-Probe", "1")
}

func probeCheckUpdater() probeUpdaterInfo {
	if probeUpdaterURL == "" {
		e := fmt.Sprintf("no updater feed for GOOS=%s", runtime.GOOS)
		return probeUpdaterInfo{Reachable: false, LatestVersion: nil, Error: &e}
	}
	return probeCheckUpdaterURL(probeUpdaterURL)
}

func probeCheckUpdaterURL(url string) probeUpdaterInfo {
	if url == "" {
		e := fmt.Sprintf("no updater feed for GOOS=%s", runtime.GOOS)
		return probeUpdaterInfo{Reachable: false, LatestVersion: nil, Error: &e}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		e := err.Error()
		return probeUpdaterInfo{Reachable: false, LatestVersion: nil, Error: probeTruncate(&e, 100)}
	}
	probeSetCDNHeaders(req)
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		e := err.Error()
		return probeUpdaterInfo{Reachable: false, LatestVersion: nil, Error: probeTruncate(&e, 100)}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		e := fmt.Sprintf("HTTP %d", res.StatusCode)
		return probeUpdaterInfo{Reachable: false, LatestVersion: nil, Error: &e}
	}
	body, _ := io.ReadAll(res.Body)
	var parsed struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(body, &parsed)
	return probeUpdaterInfo{Reachable: true, LatestVersion: probeNilStr(parsed.Version), Error: nil}
}

func probeTruncate(s *string, n int) *string {
	if s == nil {
		return nil
	}
	v := *s
	if len(v) > n {
		v = v[:n]
	}
	return &v
}

func probeCheckWizard() probeWizardInfo {
	wizardPath := filepath.Join(config.Home(), ".sigmashake", "wizard.json")
	if !probeFileExists(wizardPath) {
		return probeWizardInfo{Exists: false, Complete: false, Profile: nil, SetupCompleted: false}
	}
	data, err := os.ReadFile(wizardPath)
	if err != nil {
		return probeWizardInfo{Exists: true, Complete: false, Profile: nil, SetupCompleted: false}
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return probeWizardInfo{Exists: true, Complete: false, Profile: nil, SetupCompleted: false}
	}
	var profile *string
	if p, ok := raw["profile"].(string); ok {
		profile = probeNilStr(p)
	}
	setupCompleted := false
	if v, ok := raw["setupCompleted"].(bool); ok {
		setupCompleted = v
	}
	return probeWizardInfo{
		Exists:         true,
		Complete:       setupCompleted,
		Profile:        profile,
		SetupCompleted: setupCompleted,
	}
}

func probeFileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

const (
	probeCmdOutputTimeout   = 2 * time.Second
	probeCmdOutputWaitDelay = 200 * time.Millisecond
)

func probeCmdOutput(name string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), probeCmdOutputTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = probeCmdOutputWaitDelay
	winhide.Hide(cmd)
	var buf strings.Builder
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
			return buf.String(), -1
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return buf.String(), ee.ExitCode()
		}
		return "", -1
	}
	return buf.String(), 0
}
