package terminal

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/pathfix"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type ResumeStrategy string

const (
	ResumeNone     ResumeStrategy = "none"
	ResumePreset   ResumeStrategy = "preset"
	ResumeLast     ResumeStrategy = "last"
	ResumeDiscover ResumeStrategy = "discover"
)

//goperf:ignore GP001 wire key order
type Agent struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Bin    string `json:"bin"`
	Launch string `json:"launch"`

	ResumeStrategy   ResumeStrategy                                                               `json:"resumeStrategy,omitempty"`
	PresetFlag       string                                                                       `json:"-"`
	ResumeFlag       string                                                                       `json:"-"`
	LastResumeLaunch string                                                                       `json:"-"`
	RestoreLaunch    string                                                                       `json:"-"`
	discover         func(cwd string, since time.Time, taken func(id string) bool) (string, bool) `json:"-"`
	validateID       func(id string) bool                                                         `json:"-"`
	PositionalPrompt bool                                                                         `json:"-"`
	HostedInference  bool                                                                         `json:"-"`
	HostedEnv        map[string]string                                                            `json:"-"`
	serveSettings    bool
}

type AgentStatus struct {
	Agent
	Available bool `json:"available"`
}

const ClaudeRemoteControlFlag = "--remote-control"

func WithRemoteControlName(f ShellFamily, launch, name string) string {
	if name == "" {
		return launch
	}
	return strings.Replace(launch, ClaudeRemoteControlFlag, ClaudeRemoteControlFlag+" "+QuoteForShell(f, name), 1)
}

const envClaudeRemoteControl = "SSG_CLAUDE_REMOTE_CONTROL"

var claudeHelpTimeout = 3 * time.Second

const claudeHelpWaitDelay = 500 * time.Millisecond

var claudeHelpProbe = func() (string, error) {
	path, err := lookPath("claude")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), claudeHelpTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--help")
	winhide.Hide(cmd)
	cmd.WaitDelay = claudeHelpWaitDelay
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if len(out) > 0 {
		return string(out), nil
	}
	return "", err
}

var (
	claudeRCMu     sync.Mutex
	claudeRCKnown  bool
	claudeRCResult bool
	claudeRCWarned bool
)

func ClaudeRemoteControlSupported() bool {
	switch os.Getenv(envClaudeRemoteControl) {
	case "1":
		return true
	case "0":
		return false
	}
	claudeRCMu.Lock()
	defer claudeRCMu.Unlock()
	if claudeRCKnown {
		return claudeRCResult
	}
	out, err := claudeHelpProbe()
	if errors.Is(err, exec.ErrNotFound) {
		return false
	}
	if err != nil && !strings.Contains(out, ClaudeRemoteControlFlag) {
		if !claudeRCWarned {
			claudeRCWarned = true
			log.Printf("[terminal] claude --help probe failed (%v): launching without Remote Control, will retry", err)
		}
		return false
	}
	claudeRCKnown = true
	claudeRCResult = strings.Contains(out, ClaudeRemoteControlFlag)
	if !claudeRCResult {
		log.Printf("[terminal] claude does not support %s (the help text does not list the flag): sessions start without Remote Control",
			ClaudeRemoteControlFlag)
	}
	return claudeRCResult
}

func WarmClaudeRemoteControlProbe() { go ClaudeRemoteControlSupported() }

func withRuntimeLaunch(a Agent) Agent {
	if a.ID == claudeAgentID && !ClaudeRemoteControlSupported() {
		a.Launch = strings.Join(strings.Fields(strings.Replace(a.Launch, ClaudeRemoteControlFlag, "", 1)), " ")
	}
	if a.ID == claudeAgentID {
		a.Launch = claudeLaunchWithAdvisor(claudeLaunchWithMod(a.Launch))
	}
	return a
}

var knownAgents = []Agent{
	{
		ID: "claude", Label: "Claude Code", Bin: "claude", Launch: "claude " + ClaudeRemoteControlFlag,
		ResumeStrategy: ResumePreset, PresetFlag: "--session-id", ResumeFlag: "--resume",
		PositionalPrompt: true,
	},
	{
		ID: "codex", Label: "Codex", Bin: "codex", Launch: "codex --model gpt-5.3-codex-spark",
		ResumeStrategy: ResumeDiscover, RestoreLaunch: "codex resume --model gpt-5.3-codex-spark",
		LastResumeLaunch: "codex resume --last", discover: discoverCodexSessionID,
		PositionalPrompt: true,
	},
	{
		ID: "aider", Label: "Aider", Bin: "aider", Launch: "aider",
		ResumeStrategy: ResumeNone,
	},
	{
		ID: "opencode", Label: "OpenCode", Bin: "opencode", Launch: "opencode",
		ResumeStrategy: ResumeDiscover, RestoreLaunch: "opencode -s",
		LastResumeLaunch: "opencode -c", discover: discoverOpenCodeSessionID, validateID: isOpenCodeSessionID,
	},
	{
		ID: "cursor-agent", Label: "Cursor Agent", Bin: "cursor-agent", Launch: "cursor-agent",
		ResumeStrategy: ResumeLast, LastResumeLaunch: "cursor-agent --continue",
		PositionalPrompt: true,
	},
	{
		ID: "pi", Label: "Pi Agent", Bin: "pi", Launch: "pi",
		ResumeStrategy: ResumePreset, PresetFlag: "--session-id", ResumeFlag: "--session-id",
	},
	{
		ID: "grok", Label: "Grok", Bin: "grok", Launch: "grok",
		ResumeStrategy: ResumePreset, PresetFlag: "--session-id", ResumeFlag: "--resume",
	},
	{
		ID: geminiAgentID, Label: "Gemini (Vertex AI)", Bin: "gemini", Launch: "gemini --approval-mode default",
		ResumeStrategy: ResumeLast, LastResumeLaunch: "gemini --approval-mode default --resume latest",
		PositionalPrompt: true,
	},
}

func KnownAgents() []Agent {
	out := make([]Agent, len(knownAgents))
	for i, a := range knownAgents {
		out[i] = withRuntimeLaunch(a)
	}
	return out
}

func DetectAgents() []AgentStatus {
	agents := KnownAgents()
	out := make([]AgentStatus, len(agents))
	for i, a := range agents {
		_, err := lookPath(a.Bin)
		out[i] = AgentStatus{Agent: a, Available: err == nil}
	}
	return out
}

func AgentByID(id string) (Agent, bool) {
	for _, a := range knownAgents {
		if a.ID == id {
			return withRuntimeLaunch(a), true
		}
	}
	return Agent{}, false
}

var lookPath = func(name string) (string, error) {
	if name == claudeAgentID {
		return pathfix.LookPathHomeFirst(name)
	}
	return pathfix.LookPath(name)
}

var agentSessionIDPattern = lazyRe(`^[0-9a-f-]{36}$`)

func ValidAgentSessionID(id string) bool {
	return agentSessionIDPattern().MatchString(id)
}

var resumeSessionIDPattern = lazyRe(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func NormalizeResumeSessionID(id string) (string, bool) {
	if !resumeSessionIDPattern().MatchString(id) {
		return "", false
	}
	return strings.ToLower(id), true
}

var agentSessionIDRandRead = rand.Read

func NewAgentSessionID() (string, error) {
	var b [16]byte
	if _, err := agentSessionIDRandRead(b[:]); err != nil {
		return "", fmt.Errorf("agentreg: crypto/rand unavailable: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	if !ValidAgentSessionID(id) {
		return "", fmt.Errorf("agentreg: generated session id failed validation: %q", id)
	}
	return id, nil
}

func quoteAgentSessionID(id string) (string, bool) {
	if !ValidAgentSessionID(id) {
		return "", false
	}
	return "'" + id + "'", true
}

func (a Agent) ValidSessionID(id string) bool {
	if a.validateID != nil {
		return a.validateID(id)
	}
	return ValidAgentSessionID(id)
}

func quoteAgentSessionIDFor(a Agent, id string) (string, bool) {
	if !a.ValidSessionID(id) {
		return "", false
	}
	return "'" + id + "'", true
}

func (a Agent) DiscoverSessionID(cwd string, since time.Time, taken func(id string) bool) (string, bool) {
	if a.discover == nil {
		return "", false
	}
	return a.discover(cwd, since, taken)
}

func (a Agent) BuildLaunch(sessionID string) string {
	if a.ResumeStrategy != ResumePreset {
		return a.Launch
	}
	q, ok := quoteAgentSessionID(sessionID)
	if !ok {
		return a.Launch
	}
	return a.Launch + " " + a.PresetFlag + " " + q
}

func (a Agent) BuildRestore(sessionID string, singleOfKind bool) string {
	switch a.ResumeStrategy {
	case ResumePreset:
		q, ok := quoteAgentSessionID(sessionID)
		if !ok {
			return a.Launch
		}
		return a.Launch + " " + a.ResumeFlag + " " + q
	case ResumeDiscover:
		if q, ok := quoteAgentSessionIDFor(a, sessionID); ok {
			return a.RestoreLaunch + " " + q
		}
		if singleOfKind && a.LastResumeLaunch != "" {
			return a.LastResumeLaunch
		}
		return a.Launch
	case ResumeLast:
		if singleOfKind && a.LastResumeLaunch != "" {
			return a.LastResumeLaunch
		}
		return a.Launch
	default:
		return a.Launch
	}
}

func (a Agent) BuildResumeWithPrompt(f ShellFamily, sessionID, prompt string) (string, bool) {
	return a.BuildResumeWithPromptMode(f, sessionID, prompt, "")
}

func (a Agent) BuildResumeWithPromptMode(f ShellFamily, sessionID, prompt, mode string) (string, bool) {
	p, err := cleanClaudeText("prompt", prompt, maxClaudeContinuePromptBytes)
	if err != nil {
		return "", false
	}
	if f == ShellPOSIX && CheckPromptForPOSIXTyping(p) != nil {
		return "", false
	}
	base, ok := a.buildResumeBase(f, sessionID, mode)
	if !ok {
		return "", false
	}
	return base + " " + QuoteForShell(f, p), true
}

func (a Agent) BuildResumeMode(f ShellFamily, sessionID, mode string) (string, bool) {
	return a.buildResumeBase(f, sessionID, mode)
}

func (a Agent) buildResumeBase(f ShellFamily, sessionID, mode string) (string, bool) {
	if a.ResumeStrategy != ResumePreset {
		return "", false
	}
	q, ok := quoteAgentSessionID(sessionID)
	if !ok {
		return "", false
	}
	return a.Launch + " " + a.ResumeFlag + " " + q + a.permissionModeFlag(f, mode), true
}

func (a Agent) permissionModeFlag(f ShellFamily, mode string) string {
	if a.ID != claudeAgentID || !ValidClaudePermissionMode(mode) {
		return ""
	}
	return " " + claudePermissionFlag + " " + QuoteForShell(f, mode)
}

const claudeModelFlag = "--model"

var claudeModelRe = lazyRe(`^claude-[a-z0-9][a-z0-9.-]{2,60}$`)

func ValidClaudeModel(model string) bool {
	switch model {
	case "haiku", "sonnet", "opus":
		return true
	}
	return claudeModelRe().MatchString(model)
}

func (a Agent) WithModel(model string) Agent {
	if a.ID == geminiAgentID {
		return a.withGeminiModel(model)
	}
	if a.ID != claudeAgentID || !ValidClaudeModel(model) {
		return a
	}
	flag := claudeModelFlag + " " + model
	if strings.Contains(a.Launch, ClaudeRemoteControlFlag) {
		a.Launch = strings.Replace(a.Launch, ClaudeRemoteControlFlag, flag+" "+ClaudeRemoteControlFlag, 1)
	} else {
		a.Launch += " " + flag
	}
	return a
}

func (a Agent) BuildLaunchMode(f ShellFamily, sessionID, mode string) string {
	return a.BuildLaunchModeWith(f, sessionID, mode, newSessionDefaultsFor(a))
}

func (a Agent) BuildLaunchModeWith(f ShellFamily, sessionID, mode string, d ClaudeNewSessionDefaults) string {
	if a.ID != claudeAgentID {
		d = ClaudeNewSessionDefaults{}
	}
	return d.envCommand(f, a.buildNewLaunch(f, sessionID, mode, d))
}

func (a Agent) buildNewLaunch(f ShellFamily, sessionID, mode string, d ClaudeNewSessionDefaults) string {
	b, m := d.applyTo(f, a, mode)
	return b.BuildLaunch(sessionID) + b.permissionModeFlag(f, m)
}

func (a Agent) BuildRestoreMode(f ShellFamily, sessionID, mode string) string {
	return a.BuildRestore(sessionID, false) + a.permissionModeFlag(f, mode)
}

const ClaudeForkSessionFlag = "--fork-session"

func (a Agent) BuildForkRestoreMode(f ShellFamily, parentID, newID, mode string) string {
	base := a.BuildRestore(parentID, false)
	if a.ID != claudeAgentID || a.ResumeStrategy != ResumePreset || base == a.Launch {
		return a.BuildRestoreMode(f, parentID, mode)
	}
	out := base + " " + ClaudeForkSessionFlag
	if q, ok := quoteAgentSessionID(newID); ok && newID != parentID {
		out += " " + a.PresetFlag + " " + q
	}
	return out + a.permissionModeFlag(f, mode)
}

type QuotaKind string

const (
	QuotaNone            QuotaKind = ""
	QuotaRateLimited     QuotaKind = "rate_limited"
	QuotaTokensExhausted QuotaKind = "tokens_exhausted"
)

var tokensExhaustedPhrases = []string{
	"you've hit your session limit",
	"you've hit your weekly limit",
	"you've hit your opus limit",
	"you've hit your sonnet limit",
	"claude usage limit reached",
	"usage limit reached",
	"5-hour limit reached",
	"session limit reached",
	"weekly limit reached",
	"credit balance is too low",
	"spend limit reached",
	"insufficient_quota",
	"usage credits required",
	"out of credits",
	"out of tokens",
	"you've hit your team's shared budget",
	"you've hit your channel's monthly spend limit",
	"you've hit your channel's monthly usage limit",
	"you've hit your org's monthly usage limit",
	"you're out of usage credits",
	"your org is out of usage",
	"your seat type doesn't include usage credits",
	"your usage allocation has been disabled by your admin",
}

var modelCreditsPattern = lazyRe(`\b(?:fable|haiku|mythos|opus|sonnet)(?: [^\x{00B7}\n]{1,40})? requires usage credits`)

var modelLimitPattern = lazyRe(`you've (?:hit|reached) your [a-z0-9][a-z0-9 .-]{0,24} limit`)

var rateLimitedPhrases = []string{
	"request rejected (429)",
	"server is temporarily limiting requests",
	"rate_limit_exceeded",
	"too many requests",
	"http 429",
	"(429)",
	"selected model is at capacity",
}

var quotaTriggers = []string{"limit", "credit", "usage", "quota", "token", "budget", "capacity", "429", "too many"}

var quotaTriggerStart = func() (t [256]bool) {
	for _, w := range quotaTriggers {
		t[w[0]] = true
	}
	return t
}()

func quotaTriggerPossible[T ~string | ~[]byte](text T) bool {
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 0x80 {
			if quotaFoldsToASCII(text, i) {
				return true
			}
			continue
		}
		if !quotaTriggerStart[c|0x20] {
			continue
		}
		for _, w := range quotaTriggers {
			if quotaHasFolded(text, i, w) {
				return true
			}
		}
	}
	return false
}

func quotaHasFolded[T ~string | ~[]byte](text T, i int, w string) bool {
	if i+len(w) > len(text) {
		return false
	}
	for k := 0; k < len(w); k++ {
		if text[i+k]|0x20 != w[k] {
			return false
		}
	}
	return true
}

func quotaFoldsToASCII[T ~string | ~[]byte](text T, i int) bool {
	switch text[i] {
	case 0xC4:
		return i+1 < len(text) && text[i+1] == 0xB0
	case 0xE2:
		return i+2 < len(text) && text[i+1] == 0x84 && text[i+2] == 0xAA
	}
	return false
}

func ClassifyProviderQuota(text string) QuotaKind {
	if text == "" {
		return QuotaNone
	}
	normalized := strings.ToLower(strings.ReplaceAll(text, "\u2019", "'"))
	for _, phrase := range tokensExhaustedPhrases {
		if strings.Contains(normalized, phrase) {
			return QuotaTokensExhausted
		}
	}
	if modelLimitPattern().MatchString(normalized) {
		return QuotaTokensExhausted
	}
	if strings.Contains(normalized, " requires usage credits") && modelCreditsPattern().MatchString(normalized) {
		return QuotaTokensExhausted
	}
	for _, phrase := range rateLimitedPhrases {
		if strings.Contains(normalized, phrase) {
			return QuotaRateLimited
		}
	}
	return QuotaNone
}

func FailoverCandidates(fromID string, statuses []AgentStatus) []AgentStatus {
	out := make([]AgentStatus, 0, len(statuses))
	for _, s := range statuses {
		if !s.Available || s.ID == fromID || s.ID == geminiAgentID {
			continue
		}
		out = append(out, s)
	}
	return out
}

func NextFailoverPeer(fromID string, attempted []string, statuses []AgentStatus) (Agent, bool) {
	seen := make(map[string]struct{}, len(attempted))
	for _, id := range attempted {
		seen[id] = struct{}{}
	}
	for _, s := range FailoverCandidates(fromID, statuses) {
		if _, ok := seen[s.ID]; ok {
			continue
		}
		return s.Agent, true
	}
	return Agent{}, false
}
