package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
	"github.com/sigmashakeinc/ssg-go/internal/agentkit"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

var initAgentSafetyBaselineRules = sync.OnceValue(func() string {
	_, content, _ := server.StarterPresetContent("agent-safety-baseline")
	return content
})

func initTok(parts ...string) string { return strings.Join(parts, "") }

var (
	tDestRF    = initTok("r", "m", " -", "rf")
	tDestR     = initTok("r", "m", " -", "r")
	tForce     = initTok("git ", "push ", "-", "-force")
	tForceF    = initTok("git ", "push ", "-", "f")
	tResetHard = initTok("git ", "reset ", "-", "-hard")
	tCleanF    = initTok("git ", "clean ", "-", "f")
	tDropTbl   = initTok("dr", "op ", "ta", "ble")
	tRdS       = initTok("r", "d", " /s")
	tRmdirS    = initTok("rm", "dir", " /s")
	tDelS      = initTok("d", "el", " /s")
	tRemItemR  = initTok("Remove-Item", " -", "Recurse")
	tRedirect  = initTok(">", " *")
	tRmWord    = initTok("r", "m")
)

const initCleanupDir = `(?:\./)?(?:node_modules|dist|build|\.cache|coverage|target|out|\.next|__pycache__)/?`

const initCleanupMaxArgs = 5

var initRmCleanupGuard = func() string {
	var b strings.Builder
	for n := 1; n <= initCleanupMaxArgs; n++ {
		args := strings.TrimSuffix(strings.Repeat(initCleanupDir+" ", n), " ")
		b.WriteString("  AND command NOT REGEX \"^" + tDestRF + " " + args + "$\"\n")
	}
	return b.String()
}()

var initStarterSecurityRules = "rule no-destructive-ops {\n" +
	"  enabled true\n" +
	"  priority 100\n" +
	"  severity error\n" +
	"  CATEGORY destructive-ops\n" +
	"  TAGS attack.t1485, attack.ta0040\n" +
	"  DENY execution\n" +
	"  IF command CONTAINS \"" + tDestRF + "\"\n" +
	initRmCleanupGuard +
	"  OR command CONTAINS \"" + tForce + "\"\n" +
	"  OR command CONTAINS \"" + tRdS + "\"\n" +
	"  OR command CONTAINS \"" + tRmdirS + "\"\n" +
	"  OR command CONTAINS \"" + tDelS + "\"\n" +
	"  OR command CONTAINS \"" + tRemItemR + "\"\n" +
	"  MESSAGE \"Destructive command blocked.\"\n" +
	"}\n" +
	"\n" + "rule no-secrets {\n" +
	"  priority 95\n" +
	"  severity error\n" +
	"  CATEGORY credential-access\n" +
	"  TAGS attack.t1552, cwe-200\n" +
	"  DENY read\n" +
	"  IF path ENDS_WITH \"/.env\"\n" +
	"  OR path EQUALS \".env\"\n" +
	"  OR path REGEX \"/\\.env\\.(local|production|prod|staging|stage|development|dev|test|secret|secrets)$\"\n" +
	"  OR path CONTAINS \"/.aws/credentials\"\n" +
	"  OR path ENDS_WITH \"/credentials\"\n" +
	"  MESSAGE \"Secret file access blocked. (Template files like .env.example / .env.sample / .env.template are allowed — they hold no secrets.)\"\n" +
	"}\n"

var initMinimalRules = "rule no-destructive-ops {\n" +
	"  enabled true\n" +
	"  priority 100\n" +
	"  severity error\n" +
	"  DENY execution\n" +
	"  IF command CONTAINS \"" + tDestRF + "\"\n" +
	initRmCleanupGuard +
	"  MESSAGE \"Destructive command blocked.\"\n" +
	"}\n"

var initStrictRules = "rule no-destructive-ops {\n" +
	"  enabled true\n" +
	"  priority 100\n" +
	"  severity error\n" +
	"  DENY execution\n" +
	"  IF command CONTAINS \"" + tDestRF + "\"\n" +
	initRmCleanupGuard +
	"  OR command CONTAINS \"" + tForce + "\"\n" +
	"  OR command CONTAINS \"" + tDropTbl + "\"\n" +
	"  MESSAGE \"Destructive command blocked.\"\n" +
	"}\n" +
	"\n" +
	"rule no-secrets {\n" +
	"  enabled true\n" +
	"  priority 95\n" +
	"  severity error\n" +
	"  DENY read\n" +
	"  IF path CONTAINS \".env\"\n" +
	"  OR path CONTAINS \"credentials\"\n" +
	"  MESSAGE \"Secret file access blocked.\"\n" +
	"}\n" +
	"\n" +
	"rule require-approval-deploy {\n" +
	"  enabled true\n" +
	"  priority 90\n" +
	"  severity error\n" +
	"  CATEGORY supply-chain\n" +
	"  TAGS attack.ta0042\n" +
	"  ASK execution\n" +
	"  IF command CONTAINS \"deploy\"\n" +
	"  MESSAGE \"Deployment detected.\"\n" +
	"  PROMPT \"Allow deployment?\"\n" +
	"}\n"

const initConfigToml = `[project]
name = "my-project"

[api]
url = ""

[dashboard]
port = 5599
bind = "127.0.0.1"

[eval]
ask_timeout_ms = 60000
verbose = false

[hook]
ask_fallback = "deny"

[guardrails]
level = "balanced"

[agents]
claude = false

[terminal]
`

const initSelfProtectionFilename = "self-preservation.rules"

var initSelfProtectionRulesDSL = "rule ssg_self_preservation_cli {\n" +
	"  enabled true\n" +
	"  priority 96\n" +
	"  severity error\n" +
	"  CATEGORY destructive-ops\n" +
	"  TAGS self-preservation, attack.t1562, attack.ta0005\n" +
	"  DENY execution\n" +
	"  IF command CONTAINS \"ssg uninstall\"\n" +
	"  OR command REGEX \"(npm|pnpm|yarn|bun|brew) +(uninstall|remove|" + tRmWord + "|unlink) +.*sigmashake\"\n" +
	"  OR command REGEX \"(npm|pnpm|yarn|bun) +(uninstall|remove|" + tRmWord + "|un) +.*@sigmashake/ssg\"\n" +
	"  MESSAGE \"BLOCKED: removing the SigmaShake (ssg) CLI disables governance on this machine. Self-protection is ON. A human can uninstall from a real terminal; to let the agent do it, turn self-protection off (dashboard shield button) or run 'ssg rule disable ssg_self_preservation_cli'.\"\n" +
	"}\n" +
	"\n" +
	"rule ssg_self_preservation_state {\n" +
	"  enabled true\n" +
	"  priority 96\n" +
	"  severity error\n" +
	"  CATEGORY destructive-ops\n" +
	"  TAGS self-preservation, attack.t1485, attack.ta0040\n" +
	"  DENY execution\n" +
	"  IF command REGEX \"(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\\\t$]+[^;&|<>'\\\"\\\\\\\\$`\\\\(\\\\n]*([<>'\\\"\\\\\\\\$`\\\\(][\\\\s\\\\S]*)?[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\\\t$]+[^;&|<>'\\\"\\\\\\\\$`\\\\(\\\\n]*([<>'\\\"\\\\\\\\$`\\\\(][\\\\s\\\\S]*)?([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)\"\n" +
	"  OR command CONTAINS \"&>\" AND command REGEX \"(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\\\t$]+[\\\\s\\\\S]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]\"\n" +
	"  OR command CONTAINS \"&>\" AND command REGEX \"(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\\\t$]+[\\\\s\\\\S]*([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])find[ \\\\t]+[^;&|<>'\\\"\\\\\\\\$`\\\\(\\\\n]*([<>'\\\"\\\\\\\\$`\\\\(][\\\\s\\\\S]*)?([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$))[^;&|<>'\\\"\\\\\\\\$`\\\\(\\\\n]*([<>'\\\"\\\\\\\\$`\\\\(][\\\\s\\\\S]*)?(-delete|-(exec|ok)(dir)?[ \\\\t]([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)['\\\"]?[ \\\\t])\"\n" +
	"  OR command REGEX \"([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][^;&]*|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./|-][^;&]*)?)[|][ \\\\t]*xargs([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)([^a-zA-Z0-9_.-]|$)\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])(cd|pushd)[ \\\\t]+[^;&|]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][/.'\\\"]*(rules)?[/.'\\\"]*[ \\\\t]*([0-9]*[<>][^;|\\\\n]*)?[;&|\\\\n]([\\\\s\\\\S]*[^a-zA-Z])?([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\\\t$]\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])([rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE])[ \\\\t]+[^&|\\\\n]*([\\\\\\\\]|;[ \\\\t]*[\\\"]?[^ \\\\t;&|\\\\n\\\"]*)([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])([dD][eE][lL][ \\\\t]|[eE][rR][aA][sS][eE][ \\\\t]|[rR][mM][dD][iI][rR][ \\\\t]+([^&|\\\\n]*[ \\\\t,;=])?(/[qQ])?/[sS][ \\\\t,;=/])[^&|\\\\n]*([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])\"\n" +
	"  MESSAGE \"BLOCKED: deleting the ssg binary or the ~/.sigmashake state dir disables governance and destroys keys and the audit log. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional.\"\n" +
	"}\n" +
	"\n" +
	"rule ssg_self_preservation_desktop {\n" +
	"  enabled true\n" +
	"  priority 96\n" +
	"  severity error\n" +
	"  CATEGORY destructive-ops\n" +
	"  TAGS self-preservation, attack.t1562\n" +
	"  DENY execution\n" +
	"  IF command REGEX \"(brew +(uninstall|remove)|apt(-get)? +(remove|purge)|dpkg +-r|flatpak +uninstall) +.*sigmashake\"\n" +
	"  OR command REGEX \"(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM]) +.*[sS]igma[sS]hake.*[.]([aA]pp|AppImage|[eE][xX][eE])\"\n" +
	"  MESSAGE \"BLOCKED: removing the SigmaShake Desktop app takes the governance UI and supervisor offline. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional.\"\n" +
	"}\n"

const (
	initDefaultConfigPath = ".sigmashake/config.toml"
	initDefaultRulesDir   = ".sigmashake/rules"
	initDefaultPresetsDir = ".sigmashake/presets"
)

const initAutopilotGitignoreEntry = ".sigmashake/rules/autopilot.rules"

type initWizardData struct {
	Profile        *string `json:"profile,omitempty"`
	AuthCompleted  *bool   `json:"authCompleted,omitempty"`
	SetupCompleted bool    `json:"setupCompleted,omitempty"`
	DataHome       string  `json:"dataHome,omitempty"`
}

func initWizardRead() initWizardData {
	data, err := os.ReadFile(config.WizardPath())
	if err != nil {
		return initWizardData{}
	}
	var d initWizardData
	if err := json.Unmarshal(data, &d); err != nil {
		return initWizardData{}
	}
	return d
}

func initWizardWrite(d initWizardData) error {
	path := config.WizardPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, string(b)+"\n")
}

func initTermsGate(f *initFlags) error {
	existing := initWizardRead()
	if f.home != "" {
		existing.DataHome = f.home
	} else if existing.DataHome == "" {
		existing.DataHome = config.Dir()
	}
	if err := initWizardWrite(existing); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not persist the data home to wizard.json: %v\n", err)
	}
	return nil
}

func initStdinIsTTY() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func initPrepareHomeFlag(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("--home: cannot resolve %q: %w", dir, err)
	}
	if err := os.Setenv("SIGMASHAKE_HOME", abs); err != nil {
		return "", fmt.Errorf("--home: cannot set SIGMASHAKE_HOME: %w", err)
	}
	return abs, nil
}

func initPersistHomeFlag(abs string) error {
	if abs == "" {
		return nil
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return fmt.Errorf("--home: cannot create %q: %w", abs, err)
	}
	existing := initWizardRead()
	existing.DataHome = abs
	_ = initWizardWrite(existing)
	return nil
}

var initClaudeCodePermissions = struct {
	DefaultMode string
	Allow       []string
	Deny        []string
}{
	DefaultMode: "default",
	Allow: []string{
		"Bash(*)", "Read", "Write", "Edit", "MultiEdit", "Glob", "Grep",
		"Agent", "WebFetch", "WebSearch", "TodoWrite", "TodoRead",
		"AskUserQuestion", "ToolSearch",
	},
	Deny: []string{
		"Bash(" + tDestRF + " *)", "Bash(" + tDestR + " *)", "Bash(" + initTok("rm", "dir") + " *)",
		"Bash(dd *)", "Bash(mkfs *)", "Bash(mkfs.*)", "Bash(history -c)",
		"Bash(" + tRedirect + ")", "Bash(" + tForce + "*)", "Bash(" + tForceF + "*)",
		"Bash(" + tResetHard + "*)", "Bash(" + tCleanF + "*)",
		"Read(.env)", "Read(.env.*)", "Read(*/secrets/*)",
		"Bash(crontab *)", "Bash(crontab)", "Bash(*cron*)",
	},
}

type initClaudeHookEvent struct {
	EventKey string
	Event    string
}

var initClaudeHookEvents = []initClaudeHookEvent{
	{"PreToolUse", "eval"},
	{"PostToolUse", "post-eval"},
	{"UserPromptSubmit", "health"},
	{"SessionStart", "session-start"},
	{"PreCompact", "pre-compact"},
	{"SessionEnd", "session-end"},
	{"Stop", "stop"},
	{"SubagentStop", "subagent-stop"},
}

var initClaudeFailureHookEvent = initClaudeHookEvent{"PostToolUseFailure", "post-eval"}

const initFailureHookMinClaude = "2.1.119"

const initClaudeVersionTimeout = 3 * time.Second

var initClaudeVersionRe = lazyRe(`^v?(\d+\.\d+\.\d+)`)

var initClaudeVersionProbe = initProbeClaudeVersion

func initClaudeVersionOf(text string) string {
	m := initClaudeVersionRe().FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return ""
	}
	return m[1]
}

func initProbeClaudeVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), initClaudeVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "--version")
	winhide.Hide(cmd)
	if out, err := cmd.Output(); err == nil {
		if v := initClaudeVersionOf(string(out)); v != "" {
			return v
		}
	}
	return initClaudeVersionOf(os.Getenv("CLAUDE_CODE_VERSION"))
}

func initHookEventHasMatcher(eventKey string) bool {
	return eventKey == "PreToolUse" || eventKey == "PostToolUse" ||
		eventKey == initClaudeFailureHookEvent.EventKey
}

func initHookEventFixesMatcher(eventKey string) bool {
	return eventKey == "PreToolUse" || eventKey == "PostToolUse"
}

func initClaudeHookEventsWithFailure() []initClaudeHookEvent {
	out := make([]initClaudeHookEvent, 0, len(initClaudeHookEvents)+1)
	out = append(out, initClaudeHookEvents...)
	return append(out, initClaudeFailureHookEvent)
}

func initWithFailureToggle(enabled map[string]bool) map[string]bool {
	if enabled == nil {
		return nil
	}
	out := make(map[string]bool, len(enabled)+1)
	for k, v := range enabled {
		out[k] = v
	}
	out[initClaudeFailureHookEvent.EventKey] = enabled["PostToolUse"]
	return out
}

func initClaudeSettingsEvents(enabled map[string]bool) []initClaudeHookEvent {
	if enabled != nil && !enabled[initClaudeFailureHookEvent.EventKey] {
		return initClaudeHookEvents
	}
	v := initClaudeVersionProbe()
	if v != "" && pluginsSemverGTE(v, initFailureHookMinClaude) {
		return initClaudeHookEventsWithFailure()
	}
	fmt.Fprintf(os.Stderr, "[ssg] Claude Code version is unknown or older than %s: the PostToolUseFailure hook is not added. A failed test command shows as unknown.\n", initFailureHookMinClaude)
	return initClaudeHookEvents
}

type initPlanFileOp struct {
	Path          string        `json:"path"`
	Kind          string        `json:"kind"`
	Summary       string        `json:"summary"`
	Detail        string        `json:"detail"`
	Revert        string        `json:"revert"`
	ContentSample string        `json:"contentSample,omitempty"`
	PredictedDiff *initFileDiff `json:"predictedDiff,omitempty"`
}

type initFileDiff struct{}

type initPlanTouchedPath struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Existed bool   `json:"existed"`
}

type initPlanAdapterOp struct {
	Name         string                `json:"name"`
	Summary      string                `json:"summary"`
	Touches      []string              `json:"touches"`
	Revert       string                `json:"revert"`
	TouchedPaths []initPlanTouchedPath `json:"touchedPaths,omitempty"`
}

type initPlanSmartDetection struct {
	Enabled  bool     `json:"enabled"`
	Rulesets []string `json:"rulesets"`
	Summary  string   `json:"summary"`
}

type initPlanAutostart struct {
	Enabled  bool   `json:"enabled"`
	Platform string `json:"platform"`
	Revert   string `json:"revert"`
}

type initPlanDoc struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type initPlan struct {
	Cwd                string                 `json:"cwd"`
	Files              []initPlanFileOp       `json:"files"`
	Adapters           []initPlanAdapterOp    `json:"adapters"`
	SmartDetection     initPlanSmartDetection `json:"smartDetection"`
	Autostart          initPlanAutostart      `json:"autostart"`
	Docs               []initPlanDoc          `json:"docs"`
	Devkit             initPlanDevkit         `json:"devkit"`
	RollbackCommand    string                 `json:"rollbackCommand"`
	resolvedAdapters   *initResolvedAdapterSet
	codexPreflightDone bool
}

type initFlags struct {
	client           string
	profile          string
	hooks            string
	mcpTools         string
	home             string
	aiGoal           string
	global           bool
	smart            bool
	dryRun           bool
	jsonOut          bool
	yes              bool
	projectOnly      bool
	noRules          bool
	noSelfProtect    bool
	noSmart          bool
	noAutostart      bool
	noDevkit         bool
	noAgentkit       bool
	resetDB          bool
	force            bool
	hooksExplicit    bool
	mcpToolsExplicit bool
	list             bool
	acceptTerms      bool
	ai               bool
}

const initAINoGoal = " "

func newInitCmd() *cobra.Command {
	f := &initFlags{}
	cmd := &cobra.Command{
		Use:   "init [path]",
		Short: "Initialize ssg for AI clients — scaffold .sigmashake/ and wire hooks",
		Long: "Initialize ssg for all AI clients (Claude Code, Antigravity, ChatGPT (Codex),\n" +
			"GitHub Copilot, Cursor, Grok Build, Replit, OpenCode). Creates the .sigmashake/ scaffold, wires the\n" +
			"governance hook into Claude Code settings (globally by default), and emits an\n" +
			"InitPlan preview before writing.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f.hooksExplicit = cmd.Flags().Changed("hooks")
			f.mcpToolsExplicit = cmd.Flags().Changed("mcp-tools")
			f.ai = cmd.Flags().Changed("ai")
			f.aiGoal = strings.TrimSpace(f.aiGoal)
			return runInit(args, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.aiGoal, "ai", "", "After the seed, run `ssg configure`: the SigmaShake service proposes rules and config (optional goal: --ai=<goal>)")
	fl.Lookup("ai").NoOptDefVal = initAINoGoal
	fl.StringVar(&f.client, "client", "", "Install a single adapter only ('all' = every adapter)")
	fl.StringVar(&f.profile, "profile", "", "Starting posture: 'observe' (watch, log-only — nothing blocked) or 'guarded' (default enforcement)")
	fl.BoolVar(&f.global, "global", false, "Write permissions + hooks to ~/.claude/settings.json (no scaffold)")
	fl.BoolVar(&f.smart, "smart", false, "Detect project stack and auto-install Hub rulesets (standalone)")
	fl.BoolVar(&f.dryRun, "dry-run", false, "Show the plan without writing")
	fl.BoolVar(&f.jsonOut, "json", false, "Emit the InitPlan as JSON (used by the desktop wizard)")
	fl.BoolVarP(&f.yes, "yes", "y", false, "Skip confirmation")
	fl.BoolVar(&f.projectOnly, "project-only", false, "Scope the hook to the current directory instead of global")
	fl.BoolVar(&f.noRules, "no-rules", false, "Scaffold with zero active rules")
	fl.BoolVar(&f.noSelfProtect, "no-self-protection", false, "Skip the self-preservation.rules safety floor")
	fl.BoolVar(&f.list, "list", false, "List available adapters and exit (read-only; no scaffold writes)")
	fl.BoolVar(&f.noSmart, "no-smart", false, "Skip smart Hub detection")
	fl.BoolVar(&f.noAutostart, "no-autostart", false, "Skip OS autostart registration")
	fl.BoolVar(&f.noDevkit, "no-devkit", false, "Skip the devkit install (the developer tools for AI agents)")
	fl.BoolVar(&f.noAgentkit, "no-agentkit", false, "Skip the agent starter pack (CLAUDE.md, /mono skill, project memory index)")
	fl.BoolVar(&f.resetDB, "reset-db", false, "Delete the rules DB (+ WAL/SHM sidecars) before scaffolding")
	fl.BoolVar(&f.force, "force", false, "Overwrite existing starter files to reset them to starters (backs up first); alias: --overwrite")
	fl.BoolVar(&f.force, "overwrite", false, "Alias for --force")
	fl.StringVar(&f.hooks, "hooks", "", "Comma-separated hook IDs to enable ('none' = all off)")
	fl.StringVar(&f.mcpTools, "mcp-tools", "", "Comma-separated MCP tool groups")
	fl.BoolVar(&f.acceptTerms, "accept-terms", false, "Accepted for compatibility. It does nothing: ssg is open source (Apache-2.0) and free, and init asks for no acceptance")
	fl.StringVar(&f.home, "home", "", "Portable data-home directory (default ~/.sigmashake). Sets SIGMASHAKE_HOME for this run and persists dataHome in wizard.json")
	fl.StringVar(&f.home, "data-dir", "", "Alias for --home")
	return cmd
}

func initApplyProfileMode(profile string) error {
	var mode string
	switch profile {
	case "observe":
		mode = "audit"
	case "guarded":
		mode = "on"
	default:
		return nil
	}
	return modeWriteState(modeStateFile{
		Mode:   mode,
		SetAt:  time.Now().UnixMilli(),
		SetBy:  "cli",
		Reason: "ssg init --profile=" + profile,
	})
}

func initCheckProfileAndPosture(f *initFlags) error {
	if err := initValidateProfile(f.profile); err != nil {
		return err
	}
	what := initPostureLowering(f, initInstallExists())
	if what == "" {
		return nil
	}
	return requireHumanForLowering(f.jsonOut, "lower the SSG install posture ("+what+")")
}

func runInit(positional []string, f *initFlags) error {
	preparedHome, preflightAdapters, skipTermsGate, err := initRunPrepare(f)
	if err != nil {
		return err
	}

	if err := initRunGate(f, preparedHome, skipTermsGate); err != nil {
		return err
	}

	if done, modeErr := initRunReadOnlyModes(f); done {
		return modeErr
	}

	plan, err := initRunBuildPlan(f, preflightAdapters)
	if err != nil {
		return err
	}

	if done, outErr := initRunOutputPlan(f, plan); done {
		return outErr
	}

	if err := devkitInitAfter(f, initScaffold(positional, f, plan)); err != nil {
		return err
	}
	if f.ai {
		return runConfigure(configureOptions{goal: f.aiGoal, yes: f.yes}, os.Stdout)
	}
	return nil
}

func initRunPrepare(f *initFlags) (preparedHome string, preflightAdapters *initResolvedAdapterSet, skipTermsGate bool, err error) {
	if f.home == "" {
		f.home = os.Getenv("SIGMASHAKE_HOME")
	}
	preparedHome, err = initPrepareHomeFlag(f.home)
	if err != nil {
		return "", nil, false, fmt.Errorf("init: %w", err)
	}

	if err := initCheckProfileAndPosture(f); err != nil {
		return "", nil, false, err
	}

	skipTermsGate = initSkipsTermsGate(f)
	if !skipTermsGate {
		preflightAdapters, err = initPreflightScaffoldAdapters(f)
		if err != nil {
			return "", nil, false, err
		}
	}
	return preparedHome, preflightAdapters, skipTermsGate, nil
}

func initValidateProfile(profile string) error {
	if profile != "" && profile != "observe" && profile != "guarded" {
		return fmt.Errorf("init: unknown --profile '%s'. Use 'observe' (watch, log-only — nothing blocked) or 'guarded' (default enforcement).", profile)
	}
	return nil
}

func initSkipsTermsGate(f *initFlags) bool {
	return f.jsonOut || f.dryRun || f.smart || f.global || f.list
}

func initPreflightScaffoldAdapters(f *initFlags) (*initResolvedAdapterSet, error) {
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		return nil, fmt.Errorf("init: %w", cwdErr)
	}
	resolved, resolveErr := initResolveScaffoldAdapters(strings.TrimSpace(f.client))
	if resolveErr != nil {
		return nil, fmt.Errorf("init: %w", resolveErr)
	}
	if preflightErr := initPreflightResolvedCodex(cwd, resolved); preflightErr != nil {
		return nil, fmt.Errorf("init: %w", preflightErr)
	}
	return &resolved, nil
}

func initRunGate(f *initFlags, preparedHome string, skipTermsGate bool) error {
	if !f.dryRun {
		if err := initPersistHomeFlag(preparedHome); err != nil {
			return fmt.Errorf("init: %w", err)
		}
	}

	if !skipTermsGate {
		if err := initTermsGate(f); err != nil {
			fmt.Fprintln(os.Stderr, "[ssg]", err)
			return err
		}
	}
	return nil
}

func initRunReadOnlyModes(f *initFlags) (bool, error) {
	if f.smart {
		return true, initRunSmart()
	}

	if f.global {
		return true, initRunGlobal(f)
	}

	if f.list {
		return true, initRunList(f.jsonOut)
	}
	return false, nil
}

func initRunGlobal(f *initFlags) error {
	if f.dryRun {
		fmt.Print(initRenderGlobalDryRun())
		fmt.Println("(dry-run — no files written)")
		return nil
	}
	if err := initInstallClaudeCodeGlobal(nil); err != nil {
		return fmt.Errorf("init: %w", err)
	}
	return nil
}

func initRunBuildPlan(f *initFlags, preflightAdapters *initResolvedAdapterSet) (*initPlan, error) {
	plan, err := initBuildPlanWithResolvedAdapters(f, preflightAdapters)
	if err != nil {
		return nil, fmt.Errorf("init: %w", err)
	}
	if preflightAdapters != nil {
		plan.resolvedAdapters = preflightAdapters
		plan.codexPreflightDone = true
	}
	return plan, nil
}

func initRunOutputPlan(f *initFlags, plan *initPlan) (bool, error) {
	if f.jsonOut {
		b, mErr := json.MarshalIndent(plan, "", "  ")
		if mErr != nil {
			return true, fmt.Errorf("init: %w", mErr)
		}
		fmt.Println(string(b))
		return true, nil
	}

	if f.dryRun {
		fmt.Print(initRenderPlan(plan))
		initAgentkitDryRunNote(f)
		fmt.Println("(dry-run — no files written)")
		return true, nil
	}

	if !f.yes {
		fmt.Print(initRenderPlan(plan))
		if !initConfirm() {
			fmt.Fprintln(os.Stdout, "Aborted — no files were written.")
			return true, nil
		}
	}
	return false, nil
}

const initAgentkitSkipMsg = "agentkit: skipped (not available in this build)"

func initAgentkitDryRunNote(f *initFlags) {
	if !f.noAgentkit && !devkitInstallAllowed() {
		fmt.Println(initAgentkitSkipMsg)
	}
}

func initAgentkitRecord(cwd string, f *initFlags, touches []manifestTouch, befores map[string]manifestSnapshot) []manifestTouch {
	for _, r := range initAgentkitSeed(cwd, f) {
		touches = initManifestAddCreated(touches, befores, r)
	}
	return touches
}

func initAgentkitSeed(cwd string, f *initFlags) []agentkit.Result {
	if f.noAgentkit {
		return nil
	}
	if !devkitInstallAllowed() {
		fmt.Println(initAgentkitSkipMsg)
		return nil
	}
	results, err := agentkit.Install(agentkit.Options{
		ProjectDir:      cwd,
		ClaudeConfigDir: agentkit.ClaudeConfigDir(),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: agent starter pack not installed: %v\n", err)
		return nil
	}
	var created []agentkit.Result
	for _, r := range results {
		shown := initAgentkitDisplayPath(r)
		switch r.Status {
		case agentkit.StatusCreated:
			created = append(created, r)
			fmt.Printf("Created: %s\n", shown)
		case agentkit.StatusKept:
			fmt.Printf("Kept: %s (your customizations preserved)\n", shown)
		case agentkit.StatusError:
			fmt.Fprintf(os.Stderr, "[ssg] Warning: could not add %s: %v\n", shown, r.Err)
		}
	}
	return created
}

func initAgentkitPlanFiles(cwd string, f *initFlags) []initPlanFileOp {
	if f.noAgentkit || !devkitInstallAllowed() {
		return nil
	}
	results, err := agentkit.Install(agentkit.Options{
		ProjectDir:      cwd,
		ClaudeConfigDir: agentkit.ClaudeConfigDir(),
		DryRun:          true,
	})
	if err != nil {
		return nil
	}
	var ops []initPlanFileOp
	for _, r := range results {
		if r.Path == "" || (r.Status != agentkit.StatusWouldCreate && r.Status != agentkit.StatusKept) {
			continue
		}
		op := initPlanFileOp{
			Path:    r.Rel,
			Kind:    "create",
			Summary: "Agent starter pack: " + r.ID + ".",
			Detail:  "Added only when the file is missing. An existing file is never changed, also not with --force. Skip it with --no-agentkit.",
			Revert:  "delete " + initAgentkitDisplayPath(r),
		}
		if r.Target != agentkit.TargetProject {
			op.Path = r.Path
		}
		if r.Status == agentkit.StatusKept {
			op.Kind = "kept"
			op.Revert = "nothing to change - your file stays as it is"
		}
		ops = append(ops, op)
	}
	return ops
}

func initManifestAddCreated(touches []manifestTouch, befores map[string]manifestSnapshot, r agentkit.Result) []manifestTouch {
	if _, ok := befores[r.Path]; ok {
		return touches
	}
	befores[r.Path] = manifestSnapshot{path: r.Path, existed: false}
	return append(touches, manifestTouch{path: r.Path, source: "agentkit", summary: "Agent starter pack: " + r.ID})
}

func initAgentkitDisplayPath(r agentkit.Result) string {
	if r.Target == agentkit.TargetProject {
		return r.Rel
	}
	return agentkit.TildePath(r.Path)
}

func initBuildPlan(f *initFlags) (*initPlan, error) {
	return initBuildPlanWithResolvedAdapters(f, nil)
}

func initBuildPlanWithResolvedAdapters(f *initFlags, resolved *initResolvedAdapterSet) (*initPlan, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	files := initPlanFileSeed(f)

	initRelabelExistingFiles(files, cwd)

	files = append(files, initAgentkitPlanFiles(cwd, f)...)

	adapters := initPlanAdapterOps(f, resolved, cwd)

	smart := initPlanSmartDetection{
		Enabled:  !f.noSmart,
		Rulesets: []string{},
		Summary:  "Disabled (--no-smart was passed).",
	}
	if !f.noSmart {
		smart.Summary = "No matching Hub rulesets for this project — nothing will be pulled."
	}

	platform := runtime.GOOS
	autostartEnabled := !f.noAutostart && os.Getenv("CI") == ""

	return &initPlan{
		Cwd:            cwd,
		Files:          files,
		Adapters:       adapters,
		SmartDetection: smart,
		Autostart: initPlanAutostart{
			Enabled:  autostartEnabled,
			Platform: platform,
			Revert:   initAutostartRevert(platform),
		},
		Docs: []initPlanDoc{
			{Label: "Getting started", URL: "https://docs.sigmashake.com/getting-started"},
			{Label: "Rule syntax", URL: "https://docs.sigmashake.com/rule-syntax"},
			{Label: "Uninstall", URL: "https://docs.sigmashake.com/uninstall"},
		},
		RollbackCommand: "delete the .sigmashake/ directory, then run `ssg autostart disable`",
		Devkit:          devkitInitPlan(f),
	}, nil
}

func initRelabelExistingFiles(files []initPlanFileOp, cwd string) {
	for i := range files {
		if files[i].Kind != "create" {
			continue
		}
		full := filepath.Join(cwd, files[i].Path)
		data, statErr := os.ReadFile(full)
		if statErr != nil {
			continue
		}
		if string(data) == files[i].ContentSample {
			files[i].Kind = "unchanged"
			files[i].Revert = "nothing to revert — file already matches the starter"
		} else if initStarterIsPrior(files[i].Path, data) {
			files[i].Kind = "refresh"
			files[i].Revert = "restore the " + filepath.Base(files[i].Path) + ".bak backup that init writes"
		} else {
			files[i].Kind = "kept"
			files[i].Revert = "--force to reset (backs up first)"
		}
	}
}

func initPlanAdapterOps(f *initFlags, resolved *initResolvedAdapterSet, cwd string) []initPlanAdapterOp {
	if resolved != nil {
		return initPlanResolvedAdapterOps(resolved, cwd)
	}
	clientFlag := strings.TrimSpace(f.client)
	adapters := []initPlanAdapterOp{}
	switch {
	case clientFlag == "all":
		for _, name := range initInstallableAdapters() {
			adapters = append(adapters, initAdapterPlanOp(name, fmt.Sprintf("Wire SSG into %s.", initClientDisplayName(name)), cwd))
		}
	case clientFlag != "":
		adapters = append(adapters, initAdapterPlanOp(clientFlag, fmt.Sprintf("Wire SSG into %s.", initClientDisplayName(clientFlag)), cwd))
	default:
		adapters = initPlanDetectedAdapterOps(cwd)
	}
	return adapters
}

func initPlanResolvedAdapterOps(resolved *initResolvedAdapterSet, cwd string) []initPlanAdapterOp {
	adapters := []initPlanAdapterOp{}
	for _, name := range resolved.names {
		summary := fmt.Sprintf("Wire SSG into %s.", initClientDisplayName(name))
		if resolved.mode == "auto" && !resolved.genericFallback {
			summary = fmt.Sprintf("Detected — wire SSG into %s.", initClientDisplayName(name))
		}
		if resolved.genericFallback {
			adapters = append(adapters, initAdapterPlanOp(name,
				"No AI client detected — installing the Grok Bot adapter.", cwd))
			continue
		}
		adapters = append(adapters, initAdapterPlanOp(name, summary, cwd))
	}
	return adapters
}

func initPlanDetectedAdapterOps(cwd string) []initPlanAdapterOp {
	adapters := []initPlanAdapterOp{}
	for _, name := range initInstallableAdapters() {
		if initDetectAdapter(name) {
			adapters = append(adapters, initAdapterPlanOp(name,
				fmt.Sprintf("Detected — wire SSG into %s.", initClientDisplayName(name)), cwd))
		}
	}
	if len(adapters) == 0 {
		adapters = append(adapters, initAdapterPlanOp("grok-bot",
			"No AI client detected — installing the Grok Bot adapter.", cwd))
	}
	return adapters
}

func initAutostartRevert(platform string) string {
	switch platform {
	case "darwin":
		return "ssg autostart disable  (or remove ~/Library/LaunchAgents/com.sigmashake.daemon.plist)"
	case "linux":
		return "ssg autostart disable  (or `systemctl --user disable --now sigmashake-daemon.service`)"
	case "windows":
		return `ssg autostart disable  (or remove the HKCU ...\CurrentVersion\Run value SigmaShakeDaemon)`
	}
	return "ssg autostart disable"
}

func initPlanFileSeed(f *initFlags) []initPlanFileOp {
	securityPath := initDefaultRulesDir + "/security.rules"
	selfProtPath := initDefaultRulesDir + "/" + initSelfProtectionFilename

	type seed struct {
		op   initPlanFileOp
		skip bool
	}
	seeds := []seed{
		{op: initPlanFileOp{
			Path: initDefaultConfigPath, Kind: "create",
			Summary: "SSG config file.",
			Detail:  "Top-level config for the dashboard port, eval timeout, and per-agent toggles. Safe to edit by hand.",
			Revert:  "delete " + initDefaultConfigPath, ContentSample: initConfigToml,
		}},
		{op: initPlanFileOp{
			Path: securityPath, Kind: "create",
			Summary: "Starter security rules (the rules your AI agent must follow).",
			Detail:  "Blocks destructive shell commands and prevents reads of .env / credentials files. You can disable any rule from the dashboard in one tap.",
			Revert:  "delete " + securityPath, ContentSample: initStarterSecurityRules,
		}, skip: f.noRules},
		{op: initPlanFileOp{
			Path: initDefaultRulesDir + "/agent-safety-baseline.rules", Kind: "create",
			Summary: "Agent safety baseline — broad attack coverage that stays out of your way.",
			Detail:  "DENYs the catastrophic (disk wipe, recovery inhibition, ransomware loops, ~/.ssh/authorized_keys, /etc/sudoers, secret exfiltration) and ASKs once on dual-use danger (rm -rf of /, ~ or a system dir; DROP DATABASE; cron/systemd/Run-key persistence; curl|sh installers; reading a raw private key). Normal vibecoding — npm install, git, `rm -rf dist`, docker build, cargo test — is never touched. This is the coverage that lifts SSG’s default SHAKEDOWN containment toward 100%. Disable any rule from the dashboard, or pass --no-rules to skip it.",
			Revert:  "delete " + initDefaultRulesDir + "/agent-safety-baseline.rules", ContentSample: initAgentSafetyBaselineRules(),
		}, skip: f.noRules || initAgentSafetyBaselineRules() == ""},
		{op: initPlanFileOp{
			Path: selfProtPath, Kind: "create",
			Summary: "Self-protection — stops AI agents from uninstalling SigmaShake.",
			Detail:  "Denies agent commands that remove the ssg CLI, wipe ~/.sigmashake, or uninstall the SigmaShake Desktop app. Stays on even with zero other rules — you (a human) can still uninstall from a terminal. Toggle it from the dashboard shield button, the wizard, or pass --no-self-protection.",
			Revert:  "delete " + selfProtPath, ContentSample: initSelfProtectionRulesDSL,
		}, skip: f.noSelfProtect},
		{op: initPlanFileOp{
			Path: initDefaultPresetsDir + "/minimal.rules", Kind: "create",
			Summary: "Preset: bare-minimum guardrails.",
			Detail:  "A near-empty starter ruleset. Useful if you want full manual control. Presets are not active by default.",
			Revert:  "delete " + initDefaultPresetsDir + "/minimal.rules", ContentSample: initMinimalRules,
		}},
		{op: initPlanFileOp{
			Path: initDefaultPresetsDir + "/strict.rules", Kind: "create",
			Summary: "Preset: stricter rules with deploy approval.",
			Detail:  "Adds approval gates for deployment commands and blocks " + initTok("dr", "op-", "ta", "ble") + " SQL. Activate later with `ssg setup` if you want the extra checks.",
			Revert:  "delete " + initDefaultPresetsDir + "/strict.rules", ContentSample: initStrictRules,
		}},
		{op: initPlanFileOp{
			Path: ".gitignore", Kind: "modify",
			Summary: "Add one line so auto-generated rules stay out of commits.",
			Detail:  "Appends `.sigmashake/rules/autopilot.rules` to .gitignore. Idempotent — re-running `ssg init` will not duplicate it. Remove the line if you want auto-generated rules in version control.",
			Revert:  "edit .gitignore and delete the .sigmashake/rules/autopilot.rules line",
		}},
	}

	out := make([]initPlanFileOp, 0, len(seeds))
	for _, s := range seeds {
		if s.skip {
			continue
		}
		out = append(out, s.op)
	}
	return out
}

func initRunList(jsonOut bool) error {
	if jsonOut {
		items := server.ListAdapterMeta()
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return fmt.Errorf("init: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}

	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Available SSG client adapters:")
	fmt.Fprintln(os.Stderr)
	for _, a := range server.ListAdaptersFull() {
		id, _ := a["id"].(string)
		detected, _ := a["detected"].(bool)
		healthy, _ := a["healthy"].(bool)
		statusLabel := ""
		if detected {
			if healthy {
				statusLabel = " [detected ✓]"
			} else {
				statusLabel = " [detected, unhealthy]"
			}
		}
		fmt.Fprintf(os.Stderr, "  %s%s\n", id, statusLabel)
	}
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Set SSG_CLIENT=<name> to force a specific adapter.")
	fmt.Fprintln(os.Stderr)
	return nil
}

func initInstallableAdapters() []string {
	return []string{
		"claude-code", "antigravity", "codex", "codex-desktop",
		"copilot", "cursor", "grok", "grok-bot", "replit", "opencode", "aider", "pi",
	}
}

func initClientDisplayName(id string) string {
	if name, ok := initClientDisplayNames[id]; ok {
		return name
	}
	return id
}

var initClientDisplayNames = map[string]string{
	"claude-code":   "Claude Code",
	"antigravity":   "Antigravity",
	"codex":         "ChatGPT (Codex)",
	"codex-desktop": "ChatGPT (Codex)",
	"copilot":       "GitHub Copilot",
	"cursor":        "Cursor",
	"grok":          "Grok Build",
	"grok-bot":      "Grok Bot",
	"replit":        "Replit",
	"opencode":      "OpenCode",
	"aider":         "Aider",
	"pi":            "Pi",
}

type initResolvedAdapterSet struct {
	names           []string
	mode            string
	genericFallback bool
}

func initResolveScaffoldAdapters(clientFlag string) (initResolvedAdapterSet, error) {
	available := initInstallableAdapters()
	switch {
	case clientFlag == "all":
		return initResolvedAdapterSet{names: append([]string(nil), available...), mode: "all"}, nil
	case clientFlag == geminiRetiredClient:
		return initResolvedAdapterSet{}, fmt.Errorf("%s", geminiRetiredMessage)
	case clientFlag != "":
		return initResolveExplicitAdapter(clientFlag, available)
	}
	return initResolveAutoAdapters(available), nil
}

func initNameListed(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func initResolveExplicitAdapter(clientFlag string, available []string) (initResolvedAdapterSet, error) {
	known := clientFlag == "generic" || initNameListed(available, clientFlag)
	if !known {
		return initResolvedAdapterSet{}, fmt.Errorf("unknown adapter: %q. Available: %s", clientFlag, strings.Join(available, ", "))
	}
	return initResolvedAdapterSet{names: []string{clientFlag}, mode: "explicit"}, nil
}

func initResolveAutoAdapters(available []string) initResolvedAdapterSet {
	detected := []string{}
	for _, name := range available {
		if initDetectAdapter(name) {
			detected = append(detected, name)
		}
	}
	if len(detected) == 0 {
		return initResolvedAdapterSet{names: []string{"grok-bot"}, mode: "auto", genericFallback: true}
	}
	if !initNameListed(detected, "grok-bot") {
		detected = append(detected, "grok-bot")
	}
	return initResolvedAdapterSet{names: detected, mode: "auto"}
}

var initCodexNativePreflight = codexPreflightNativeInstall

func initPreflightResolvedCodex(projectDir string, adapters initResolvedAdapterSet) error {
	for _, name := range adapters.names {
		if name != "codex" && name != "codex-desktop" {
			continue
		}
		if err := initCodexNativePreflight(projectDir, name); err != nil {
			return fmt.Errorf("adapter %q preflight failed before scaffold mutation: %w", name, err)
		}
		return nil
	}
	return nil
}

func initDetectAdapter(name string) bool {
	switch name {
	case "claude-code":
		return config.DetectClient() == "claude-code" || initOnPath("claude")
	case "opencode":
		return opencodeDetect()
	case "codex":
		return config.DetectClient() == "codex" || initOnPath("codex")
	case "codex-desktop":
		return config.DetectClient() == "codex-desktop" || initOnPath("codex")
	}
	return initDetectEnvAdapter(name)
}

func initDetectEnvAdapter(name string) bool {
	switch name {
	case "cursor":
		return initDetectCursor()
	case "grok":
		return initDetectGrok()
	case "copilot":
		return initDetectCopilot()
	case "antigravity":
		return initDetectAntigravity()
	case "replit":
		return initDetectReplit()
	case "pi":
		return initDetectClientOrBinary("pi")
	case "aider":
		return initDetectClientOrBinary("aider")
	case "grok-bot":
		return initDetectGrokBot()
	}
	return false
}

func initDetectClientOrBinary(name string) bool {
	return os.Getenv("SSG_CLIENT") == name || initOnPath(name)
}

func initDetectCursor() bool {
	return initEnvSet("CURSOR_SESSION_ID") || initHomeHas(".cursor")
}

func initDetectGrok() bool {
	return os.Getenv("SSG_CLIENT") == "grok" ||
		initEnvSet("GROK_SESSION_ID", "GROK_HOOK_EVENT", "GROK_HOME") ||
		initHomeHas(".grok") || initOnPath("grok")
}

func initDetectCopilot() bool {
	return initEnvSet("GITHUB_COPILOT_TOKEN") || initHomeHas(".vscode")
}

func initDetectAntigravity() bool {
	return initEnvSet("ANTIGRAVITY_AGENT", "ANTIGRAVITY_EDITOR_APP_ROOT") ||
		os.Getenv("CHROME_DESKTOP") == "antigravity.desktop"
}

func initDetectReplit() bool {
	return os.Getenv("SSG_CLIENT") == "replit" || initEnvSet("REPL_ID", "REPLIT_DB_URL")
}

func initDetectGrokBot() bool {
	return os.Getenv("SSG_CLIENT") == "grok-bot" ||
		initEnvSet("GROK_BOT", "GROK_BOT_SESSION", "CURSOR_SESSION_ID") ||
		initHomeHas(".cursor")
}

func initEnvSet(keys ...string) bool {
	for _, k := range keys {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func initOnPath(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

func initHomeHas(sub string) bool {
	_, err := os.Stat(filepath.Join(config.Home(), sub))
	return err == nil
}

func initAdapterPlanOp(name, summary, cwd string) initPlanAdapterOp {
	return initPlanAdapterOp{
		Name:         name,
		Summary:      summary,
		Touches:      []string{fmt.Sprintf("%s settings/permissions file (see docs)", name)},
		Revert:       fmt.Sprintf("ssg init --client=%s --uninstall", name),
		TouchedPaths: initAdapterTouchedPaths(name, cwd),
	}
}

func initAdapterTouchedPaths(name, cwd string) []initPlanTouchedPath {
	paths := agenthosts.TouchedPaths(name, cwd)
	out := make([]initPlanTouchedPath, 0, len(paths))
	for _, p := range paths {
		existed := false
		if _, err := os.Stat(p); err == nil {
			existed = true
		}
		kind := "create"
		if existed {
			kind = "modify"
		}
		out = append(out, initPlanTouchedPath{Path: p, Kind: kind, Existed: existed})
	}
	return out
}

func initManifestTouchSet(cwd string, plan *initPlan) []manifestTouch {
	seen := map[string]int{}
	var out []manifestTouch
	add := func(path, source, summary string) {
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		if i, ok := seen[path]; ok {
			out[i] = manifestTouch{path: path, source: source, summary: summary}
			return
		}
		seen[path] = len(out)
		out = append(out, manifestTouch{path: path, source: source, summary: summary})
	}
	for _, fop := range plan.Files {
		if fop.Kind == "skipped" {
			continue
		}
		summary := fop.Summary
		if summary == "" {
			summary = "SSG scaffold file"
		}
		add(fop.Path, "core", summary)
	}
	for _, a := range plan.Adapters {
		for _, tp := range a.TouchedPaths {
			summary := a.Summary
			if summary == "" {
				summary = "AI client adapter wiring"
			}
			add(tp.Path, a.Name, summary)
		}
	}
	return out
}

func initRenderPlan(plan *initPlan) string {
	var b strings.Builder
	b.WriteString("\nssg init — transparent preview\n")
	b.WriteString("working directory: " + plan.Cwd + "\n")
	b.WriteString("every file change below is captured into .sigmashake/install-manifest.json — run `ssg whatchanged` later to re-read this list\n\n")

	initRenderPlanFiles(&b, plan.Files)
	initRenderPlanAdapters(&b, plan.Adapters)
	b.WriteString("\n3) Hub rulesets (smart detection)\n")
	b.WriteString("   " + plan.SmartDetection.Summary + "\n")
	for _, r := range plan.SmartDetection.Rulesets {
		b.WriteString("     → " + r + "\n")
	}
	b.WriteString("\n4) Background daemon auto-start\n")
	if plan.Autostart.Enabled {
		b.WriteString(fmt.Sprintf("   Will register an OS service (%s) so `ssg daemon` runs at login.\n", plan.Autostart.Platform))
		b.WriteString("   revert: " + plan.Autostart.Revert + "\n")
	} else {
		b.WriteString("   skipped (--no-autostart or CI)\n")
	}
	b.WriteString(devkitInitRenderPlan(plan.Devkit))
	b.WriteString("\n6) Roll back the whole thing later\n")
	b.WriteString("   " + plan.RollbackCommand + "\n")
	b.WriteString("\nDocumentation\n")
	for _, d := range plan.Docs {
		b.WriteString("   " + d.Label + ": " + d.URL + "\n")
	}
	b.WriteString("\n")
	return b.String()
}

func initRenderPlanFiles(b *strings.Builder, files []initPlanFileOp) {
	b.WriteString("1) Files we will create or modify\n")
	b.WriteString("   (everything below is reversible — see the revert line for each)\n")
	for _, f := range files {
		b.WriteString("\n   " + f.Kind + "  " + f.Path + "\n")
		b.WriteString("            " + f.Summary + "\n")
		b.WriteString("            " + f.Detail + "\n")
		b.WriteString("            revert: " + f.Revert + "\n")
	}
}

func initRenderPlanAdapters(b *strings.Builder, adapters []initPlanAdapterOp) {
	b.WriteString("\n2) AI client integrations\n")
	if len(adapters) == 0 {
		b.WriteString("   none — generic fallback only\n")
	}
	for _, a := range adapters {
		b.WriteString("\n   adapter  " + a.Name + "\n")
		b.WriteString("            " + a.Summary + "\n")
		for _, tp := range a.TouchedPaths {
			tag := "new"
			if tp.Kind == "modify" {
				tag = "edit"
			}
			line := "              " + tag + "  " + tp.Path
			if tp.Existed {
				line += " (merged into existing file)"
			}
			b.WriteString(line + "\n")
		}
		for _, t := range a.Touches {
			b.WriteString("            touches: " + t + "\n")
		}
		b.WriteString("            revert:  " + a.Revert + "\n")
	}
}

func initConfirm() bool {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		return true
	}
	if os.Getenv("CI") != "" {
		return true
	}
	fmt.Fprint(os.Stdout, "Proceed with the above? [Y/n] ")
	var answer string
	if _, scanErr := fmt.Scanln(&answer); scanErr != nil {
		return true
	}
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "" || a == "y" || a == "yes"
}

func initResetDB() {
	dbPath := config.DBPath()
	deletedMain := false
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if rmErr := os.Remove(p); rmErr == nil && p == dbPath {
			deletedMain = true
		}
	}
	if deletedMain {
		fmt.Printf("Deleted: %s (will be recreated on next eval)\n", dbPath)
	} else {
		fmt.Printf("No existing database at %s\n", dbPath)
	}
}

func initScaffold(positional []string, f *initFlags, plan *initPlan) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}

	agentToggles, toggleErr := initLoadAgentToggles()
	if toggleErr != nil {
		return toggleErr
	}
	clientFlag := strings.TrimSpace(f.client)
	_ = positional
	resolvedAdapters, err := initScaffoldAdapterSet(cwd, clientFlag, plan)
	if err != nil {
		return err
	}

	useGlobal := !f.projectOnly

	manifestTouches := initManifestTouchSet(cwd, plan)
	manifestBefores := make(map[string]manifestSnapshot, len(manifestTouches))
	for _, t := range manifestTouches {
		manifestBefores[t.path] = snapshotForManifest(t.path)
	}

	counts, err := initScaffoldWriteFiles(cwd, f)
	if err != nil {
		return err
	}

	manifestTouches = initAgentkitRecord(cwd, f, manifestTouches, manifestBefores)

	if f.resetDB {
		initResetDB()
	}

	if err := initScaffoldInstallAdapters(resolvedAdapters, cwd, agentToggles, f, useGlobal); err != nil {
		return err
	}

	initScaffoldFinalize(f, cwd, resolvedAdapters, manifestBefores, manifestTouches)

	initScaffoldReassure(f, counts)

	initScaffoldAnnounce(f, useGlobal)
	initScaffoldNextSteps(plan)

	fmt.Print(initEducationEpilogue)

	return nil
}

func initScaffoldAdapterSet(cwd, clientFlag string, plan *initPlan) (initResolvedAdapterSet, error) {
	resolvedAdapters := initResolvedAdapterSet{}
	preflightDone := false
	if plan != nil && plan.resolvedAdapters != nil {
		resolvedAdapters = *plan.resolvedAdapters
		preflightDone = plan.codexPreflightDone
	} else {
		var resolveErr error
		resolvedAdapters, resolveErr = initResolveScaffoldAdapters(clientFlag)
		if resolveErr != nil {
			return resolvedAdapters, fmt.Errorf("init: %w", resolveErr)
		}
	}
	if !preflightDone {
		if preflightErr := initPreflightResolvedCodex(cwd, resolvedAdapters); preflightErr != nil {
			return resolvedAdapters, fmt.Errorf("init: %w", preflightErr)
		}
	}
	return resolvedAdapters, nil
}

type initScaffoldFile struct {
	path    string
	content string
}

func initScaffoldFileList(f *initFlags) []initScaffoldFile {
	files := []initScaffoldFile{{initDefaultConfigPath, initConfigToml}}
	if !f.noRules {
		files = append(files, initScaffoldFile{initDefaultRulesDir + "/security.rules", initStarterSecurityRules})
		if initAgentSafetyBaselineRules() != "" {
			files = append(files, initScaffoldFile{initDefaultRulesDir + "/agent-safety-baseline.rules", initAgentSafetyBaselineRules()})
		}
	}
	if !f.noSelfProtect {
		files = append(files, initScaffoldFile{initDefaultRulesDir + "/" + initSelfProtectionFilename, initSelfProtectionRulesDSL})
	}
	return append(files,
		initScaffoldFile{initDefaultPresetsDir + "/minimal.rules", initMinimalRules},
		initScaffoldFile{initDefaultPresetsDir + "/strict.rules", initStrictRules},
	)
}

type initScaffoldCounts struct {
	created   int
	kept      int
	unchanged int
}

func (c *initScaffoldCounts) report(action, path string) {
	switch action {
	case "created":
		c.created++
		fmt.Printf("Created: %s\n", path)
	case "reset":
		fmt.Printf("Backed up %s -> %s.bak\n", path, path)
		fmt.Printf("Reset: %s\n", path)
	case "kept":
		c.kept++
		fmt.Printf("Kept: %s (your customizations preserved)\n", path)
	case "unchanged":
		c.unchanged++
	}
}

func initScaffoldWriteFiles(cwd string, f *initFlags) (initScaffoldCounts, error) {
	files := initScaffoldFileList(f)

	for _, dir := range []string{".sigmashake", initDefaultRulesDir, initDefaultPresetsDir} {
		if mkErr := os.MkdirAll(filepath.Join(cwd, dir), 0o755); mkErr != nil {
			return initScaffoldCounts{}, fmt.Errorf("init: %w", mkErr)
		}
		_ = atomicWrite(filepath.Join(cwd, dir, ".gitkeep"), "")
	}

	var counts initScaffoldCounts
	for _, file := range files {
		if err := initScaffoldWriteOne(cwd, file, f, &counts); err != nil {
			return counts, err
		}
	}
	initStarterPendingClear(cwd)
	return counts, nil
}

func initScaffoldWriteOne(cwd string, file initScaffoldFile, f *initFlags, counts *initScaffoldCounts) error {
	full := filepath.Join(cwd, file.path)
	if mkErr := os.MkdirAll(filepath.Dir(full), 0o755); mkErr != nil {
		return fmt.Errorf("init: %w", mkErr)
	}
	refreshed, rErr := initScaffoldRefreshOld(full, file, f.force)
	if rErr != nil || refreshed {
		return rErr
	}
	action, wErr := initWriteScaffoldFile(full, file.content, f.force)
	if wErr != nil {
		return fmt.Errorf("init: %w", wErr)
	}
	counts.report(action, file.path)
	return nil
}

func initScaffoldRefreshOld(full string, file initScaffoldFile, force bool) (bool, error) {
	if force {
		return false, nil
	}
	bak, refreshed, err := initStarterRefreshPrior(full, file.content)
	if err != nil {
		return false, fmt.Errorf("init: %w", err)
	}
	if refreshed {
		fmt.Printf("Backed up %s -> %s\n", file.path, filepath.Base(bak))
		fmt.Printf("Refreshed: %s (the old starter of an earlier ssg release was replaced)\n", file.path)
	}
	return refreshed, nil
}

func initScaffoldInstallAdapters(resolvedAdapters initResolvedAdapterSet, cwd string, agentToggles *server.AgentTogglesFile, f *initFlags, useGlobal bool) error {
	switch resolvedAdapters.mode {
	case "all":
		fmt.Fprintf(os.Stderr, "\n[ssg] Installing %d client adapters (--client=all):\n", len(resolvedAdapters.names))
		initInstallEachBestEffort(resolvedAdapters.names, cwd, agentToggles, f, useGlobal)
	case "explicit":
		name := resolvedAdapters.names[0]
		fmt.Fprintf(os.Stderr, "\n[ssg] Installing adapter: %s\n", initClientDisplayName(name))
		tg := initToggleStateFor(name, agentToggles, f)
		if iErr := initInstallAdapter(name, cwd, tg, useGlobal, true); iErr != nil {
			return fmt.Errorf("init: adapter %q install failed: %w", name, iErr)
		}
	case "auto":
		initScaffoldInstallAuto(resolvedAdapters, cwd, agentToggles, f, useGlobal)
	}
	return nil
}

func initScaffoldInstallAuto(resolvedAdapters initResolvedAdapterSet, cwd string, agentToggles *server.AgentTogglesFile, f *initFlags, useGlobal bool) {
	if resolvedAdapters.genericFallback {
		fmt.Fprint(os.Stderr,
			"\n[ssg] No AI client detected — installing the Grok Bot adapter.\n"+
				"      To install a specific adapter later, run: ssg init --client=<name>\n\n"+
				"      Available clients:\n")
		for _, n := range initInstallableAdapters() {
			fmt.Fprintf(os.Stderr, "        %s\n", initClientDisplayName(n))
		}
		fmt.Fprint(os.Stderr,
			"\n      Example: ssg init --client=claude-code\n"+
				"      Set SSG_CLIENT=<name> to override auto-detection at runtime.\n\n")
	}
	fmt.Fprintf(os.Stderr, "\n[ssg] Installing %d detected client adapter(s):\n", len(resolvedAdapters.names))
	initInstallEachBestEffort(resolvedAdapters.names, cwd, agentToggles, f, useGlobal)
}

func initScaffoldFinalize(f *initFlags, cwd string, resolvedAdapters initResolvedAdapterSet, manifestBefores map[string]manifestSnapshot, manifestTouches []manifestTouch) {
	initRecordAgentHosts(cwd, resolvedAdapters)

	_ = initEnsureGitignore(cwd)

	initSeedRulesDB(cwd)

	appendInstallManifest(cwd, Version, manifestBefores, manifestTouches)

	if !f.noSmart {
		_ = initRunSmart()
	}

	if !f.noAutostart && os.Getenv("CI") == "" {
		_ = initTryEnableAutostart()
	}
}

func initScaffoldReassure(f *initFlags, counts initScaffoldCounts) {
	if !f.force && (counts.kept > 0 || counts.unchanged > 0) {
		fmt.Printf("\nExisting SSG config detected -- your rules and customizations were preserved (%d kept). Re-run with --force to reset to starters (backs up first).\n", counts.kept+counts.unchanged)
	}
}

func initScaffoldAnnounce(f *initFlags, useGlobal bool) {
	observe := f.profile == "observe"
	if err := initApplyProfileMode(f.profile); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not set '%s' posture: %v\n", f.profile, err)
	}

	initScaffoldBanner(observe)
	initScaffoldScope(useGlobal)
}

func initScaffoldBanner(observe bool) {
	if observe {
		fmt.Println("\n👁  OBSERVE mode — SSG is now WATCHING, not blocking.")
		fmt.Println("   Every AI agent action is matched against your rules and LOGGED, so you can")
		fmt.Println("   see exactly what SSG would catch. Nothing is blocked or prompted yet.")
		fmt.Println("   Turn on enforcement when you trust it:  ssg on")
		return
	}
	fmt.Println("\n✓  You are now protected.")
	fmt.Println("   Every AI agent session from here will be governed by SSG.")
	fmt.Println("   Run `ssg status` at any time to confirm protection is active.")
}

func initScaffoldScope(useGlobal bool) {
	if useGlobal {
		fmt.Println("\nGovernance scope: SSG wired its hook GLOBALLY for every client that")
		fmt.Println("supports it (e.g. Claude Code → ~/.claude/settings.json), so it governs all")
		fmt.Println("projects no matter which directory you launch the agent from. This project's")
		fmt.Println("rules (.sigmashake/rules/) layer on top. Verify any session with: ssg status")
		fmt.Println("Scope the hook to THIS directory only instead: ssg init --project-only")
	} else {
		fmt.Println("\nGovernance scope: SSG wired its hook for THIS directory only (--project-only).")
		fmt.Println("Launch your agent from here, or run `ssg init` in each project you want")
		fmt.Println("governed. Drop --project-only to wire it globally so the launch directory no")
		fmt.Println("longer matters. Verify any session with: ssg status")
	}
}

func initScaffoldNextSteps(plan *initPlan) {
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Verify rules:    ssg lint")
	fmt.Println("  2. Health check:    ssg status")
	fmt.Println("  3. Load rules:      ssg list")
	fmt.Println("  4. Dashboard:       ssg serve         (start the approval dashboard)")
	fmt.Println("                      ssg dashboard url (print URL + token any time)")
	fmt.Println("                      ssg dashboard auth off  (single-user / CI: no token)")
	fmt.Println("  5. (optional) Disable autostart: ssg autostart disable")
	fmt.Println()
	fmt.Println("Flexible by design — SSG bends to your workflow, it doesn't fight it:")
	fmt.Println("  • Ease off globally:  ssg soft (warn, don't block) · ssg audit-mode (log only) · ssg off")
	fmt.Println("  • Soften ONE rule:    ssg exceptions add <rule-id> --reason=false_positive")
	fmt.Println("  • Start in watch-only mode next time:  ssg init --profile=observe")
	fmt.Println()
	fmt.Println("To roll everything back later:")
	fmt.Printf("  %s\n", plan.RollbackCommand)
	fmt.Println("More: https://docs.sigmashake.com/uninstall")
}

const initEducationEpilogue = `
SSG governs every AI agent tool call against the .rules files in
.sigmashake/rules/, evaluating each one locally in under 2ms — no tool call
ever leaves this machine for a governance decision. Every decision (allow,
log, ask, or block) is written to a queryable local audit trail.

Starter rules are already live in SQLite. The daemon applies file changes
automatically — you do not need to run ssg rule sync or open the dashboard.

When to create a rule:
  - After your first unwanted or risky agent action (something it ran,
    edited, or reached that you didn't want).
  - When you adopt a new AI agent host — write host-specific policy once its
    adapter is installed.
  - When your team agrees on a shared policy every agent session should
    follow.

How:
  ssg new --name=<kebab-id> --decision=deny --target=execution --field=command --op=CONTAINS --value=<text>
      Scaffold a rule (decisions: deny, allow, log, shadow, ask, force).
  ssg rule list                 Show every rule currently loaded.
  ssg_apply_rule (MCP)          Trusted agent channel to author .rules while eval stays ON.
  ssg rule install <src>        Install a ruleset file into this project (human TTY).

  Starter rulesets already on disk:
    .sigmashake/rules/security.rules      (active by default)
    .sigmashake/presets/minimal.rules
    .sigmashake/presets/strict.rules

  Optional dashboard:  ssg serve   then open http://127.0.0.1:5599
  Docs:       https://docs.sigmashake.com/rule-syntax
`

func initWriteScaffoldFile(path, content string, force bool) (action string, err error) {
	existing, readErr := os.ReadFile(path)
	if readErr != nil {
		if wErr := atomicWrite(path, content); wErr != nil {
			return "", wErr
		}
		return "created", nil
	}

	if string(existing) == content {
		return "unchanged", nil
	}

	if !force {
		return "kept", nil
	}

	bak := path + ".bak"
	if bErr := os.WriteFile(bak, existing, 0o644); bErr != nil {
		return "", fmt.Errorf("backup of %s failed (overwrite aborted to avoid data loss): %w", path, bErr)
	}
	if wErr := atomicWrite(path, content); wErr != nil {
		return "", wErr
	}
	return "reset", nil
}

func initEnabledHooksFromFlag(hooks string) map[string]bool {
	hooks = strings.TrimSpace(hooks)
	if hooks == "" {
		return nil
	}
	enabled := map[string]bool{}
	if hooks == "none" {
		return enabled
	}
	wanted := map[string]bool{}
	for _, id := range strings.Split(hooks, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			wanted[id] = true
		}
	}
	for _, ev := range initClaudeHookEvents {
		if wanted[ev.EventKey] {
			enabled[ev.EventKey] = true
		}
	}
	return enabled
}

func initInstallEachBestEffort(names []string, cwd string, toggles *server.AgentTogglesFile, f *initFlags, useGlobal bool) {
	for _, name := range names {
		fmt.Fprintf(os.Stderr, "\n[ssg] ── %s ──\n", initClientDisplayName(name))
		tg := initToggleStateFor(name, toggles, f)
		if iErr := initInstallAdapter(name, cwd, tg, useGlobal, false); iErr != nil {
			fmt.Fprintf(os.Stderr, "[ssg] Warning: %s install failed: %v\n", name, iErr)
		}
	}
}

func initInstallAdapter(name, projectDir string, tg initToggleState, useGlobal, explicit bool) error {
	if handled, err := initInstallHookHostAdapter(name, projectDir, tg, useGlobal); handled {
		return err
	}
	if handled, err := initInstallMcpHostAdapter(name, projectDir, tg, explicit); handled {
		return err
	}
	fmt.Fprintf(os.Stderr,
		"[ssg] Error: the '%s' adapter is NOT wired by the Go CLI — nothing was installed.\n",
		name)
	return fmt.Errorf("adapter %q is not supported in the Go runtime", name)
}

func initInstallHookHostAdapter(name, projectDir string, tg initToggleState, useGlobal bool) (bool, error) {
	switch name {
	case "claude-code":
		if useGlobal {
			return true, initInstallClaudeCodeGlobal(tg.Hooks)
		}
		return true, initInstallClaudeCodeProject(projectDir, tg.Hooks)
	case "codex":
		return true, initInstallCodexWithToggles(projectDir, false, tg.Hooks, tg.McpEnabled, tg.McpToolGroups)
	case "codex-desktop":
		return true, initInstallCodexWithToggles(projectDir, true, tg.Hooks, tg.McpEnabled, tg.McpToolGroups)
	case "opencode":
		return true, initInstallOpenCodeWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "cursor":
		return true, initInstallCursorWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "grok":
		return true, initInstallGrokWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	}
	return false, nil
}

func initInstallMcpHostAdapter(name, projectDir string, tg initToggleState, explicit bool) (bool, error) {
	switch name {
	case "grok-bot":
		return true, initInstallGrokBotWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "copilot":
		return true, initInstallCopilotWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "antigravity":
		return true, initInstallAntigravityWithToggles(projectDir, explicit, tg.McpEnabled, tg.McpToolGroups)
	case "replit":
		return true, initInstallReplitWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "pi":
		return true, initInstallPiWithToggles(projectDir, tg.McpEnabled, tg.McpToolGroups)
	case "aider":
		return true, initInstallAider(projectDir)
	case "generic":
		return true, initInstallGenericAdapter(projectDir)
	}
	return false, nil
}

func initInstallGenericAdapter(projectDir string) error {
	rulesDir := filepath.Join(projectDir, ".sigmashake", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return fmt.Errorf("generic: %w", err)
	}
	fmt.Fprintln(os.Stderr, "[ssg] Generic adapter installed. Wire your client to pipe tool calls through: ssg hook eval")
	fmt.Fprintln(os.Stderr, "[ssg] Set SSG_CLIENT=generic in your client environment if auto-detection fails.")
	return nil
}

func initUninstallAdapter(name, projectDir string) error {
	switch name {
	case "gemini":
		return initUninstallGemini(projectDir)
	case "cursor":
		return initUninstallCursor(projectDir)
	case "grok":
		return initUninstallGrok(projectDir)
	case "grok-bot":
		return initUninstallGrokBot(projectDir)
	case "copilot":
		return initUninstallCopilot(projectDir)
	case "antigravity":
		return initUninstallAntigravity(projectDir)
	case "replit":
		return initUninstallReplit(projectDir)
	case "pi":
		return initUninstallPi(projectDir)
	case "aider":
		return initUninstallAider(projectDir)
	}
	return nil
}

func initRunSmart() error {
	fmt.Fprint(os.Stdout,
		"  No recognized tech stack detected. Running standard init...\n"+
			"  Tip: Run `ssg setup` to browse Hub rulesets manually.\n\n")
	return nil
}

func initSmartPull(rulesets []string) error {
	_ = rulesets
	return nil
}

var initAutostartEnableHook = autostartEnable

func initTryEnableAutostart() error {
	result := initAutostartEnableHook()
	if !result.Enabled {
		fmt.Fprintf(os.Stderr, "[ssg] warning: could not register autostart: %s\n", result.Message)
		return nil
	}
	switch state, detail := probeDaemonTri(false); state {
	case daemonProbeUp:
		return nil
	case daemonProbeUnclear:
		fmt.Fprintf(os.Stderr,
			"[ssg] warning: registered autostart, but the daemon is not reachable, so no second daemon was started: %s\n", detail)
		return nil
	}
	if err := autostartStartDaemonHook(result.ResolvedBinary); err != nil {
		fmt.Fprintf(os.Stderr,
			"[ssg] warning: registered autostart but could not start the daemon now: %v -- run: ssg daemon\n", err)
	}
	return nil
}

func initSeedRulesDB(_ string) {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return
	}
	defer database.Close()

	res, rerr := rulesync.ReconcileWithOptions(database, nil, rulesync.Options{
		PreserveExisting: true,
		NoPrune:          true,
	})
	if rerr != nil {
		return
	}
	if res.Upserted > 0 {
		fmt.Printf("Rules are live — seeded %d rule(s) into the governance database (daemon applies file changes automatically).\n", res.Upserted)
	}
}

func initEnsureGitignore(cwd string) error {
	gitignore := filepath.Join(cwd, ".gitignore")
	content := ""
	if data, err := os.ReadFile(gitignore); err == nil {
		content = string(data)
	}
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == initAutopilotGitignoreEntry {
			return nil
		}
	}
	suffix := ""
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		suffix = "\n"
	}
	if err := atomicWrite(gitignore, content+suffix+initAutopilotGitignoreEntry+"\n"); err != nil {
		return err
	}
	fmt.Println("Updated: .gitignore (added autopilot.rules)")
	return nil
}

func initRenderGlobalDryRun() string {
	settingsPath := filepath.Join(config.Home(), ".claude", "settings.json")
	action := "create"
	if _, err := os.Stat(settingsPath); err == nil {
		action = "merge hooks and permissions into"
	}
	var b strings.Builder
	b.WriteString("\nssg init --global — transparent preview\n")
	b.WriteString("1) Files we would create or modify\n")
	b.WriteString("   - " + action + " " + settingsPath + "\n")
	if runtime.GOOS != "windows" {
		b.WriteString("   - write the ssg shim " + config.Path("bin", "ssg") + "\n")
		b.WriteString("   - record the ssg binary path in " + config.Path("ssg-bin-path") + "\n")
	}
	return b.String()
}

func initInstallClaudeCodeGlobal(enabled map[string]bool) error {
	globalDir := filepath.Join(config.Home(), ".claude")
	settingsPath := filepath.Join(globalDir, "settings.json")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		return err
	}
	initRefreshSsgShim()
	if _, err := os.Stat(settingsPath); err != nil {
		if wErr := atomicWrite(settingsPath, initBuildClaudeCodeSettings(enabled)); wErr != nil {
			return wErr
		}
		fmt.Fprintf(os.Stderr, "[ssg] Created %s\n", settingsPath)
	} else {
		if pErr := initPatchSettingsFile(settingsPath, enabled); pErr != nil {
			return pErr
		}
	}
	fmt.Fprint(os.Stderr, "[ssg] Claude Code global settings installed.\n")
	fmt.Fprint(os.Stderr, "[ssg] All Claude Code sessions will now be governed by ssg hook eval.\n")
	return nil
}

func initInstallClaudeCodeProject(projectDir string, enabled map[string]bool) error {
	claudeDir := filepath.Join(projectDir, ".claude")
	settingsPath := filepath.Join(claudeDir, "settings.json")
	rulesDir := filepath.Join(projectDir, ".sigmashake", "rules")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return err
	}
	initRefreshSsgShim()
	if _, err := os.Stat(settingsPath); err != nil {
		if wErr := atomicWrite(settingsPath, initBuildClaudeCodeSettings(enabled)); wErr != nil {
			return wErr
		}
		fmt.Fprintf(os.Stderr, "[ssg] Created %s\n", settingsPath)
	} else {
		if pErr := initPatchSettingsFile(settingsPath, enabled); pErr != nil {
			return pErr
		}
	}
	fmt.Fprint(os.Stderr, "[ssg] Claude Code adapter installed.\n")
	fmt.Fprint(os.Stderr, "[ssg] Ensure \"ssg\" is on PATH (run: ssg install) so hooks resolve globally.\n")
	return nil
}

func initResolveWindowlessHookBinary() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	if envBin := os.Getenv("SSG_HOOKW_BIN"); envBin != "" && autostartFileExists(envBin) {
		return envBin
	}
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" {
		sibling := filepath.Join(filepath.Dir(bin), "ssg-hookw.exe")
		if autostartFileExists(sibling) {
			return sibling
		}
	}
	if p, err := exec.LookPath("ssg-hookw.exe"); err == nil && p != "" {
		return p
	}
	return ""
}

const initSsgShimScript = `#!/bin/sh

if [ "${SSG_SHIM_PID:-}" = "$$" ]; then
  echo "ssg-shim: recursive shim resolution detected; refusing to spin." >&2
  exit 2
fi
SSG_SHIM_PID=$$
export SSG_SHIM_PID

is_self() {
  [ "$1" = "$0" ] && return 0
  if [ -e "$1" ] && [ -e "$0" ]; then
    [ "$1" -ef "$0" ] 2>/dev/null && return 0
  fi
  return 1
}

if [ -n "${SSG_BIN}" ] && [ -x "${SSG_BIN}" ] && ! is_self "${SSG_BIN}"; then
  exec "${SSG_BIN}" "$@"
fi

MARKER="${SIGMASHAKE_HOME:-${HOME}/.sigmashake}/ssg-bin-path"
if [ -r "$MARKER" ]; then
  SSG_PATH=""
  IFS= read -r SSG_PATH < "$MARKER" 2>/dev/null || true
  if [ -n "$SSG_PATH" ] && [ -x "$SSG_PATH" ] && ! is_self "$SSG_PATH"; then
    exec "$SSG_PATH" "$@"
  fi
fi

for CAND in \
  /opt/homebrew/bin/ssg \
  /usr/local/bin/ssg \
  "${HOME}/.bun/bin/ssg" \
  "${HOME}/.local/bin/ssg" \
  "${PNPM_HOME:+${PNPM_HOME}/ssg}" \
  "${HOME}/.local/share/pnpm/bin/ssg" \
  "${HOME}/.cargo/bin/ssg" \
  "${HOME}/.npm-global/bin/ssg" \
  "${HOME}/.volta/bin/ssg" \
  "${HOME}/.asdf/shims/ssg" \
  "${HOME}/.mise/shims/ssg" \
  "${HOME}/n/bin/ssg" \
  /usr/bin/ssg \
  /bin/ssg
do
  if [ -n "$CAND" ] && [ -x "$CAND" ] && ! is_self "$CAND"; then
    exec "$CAND" "$@"
  fi
done

LOGIN_SHELL="${SHELL:-/bin/sh}"
if [ -x "$LOGIN_SHELL" ]; then
  case "$LOGIN_SHELL" in
    */fish)
      SSG_PATH=$("$LOGIN_SHELL" -l -c 'command -s ssg' 2>/dev/null)
      ;;
    *)
      SSG_PATH=$("$LOGIN_SHELL" -l -c 'command -v ssg' 2>/dev/null)
      ;;
  esac
  case "$SSG_PATH" in
    *'
'*) SSG_PATH=${SSG_PATH%%'
'*} ;;
  esac
  if [ -n "$SSG_PATH" ] && [ -x "$SSG_PATH" ] && ! is_self "$SSG_PATH"; then
    exec "$SSG_PATH" "$@"
  fi
fi

echo "ssg-shim: cannot locate 'ssg' binary." >&2
echo "ssg-shim: tried \$SSG_BIN, $MARKER, common install paths, and login-shell PATH." >&2
exit 2
`

func initWriteSsgShimFile() (string, error) {
	shimPath := config.Path("bin", "ssg")
	if err := os.MkdirAll(filepath.Dir(shimPath), 0o755); err != nil {
		return "", fmt.Errorf("initWriteSsgShimFile: mkdir %s: %w", filepath.Dir(shimPath), err)
	}
	if err := atomicWriteMode(shimPath, initSsgShimScript, 0o755); err != nil {
		return "", fmt.Errorf("initWriteSsgShimFile: write %s: %w", shimPath, err)
	}
	return shimPath, nil
}

func initRecordSsgBinPath(path string) error {
	if path == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("initRecordSsgBinPath: refusing to record non-absolute path %q", path)
	}
	if err := os.MkdirAll(config.Dir(), 0o755); err != nil {
		return fmt.Errorf("initRecordSsgBinPath: mkdir %s: %w", config.Dir(), err)
	}
	if err := atomicWrite(config.Path("ssg-bin-path"), path+"\n"); err != nil {
		return fmt.Errorf("initRecordSsgBinPath: write marker: %w", err)
	}
	return nil
}

func InitRecordVerifiedSsgBinPath(verifiedNewBinPath string) error {
	fi, err := os.Stat(verifiedNewBinPath)
	if err != nil {
		return fmt.Errorf("InitRecordVerifiedSsgBinPath: cannot stat %q: %w", verifiedNewBinPath, err)
	}
	if fi.IsDir() {
		return fmt.Errorf("InitRecordVerifiedSsgBinPath: %q is a directory, not a binary", verifiedNewBinPath)
	}
	return initRecordSsgBinPath(verifiedNewBinPath)
}

func initRefreshSsgShim() {
	if runtime.GOOS == "windows" {
		return
	}
	if bin := config.SSGBinary(); bin != "" && bin != "ssg" && filepath.IsAbs(bin) {
		if err := initRecordSsgBinPath(bin); err != nil {
			fmt.Fprintf(os.Stderr, "[ssg] warning: failed to record ssg-bin-path marker: %v\n", err)
		}
	}
	if _, err := initWriteSsgShimFile(); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] warning: failed to install ssg shim: %v\n", err)
	}
}

var initStorePathVersionSegmentRe = lazyRe(`[\\/]\d+\.\d+\.\d+[\\/]`)

var initStorePathMarkerRe = lazyRe(`(?i)[\\/](\.pnpm|Cellar)[\\/]`)

func initIsStorePath(bin string) bool {
	if bin == "" {
		return false
	}
	return initStorePathVersionSegmentRe().MatchString(bin) || initStorePathMarkerRe().MatchString(bin)
}

func initStableBinPointerPath() string {
	if runtime.GOOS == "windows" {
		return config.Path("bin", "ssg-pinned.cmd")
	}
	return config.Path("bin", "ssg-pinned")
}

func initEnsureStableBinPointer(target string) (string, error) {
	pointer := initStableBinPointerPath()
	if err := os.MkdirAll(filepath.Dir(pointer), 0o755); err != nil {
		return "", fmt.Errorf("initEnsureStableBinPointer: mkdir %s: %w", filepath.Dir(pointer), err)
	}
	if runtime.GOOS == "windows" {
		content := "@" + initQuoteWindowsPath(target) + " %*\r\n"
		if err := atomicWrite(pointer, content); err != nil {
			return "", fmt.Errorf("initEnsureStableBinPointer: write %s: %w", pointer, err)
		}
		return pointer, nil
	}
	if existing, err := os.Readlink(pointer); err == nil && existing == target {
		return pointer, nil
	}
	_ = os.Remove(pointer)
	if err := os.Symlink(target, pointer); err != nil {
		return "", fmt.Errorf("initEnsureStableBinPointer: symlink %s -> %s: %w", pointer, target, err)
	}
	return pointer, nil
}

func initClaudeCodeHookCommand(event string) string {
	if w := initResolveWindowlessHookBinary(); w != "" {
		return initQuoteShellPath(w) + " hook " + event
	}
	if runtime.GOOS != "windows" {
		if shimPath, err := initWriteSsgShimFile(); err == nil && shimPath != "" {
			return initQuoteShellPath(shimPath) + " hook " + event
		}
	}
	bin := config.SSGBinary()
	if bin != "" && bin != "ssg" {
		if initIsStorePath(bin) {
			if stable, err := initEnsureStableBinPointer(bin); err == nil && stable != "" {
				return initQuoteShellPath(stable) + " hook " + event
			}
		}
		return initQuoteShellPath(bin) + " hook " + event
	}
	return fmt.Sprintf("ssg hook %s", event)
}

func initQuoteShellPath(p string) string {
	return initQuoteShellPathFor(p, runtime.GOOS == "windows")
}

func initQuoteShellPathFor(p string, windows bool) string {
	if windows {
		return initQuoteWindowsPath(p)
	}
	return codexPosixQuote(p)
}

func initQuoteWindowsPath(p string) string {
	return "\"" + strings.ReplaceAll(p, "\"", "\\\"") + "\""
}

func initBuildClaudeCodeSettings(enabled map[string]bool) string {
	enabled = initWithFailureToggle(enabled)
	isEnabled := func(eventKey string) bool {
		return enabled == nil || enabled[eventKey]
	}

	hooks := map[string]any{}
	for _, ev := range initClaudeSettingsEvents(enabled) {
		if !isEnabled(ev.EventKey) {
			continue
		}
		cmd := initClaudeCodeHookCommand(ev.Event)
		inner := []any{map[string]any{"type": "command", "command": cmd}}
		if initHookEventHasMatcher(ev.EventKey) {
			hooks[ev.EventKey] = []any{map[string]any{"matcher": "", "hooks": inner}}
		} else {
			hooks[ev.EventKey] = []any{map[string]any{"hooks": inner}}
		}
	}

	doc := map[string]any{
		"permissions": map[string]any{
			"defaultMode": initClaudeCodePermissions.DefaultMode,
			"allow":       initClaudeCodePermissions.Allow,
			"deny":        initClaudeCodePermissions.Deny,
		},
		"hooks": hooks,
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return string(b) + "\n"
}

func initIsSsgHookCommandFor(cmd, event string) bool {
	if cmd == "" {
		return false
	}
	if strings.Contains(cmd, "hook "+event) {
		return true
	}
	if event == "eval" && strings.Contains(cmd, "ssg-check.sh") {
		return true
	}
	if event == "health" && strings.Contains(cmd, "ssg-health.sh") {
		return true
	}
	if event == "eval" && strings.HasPrefix(cmd, "sh -c") && strings.Contains(cmd, "ssg-hook-fast") {
		return true
	}
	return false
}

func initHookCommandBinary(cmd string) string {
	t := strings.TrimLeft(cmd, " \t")
	if strings.HasPrefix(t, "'") {
		return initSingleQuotedProgram(t)
	}
	if strings.HasPrefix(t, "\"") {
		end := strings.Index(t[1:], "\"")
		if end > 0 {
			return t[1 : 1+end]
		}
		return ""
	}
	if sp := strings.IndexByte(t, ' '); sp > 0 {
		return t[:sp]
	}
	return t
}

func initSingleQuotedProgram(t string) string {
	var b strings.Builder
	for i := 0; i < len(t); {
		switch ch := t[i]; ch {
		case '\'', '"':
			end := strings.IndexByte(t[i+1:], ch)
			if end < 0 {
				return ""
			}
			b.WriteString(t[i+1 : i+1+end])
			i += end + 2
		case ' ', '\t':
			return b.String()
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return b.String()
}

func initIsForeignOrStaleHookCommand(cmd string) bool {
	if cmd == "" {
		return false
	}
	bin := initHookCommandBinary(cmd)
	if bin == "" {
		return false
	}
	if !strings.Contains(bin, "/") && !strings.Contains(bin, "\\") {
		return false
	}
	if _, err := os.Stat(bin); err != nil {
		return true
	}
	return false
}

func initClaudePortableHookCommand(event string) string {
	return antigravityPortableShimQuoted + " hook " + event
}

func initIsClaudePortableHook(cmd, event string) bool {
	return cmd == initClaudePortableHookCommand(event)
}

func initClaudePortableHookKept(cmd, event string) bool {
	return initIsClaudePortableHook(cmd, event) && antigravityShimUsable()
}

func initRequoteDoubleQuotedProgram(cmd string) (string, bool) {
	return initRequoteDoubleQuotedProgramFor(cmd, runtime.GOOS == "windows")
}

func initRequoteDoubleQuotedProgramFor(cmd string, windows bool) (string, bool) {
	if windows || !strings.HasPrefix(cmd, "\"") {
		return "", false
	}
	p, rest, end := initScanDoubleQuotedProgram(cmd)
	if !initDoubleQuotedProgramOK(p, rest, end) {
		return "", false
	}
	return codexPosixQuote(p) + rest, true
}

func initScanDoubleQuotedProgram(cmd string) (p, rest string, end int) {
	var path strings.Builder
	end = -1
	for i := 1; i < len(cmd); i++ {
		switch {
		case cmd[i] == '\\' && i+1 < len(cmd) && cmd[i+1] == '"':
			path.WriteByte('"')
			i++
		case cmd[i] == '"':
			end = i
		default:
			path.WriteByte(cmd[i])
		}
		if end >= 0 {
			break
		}
	}
	p, rest = path.String(), ""
	if end >= 0 {
		rest = cmd[end+1:]
	}
	return p, rest, end
}

func initDoubleQuotedProgramOK(p, rest string, end int) bool {
	switch {
	case end < 0, !strings.HasPrefix(p, "/"), strings.Contains(p, "\\"):
		return false
	case rest != "" && rest[0] != ' ' && rest[0] != '\t':
		return false
	case strings.ContainsAny(p, "$`"):
		return initLiteralFileIsRegular(p)
	}
	return true
}

func initLiteralFileIsRegular(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func initShouldMigrateHookCommand(cmd, command string, ev initClaudeHookEvent) bool {
	if cmd == command {
		return false
	}

	isForeignStale := initIsForeignOrStaleHookCommand(cmd) && !initClaudePortableHookKept(cmd, ev.Event)

	isStaleStorePath := initIsStorePath(initHookCommandBinary(cmd))

	return initIsLegacyHookShim(cmd, ev.EventKey) || initIsWindowsHookMigration(cmd, command, ev.Event) ||
		isForeignStale || isStaleStorePath
}

func initIsLegacyHookShim(cmd, eventKey string) bool {
	switch eventKey {
	case "PreToolUse":
		return strings.Contains(cmd, "ssg-check.sh") ||
			strings.Contains(cmd, "ssg-hook-fast") ||
			strings.HasPrefix(cmd, "sh -c")
	case "UserPromptSubmit":
		return strings.Contains(cmd, "ssg-health.sh")
	}
	return false
}

func initIsWindowsHookMigration(cmd, command, event string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	isStaleHookw := strings.Contains(cmd, "ssg-hookw")
	isBareWithSibling := cmd == "ssg hook "+event
	isUpgradeableToHookw := strings.Contains(command, "ssg-hookw") && !strings.Contains(cmd, "ssg-hookw")
	return isStaleHookw || isBareWithSibling || isUpgradeableToHookw
}

func initPruneDisabledHooks(settings map[string]any, enabled map[string]bool) bool {
	if enabled == nil {
		return false
	}
	hooksAny, ok := settings["hooks"].(map[string]any)
	if !ok || hooksAny == nil {
		return false
	}
	changed := false
	for _, ev := range initClaudeHookEventsWithFailure() {
		if enabled[ev.EventKey] {
			continue
		}
		entriesAny, ok := hooksAny[ev.EventKey].([]any)
		if !ok {
			continue
		}
		kept, dropped := initPruneEventEntries(entriesAny, ev.Event)
		changed = changed || dropped
		if len(kept) == 0 {
			delete(hooksAny, ev.EventKey)
		} else {
			hooksAny[ev.EventKey] = kept
		}
	}
	return changed
}

func initPruneEventEntries(entries []any, event string) ([]any, bool) {
	kept := make([]any, 0, len(entries))
	dropped := false
	for _, e := range entries {
		entry, ok := e.(map[string]any)
		if !ok {
			kept = append(kept, e)
			continue
		}
		inner, ok := entry["hooks"].([]any)
		if !ok {
			kept = append(kept, e)
			continue
		}
		newInner := make([]any, 0, len(inner))
		for _, h := range inner {
			if initIsSsgHookEntry(h, event) {
				dropped = true
				continue
			}
			newInner = append(newInner, h)
		}
		if len(newInner) == 0 {
			continue
		}
		entry["hooks"] = newInner
		kept = append(kept, entry)
	}
	return kept, dropped
}

func initIsSsgHookEntry(h any, event string) bool {
	hm, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, _ := hm["command"].(string)
	return initIsSsgHookCommandFor(cmd, event)
}

func initMergePermissions(settings map[string]any) bool {
	perms, ok := settings["permissions"].(map[string]any)
	if !ok || perms == nil {
		perms = map[string]any{"allow": []any{}, "deny": []any{}}
		settings["permissions"] = perms
	}
	allow := initToStringSlice(perms["allow"])
	deny := initToStringSlice(perms["deny"])

	changed := false
	for _, entry := range initClaudeCodePermissions.Allow {
		if !initContains(allow, entry) {
			allow = append(allow, entry)
			changed = true
		}
	}
	for _, entry := range initClaudeCodePermissions.Deny {
		if !initContains(deny, entry) {
			deny = append(deny, entry)
			changed = true
		}
	}
	perms["allow"] = initToAnySlice(allow)
	perms["deny"] = initToAnySlice(deny)

	if _, has := perms["defaultMode"].(string); !has {
		perms["defaultMode"] = initClaudeCodePermissions.DefaultMode
		changed = true
	}

	if _, has := settings["defaultMode"]; has {
		delete(settings, "defaultMode")
		changed = true
	}
	return changed
}

func initDisableLegacyClaudePlugin(settings map[string]any) bool {
	plugins, ok := settings["enabledPlugins"].(map[string]any)
	if !ok {
		return false
	}
	if on, _ := plugins[codexKnownPluginID].(bool); !on {
		return false
	}
	plugins[codexKnownPluginID] = false
	return true
}

func initPatchSettingsFile(settingsPath string, enabled map[string]bool) error {
	settings, ok := initReadSettingsForPatch(settingsPath)
	if !ok {
		return nil
	}

	enabled = initWithFailureToggle(enabled)

	dirty := initPruneDisabledHooks(settings, enabled)

	hooks, hooksOK := settings["hooks"].(map[string]any)
	if !hooksOK || hooks == nil {
		hooks = map[string]any{}
		settings["hooks"] = hooks
	}

	for _, ev := range initClaudeSettingsEvents(enabled) {
		if initPatchHookEvent(settingsPath, hooks, ev, enabled) {
			dirty = true
		}
	}

	if initMergePermissions(settings) {
		dirty = true
	}

	pluginOff := initDisableLegacyClaudePlugin(settings)
	if pluginOff {
		dirty = true
	}

	return initFinishSettingsPatch(settingsPath, settings, dirty, pluginOff)
}

func initReadSettingsForPatch(settingsPath string) (map[string]any, bool) {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not read %s — skipping patch. Re-run ssg init to repair.\n", settingsPath)
		return nil, false
	}
	var settings map[string]any
	if jErr := json.Unmarshal(data, &settings); jErr != nil || settings == nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not parse %s — skipping patch. Re-run ssg init to repair.\n", settingsPath)
		return nil, false
	}
	return settings, true
}

func initPatchHookEvent(settingsPath string, hooks map[string]any, ev initClaudeHookEvent, enabled map[string]bool) bool {
	command := initClaudeCodeHookCommand(ev.Event)
	hasMatcher := initHookEventHasMatcher(ev.EventKey)
	fixesMatcher := initHookEventFixesMatcher(ev.EventKey)

	entries, _ := hooks[ev.EventKey].([]any)

	found, dirty := initPatchExistingEntries(settingsPath, entries, ev, command, fixesMatcher)

	if !found && (enabled == nil || enabled[ev.EventKey]) {
		inner := []any{map[string]any{"type": "command", "command": command}}
		var newEntry map[string]any
		if hasMatcher {
			newEntry = map[string]any{"matcher": "", "hooks": inner}
		} else {
			newEntry = map[string]any{"hooks": inner}
		}
		entries = append(entries, newEntry)
		dirty = true
	}
	if len(entries) > 0 {
		hooks[ev.EventKey] = entries
	}
	return dirty
}

func initPatchExistingEntries(settingsPath string, entries []any, ev initClaudeHookEvent, command string, fixesMatcher bool) (found, dirty bool) {
	for _, e := range entries {
		entry, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if fixesMatcher {
			if m, present := entry["matcher"]; !present || m != "" {
				entry["matcher"] = ""
				dirty = true
			}
		}
		inner, ok := entry["hooks"].([]any)
		if !ok {
			continue
		}
		innerFound, innerDirty := initPatchInnerHooks(settingsPath, inner, ev, command)
		found = found || innerFound
		dirty = dirty || innerDirty
	}
	return found, dirty
}

func initPatchInnerHooks(settingsPath string, inner []any, ev initClaudeHookEvent, command string) (found, dirty bool) {
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := hm["command"].(string)
		if !initIsSsgHookCommandFor(cmd, ev.Event) {
			continue
		}
		found = true
		if staleBin := initHookCommandBinary(cmd); initIsStorePath(staleBin) {
			fmt.Fprintf(os.Stderr,
				"[ssg] %s: the %s hook points at a package-manager store path (%s) that goes stale on upgrade — re-run `ssg init` after every `ssg update` to keep it pinned.\n",
				settingsPath, ev.EventKey, staleBin)
		}
		if initMigrateHookCommand(settingsPath, hm, cmd, command, ev) {
			dirty = true
		}
	}
	return found, dirty
}

func initMigrateHookCommand(settingsPath string, hm map[string]any, cmd, command string, ev initClaudeHookEvent) bool {
	if initShouldMigrateHookCommand(cmd, command, ev) {
		if initIsClaudePortableHook(cmd, ev.Event) {
			cursorNoteHostPinned(settingsPath, ev.EventKey+" hook", cursorHomeUnusableReason(".sigmashake/bin/ssg"))
		}
		hm["command"] = command
		return true
	}
	if requoted, ok := initRequoteDoubleQuotedProgram(cmd); ok {
		hm["command"] = requoted
		return true
	}
	return false
}

func initFinishSettingsPatch(settingsPath string, settings map[string]any, dirty, pluginOff bool) error {
	if !dirty {
		fmt.Fprintf(os.Stderr, "[ssg] Verified %s (no changes needed)\n", settingsPath)
		return nil
	}
	b, mErr := json.MarshalIndent(settings, "", "  ")
	if mErr != nil {
		return mErr
	}
	if wErr := atomicWrite(settingsPath, string(b)+"\n"); wErr != nil {
		return wErr
	}
	if pluginOff {
		fmt.Fprintf(os.Stderr, "[ssg] Turned off the old Claude Code plugin %s. Native SSG hooks replace it.\n", codexKnownPluginID)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ┌─ %s patched ──────────────────────────────\n", settingsPath)
	fmt.Fprint(os.Stderr, "[ssg] └──────────────────────────────────────────────────────────\n")
	return nil
}

func initToStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func initToAnySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func initContains(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

func newSetupCmd() *cobra.Command {
	f := &initFlags{}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "First-run setup — scaffold .sigmashake/ and wire AI agent hooks (alias: ssg init)",
		Long: "First-run setup. Scaffolds .sigmashake/, writes starter security rules, and\n" +
			"wires the governance hook into every detected AI client (Claude Code, Cursor,\n" +
			"Codex, Antigravity …). Identical to `ssg init`.\n\n" +
			"Accepts all ssg init flags (--dry-run, --yes / -y, --client, --project-only, etc.).",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f.hooksExplicit = cmd.Flags().Changed("hooks")
			f.mcpToolsExplicit = cmd.Flags().Changed("mcp-tools")
			return runInit(args, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.client, "client", "", "Install a single adapter only ('all' = every adapter)")
	fl.StringVar(&f.profile, "profile", "", "Starting posture: 'observe' (watch, log-only — nothing blocked) or 'guarded' (default enforcement)")
	fl.BoolVar(&f.global, "global", false, "Write permissions + hooks to ~/.claude/settings.json (no scaffold)")
	fl.BoolVar(&f.smart, "smart", false, "Detect project stack and auto-install Hub rulesets (standalone)")
	fl.BoolVar(&f.dryRun, "dry-run", false, "Show the plan without writing")
	fl.BoolVar(&f.jsonOut, "json", false, "Emit the InitPlan as JSON")
	fl.BoolVarP(&f.yes, "yes", "y", false, "Skip confirmation")
	fl.BoolVar(&f.projectOnly, "project-only", false, "Scope the hook to the current directory instead of global")
	fl.BoolVar(&f.noRules, "no-rules", false, "Scaffold with zero active rules")
	fl.BoolVar(&f.noSelfProtect, "no-self-protection", false, "Skip the self-preservation.rules safety floor")
	fl.BoolVar(&f.noSmart, "no-smart", false, "Skip smart Hub detection")
	fl.BoolVar(&f.noAutostart, "no-autostart", false, "Skip OS autostart registration")
	fl.BoolVar(&f.noDevkit, "no-devkit", false, "Skip the devkit install (the developer tools for AI agents)")
	fl.BoolVar(&f.noAgentkit, "no-agentkit", false, "Skip the agent starter pack (CLAUDE.md, /mono skill, project memory index)")
	fl.BoolVar(&f.resetDB, "reset-db", false, "Delete the rules DB before scaffolding")
	fl.BoolVar(&f.force, "force", false, "Overwrite existing starter files to reset them to starters (backs up first); alias: --overwrite")
	fl.BoolVar(&f.force, "overwrite", false, "Alias for --force")
	fl.StringVar(&f.hooks, "hooks", "", "Comma-separated hook IDs to enable ('none' = all off)")
	fl.StringVar(&f.mcpTools, "mcp-tools", "", "Comma-separated MCP tool groups")
	fl.BoolVar(&f.acceptTerms, "accept-terms", false, "Accepted for compatibility. It does nothing: ssg is open source (Apache-2.0) and free, and init asks for no acceptance")
	fl.StringVar(&f.home, "home", "", "Portable data-home directory (default ~/.sigmashake). Sets SIGMASHAKE_HOME for this run and persists dataHome in wizard.json")
	fl.StringVar(&f.home, "data-dir", "", "Alias for --home")
	return cmd
}

func initReadJSONObjectOrEmpty(path string) map[string]any {
	if data, rErr := os.ReadFile(path); rErr == nil {
		var parsed map[string]any
		if json.Unmarshal(data, &parsed) == nil && parsed != nil {
			return parsed
		}
	}
	return map[string]any{}
}
