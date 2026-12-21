package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

type agentHookSpec struct {
	ID    string
	Label string
}

var agentHookCatalog = []agentHookSpec{
	{ID: "PreToolUse", Label: "Pre-tool gate"},
	{ID: "PostToolUse", Label: "Post-tool feed"},
	{ID: "UserPromptSubmit", Label: "Health check"},
	{ID: "SessionStart", Label: "Session start"},
	{ID: "PreCompact", Label: "Pre-compact"},
	{ID: "SessionEnd", Label: "Session end"},
	{ID: "Stop", Label: "Stop marker"},
	{ID: "SubagentStop", Label: "Subagent stop"},
}

var agentMcpToolGroupIDs = []string{"core", "fleet", "onboarding", "orch", "coder"}

var agentMcpServerIDs = []string{"ssg-governance"}

var agentHookApplicability = sync.OnceValue(func() map[string][]string {
	return map[string][]string{
		"claude-code": agentHookIDs(),
		"cursor":      {},
		"copilot":     {},
		"codex":       agentCodexHookIDs(),
		"antigravity": {},
		"pi":          {},
		"aider":       {},
		"opencode":    {},
		"replit":      {},
		"generic":     {},
	}
})

var agentMcpApplicability = sync.OnceValue(func() map[string][]string {
	return map[string][]string{
		"claude-code": {},
		"cursor":      {"ssg-governance"},
		"copilot":     {"ssg-governance"},
		"codex":       {"ssg-governance"},
		"antigravity": {"ssg-governance"},
		"pi":          {"ssg-governance"},
		"aider":       {},
		"opencode":    {"ssg-governance"},
		"replit":      {"ssg-governance"},
		"generic":     {},
	}
})

var agentKnownIDs = []string{
	"claude-code", "cursor", "copilot", "codex", "antigravity", "pi", "generic",
}

func agentHookIDs() []string {
	ids := make([]string, 0, len(agentHookCatalog))
	for _, h := range agentHookCatalog {
		ids = append(ids, h.ID)
	}
	return ids
}

func agentCodexHookIDs() []string {
	all := agentHookIDs()
	out := make([]string, 0, len(all)-1)
	for _, id := range all {
		if id != "SessionEnd" {
			out = append(out, id)
		}
	}
	return out
}

func agentHookLabel(id string) string {
	for _, h := range agentHookCatalog {
		if h.ID == id {
			return h.Label
		}
	}
	return ""
}

func agentHookKnown(id string) bool {
	for _, h := range agentHookCatalog {
		if h.ID == id {
			return true
		}
	}
	return false
}

func agentMcpServerKnown(id string) bool {
	for _, s := range agentMcpServerIDs {
		if s == id {
			return true
		}
	}
	return false
}

func agentMcpToolGroupKnown(id string) bool {
	for _, g := range agentMcpToolGroupIDs {
		if g == id {
			return true
		}
	}
	return false
}

func agentIDKnown(id string) bool {
	for _, a := range agentKnownIDs {
		if a == id {
			return true
		}
	}
	return false
}

type agentMcpServerToggle struct {
	Enabled    bool     `json:"enabled"`
	ToolGroups []string `json:"toolGroups"`
}

type agentToggleStateFile struct {
	Hooks map[string]bool                 `json:"hooks,omitempty"`
	Mcp   map[string]agentMcpServerToggle `json:"mcp,omitempty"`
}

type agentToggleFile struct {
	Version int                             `json:"version"`
	Agents  map[string]agentToggleStateFile `json:"agents"`
}

type agentResolvedToggles struct {
	Hooks map[string]bool
	Mcp   map[string]agentMcpServerToggle
}

func agentGlobalTogglePath() string {
	return config.Path("agent-toggles.json")
}

func agentProjectTogglePath(projectDir string) string {
	return filepath.Join(projectDir, ".sigmashake", "agent-toggles.json")
}

func agentReadToggleFile(path string) *agentToggleFile {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var probe map[string]any
	if json.Unmarshal(raw, &probe) != nil {
		return nil
	}
	versionVal, hasVersion := probe["version"]
	versionNum, isNum := versionVal.(float64)
	if !hasVersion || !isNum || versionNum != 1 {
		return nil
	}
	agentsVal, hasAgents := probe["agents"]
	if !hasAgents {
		return nil
	}
	if _, isObj := agentsVal.(map[string]any); !isObj {
		return nil
	}
	var f agentToggleFile
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	f.Version = 1
	if f.Agents == nil {
		f.Agents = map[string]agentToggleStateFile{}
	}
	return &f
}

func agentLoadResolvedToggles(projectDir string) map[string]agentResolvedToggles {
	globalFile := agentReadToggleFile(agentGlobalTogglePath())
	var projectFile *agentToggleFile
	if projectDir != "" {
		projectFile = agentReadToggleFile(agentProjectTogglePath(projectDir))
	}

	allAgentIDs := agentUnionSortedIDs()

	result := make(map[string]agentResolvedToggles, len(allAgentIDs))
	for _, agentID := range allAgentIDs {
		globalAgent := agentLayerEntry(globalFile, agentID)
		projectAgent := agentLayerEntry(projectFile, agentID)
		result[agentID] = agentResolvedToggles{
			Hooks: agentResolveHookLayers(agentID, projectAgent, globalAgent),
			Mcp:   agentResolveMcpLayers(agentID, projectAgent, globalAgent),
		}
	}
	return result
}

func agentUnionSortedIDs() []string {
	agentIDSet := map[string]bool{}
	for id := range agentHookApplicability() {
		agentIDSet[id] = true
	}
	for id := range agentMcpApplicability() {
		agentIDSet[id] = true
	}
	allAgentIDs := make([]string, 0, len(agentIDSet))
	for id := range agentIDSet {
		allAgentIDs = append(allAgentIDs, id)
	}
	sort.Strings(allAgentIDs)
	return allAgentIDs
}

func agentLayerEntry(file *agentToggleFile, agentID string) *agentToggleStateFile {
	if file == nil {
		return nil
	}
	if a, ok := file.Agents[agentID]; ok {
		return &a
	}
	return nil
}

func agentResolveHookLayers(agentID string, projectAgent, globalAgent *agentToggleStateFile) map[string]bool {
	hooks := map[string]bool{}
	applicableHooks := agentHookApplicability()[agentID]
	for _, hookID := range applicableHooks {
		pVal, pOK := agentHookVal(projectAgent, hookID)
		gVal, gOK := agentHookVal(globalAgent, hookID)
		switch {
		case pOK:
			hooks[hookID] = pVal
		case gOK:
			hooks[hookID] = gVal
		default:
			hooks[hookID] = true
		}
	}
	return hooks
}

func agentResolveMcpLayers(agentID string, projectAgent, globalAgent *agentToggleStateFile) map[string]agentMcpServerToggle {
	mcp := map[string]agentMcpServerToggle{}
	applicableMcp := agentMcpApplicability()[agentID]
	for _, serverID := range applicableMcp {
		pMcp := agentMcpVal(projectAgent, serverID)
		gMcp := agentMcpVal(globalAgent, serverID)
		enabled := true
		if pMcp != nil {
			enabled = pMcp.Enabled
		} else if gMcp != nil {
			enabled = gMcp.Enabled
		}
		mcp[serverID] = agentMcpServerToggle{Enabled: enabled, ToolGroups: agentMcpPickToolGroups(pMcp, gMcp)}
	}
	return mcp
}

func agentMcpPickToolGroups(pMcp, gMcp *agentMcpServerToggle) []string {
	if pMcp != nil && pMcp.ToolGroups != nil {
		return pMcp.ToolGroups
	}
	if gMcp != nil && gMcp.ToolGroups != nil {
		return gMcp.ToolGroups
	}
	return []string{"core"}
}

func agentHookVal(agent *agentToggleStateFile, hookID string) (bool, bool) {
	if agent == nil || agent.Hooks == nil {
		return false, false
	}
	v, ok := agent.Hooks[hookID]
	return v, ok
}

func agentMcpVal(agent *agentToggleStateFile, serverID string) *agentMcpServerToggle {
	if agent == nil || agent.Mcp == nil {
		return nil
	}
	if v, ok := agent.Mcp[serverID]; ok {
		return &v
	}
	return nil
}

func agentLoadSingle(agentID, projectDir string) agentResolvedToggles {
	all := agentLoadResolvedToggles(projectDir)
	if r, ok := all[agentID]; ok {
		return r
	}
	return agentResolvedToggles{Hooks: map[string]bool{}, Mcp: map[string]agentMcpServerToggle{}}
}

type agentToggleScope string

const (
	agentScopeGlobal  agentToggleScope = "global"
	agentScopeProject agentToggleScope = "project"
)

type agentMcpChangePatch struct {
	Enabled    *bool
	ToolGroups []string
}

type agentSaveChanges struct {
	Hooks map[string]bool
	Mcp   map[string]agentMcpChangePatch
}

func agentSaveToggles(agentID string, changes agentSaveChanges, projectDir string, scope agentToggleScope) error {
	var filePath string
	if scope == agentScopeProject && projectDir != "" {
		filePath = agentProjectTogglePath(projectDir)
	} else {
		filePath = agentGlobalTogglePath()
	}

	existing := agentReadToggleFile(filePath)
	if existing == nil {
		existing = &agentToggleFile{Version: 1, Agents: map[string]agentToggleStateFile{}}
	}

	entry := existing.Agents[agentID]
	agentMergeHookChanges(&entry, changes.Hooks)
	agentMergeMcpChanges(&entry, changes.Mcp)
	existing.Agents[agentID] = entry

	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return fmt.Errorf("agent toggle: create toggle dir: %w", err)
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("agent toggle: encode toggle file: %w", err)
	}
	if err := atomicWrite(filePath, string(data)+"\n"); err != nil {
		return fmt.Errorf("agent toggle: write toggle file: %w", err)
	}
	return nil
}

func agentMergeHookChanges(entry *agentToggleStateFile, hooks map[string]bool) {
	if hooks == nil {
		return
	}
	if entry.Hooks == nil {
		entry.Hooks = map[string]bool{}
	}
	for id, v := range hooks {
		entry.Hooks[id] = v
	}
}

func agentMergeMcpChanges(entry *agentToggleStateFile, mcp map[string]agentMcpChangePatch) {
	if mcp == nil {
		return
	}
	if entry.Mcp == nil {
		entry.Mcp = map[string]agentMcpServerToggle{}
	}
	for serverID, patch := range mcp {
		current, ok := entry.Mcp[serverID]
		if !ok {
			current = agentMcpServerToggle{Enabled: true, ToolGroups: []string{"core"}}
		}
		if patch.Enabled != nil {
			current.Enabled = *patch.Enabled
		}
		if patch.ToolGroups != nil {
			current.ToolGroups = patch.ToolGroups
		}
		entry.Mcp[serverID] = current
	}
}

func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Manage per-agent hook/MCP toggles",
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			sub := ""
			if len(args) > 0 {
				sub = args[0]
			}
			fmt.Fprintf(os.Stderr, "[ssg] Unknown agent subcommand: %s\n", sub)
			fmt.Fprintln(os.Stderr, "[ssg] Available: ssg agent toggle <agent-id> [options]")
			return errSilentFail
		},
	}
	cmd.AddCommand(newAgentToggleCmd())
	return cmd
}

type errSilentFailType struct{}

func (errSilentFailType) Error() string { return "" }

var errSilentFail error = errSilentFailType{}

func newAgentToggleCmd() *cobra.Command {
	var hookFlags []string
	var mcpFlags []string
	var mcpTools string
	var scopeFlag string
	var listMode bool
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:                   "toggle [agent-id]",
		Short:                 "Toggle hooks/MCP servers for one agent adapter",
		Args:                  cobra.ArbitraryArgs,
		DisableFlagsInUseLine: true,
		RunE: func(_ *cobra.Command, args []string) error {
			return runAgentToggle(args, hookFlags, mcpFlags, mcpTools, scopeFlag, listMode, jsonOutput)
		},
	}
	cmd.SetHelpFunc(func(_ *cobra.Command, _ []string) {
		printAgentToggleHelp()
	})
	f := cmd.Flags()
	f.StringArrayVar(&hookFlags, "hook", nil, "toggle a specific hook event (may be repeated): EventId=on|off")
	f.StringArrayVar(&mcpFlags, "mcp", nil, "toggle an MCP server (may be repeated): server-id=on|off")
	f.StringVar(&mcpTools, "mcp-tools", "", "set active MCP tool groups (csv, e.g. core,fleet)")
	f.StringVar(&scopeFlag, "scope", "", "which toggle file to write: global|project (default: project if in repo)")
	f.BoolVar(&listMode, "list", false, "show current resolved toggle state for this agent")
	f.BoolVar(&jsonOutput, "json", false, "output as JSON (for tooling / wizard)")
	return cmd
}

func printAgentToggleHelp() {
	fmt.Fprintln(os.Stderr, "Usage: ssg agent toggle <agent-id> [options]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Options:")
	fmt.Fprintln(os.Stderr, "  --hook=<EventId>=on|off   Toggle a specific hook event (may be repeated)")
	fmt.Fprintln(os.Stderr, "  --mcp=<server-id>=on|off  Toggle an MCP server (may be repeated)")
	fmt.Fprintln(os.Stderr, "  --mcp-tools=<csv>         Set active MCP tool groups (e.g. core,fleet)")
	fmt.Fprintln(os.Stderr, "  --scope=global|project    Which toggle file to write (default: project if in repo)")
	fmt.Fprintln(os.Stderr, "  --list                    Show current resolved toggle state for this agent")
	fmt.Fprintln(os.Stderr, "  --json                    Output as JSON (for tooling / wizard)")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintf(os.Stderr, "Agents: %s\n", strings.Join(agentKnownIDs, ", "))
	fmt.Fprintf(os.Stderr, "Hook IDs: %s\n", strings.Join(agentHookIDs(), ", "))
	fmt.Fprintf(os.Stderr, "MCP servers: %s\n", strings.Join(agentMcpServerIDs, ", "))
	fmt.Fprintf(os.Stderr, "Tool groups: %s\n", strings.Join(agentMcpToolGroupIDs, ", "))
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Examples:")
	fmt.Fprintln(os.Stderr, "  ssg agent toggle claude-code --hook=Stop=off --hook=SubagentStop=off")
	fmt.Fprintln(os.Stderr, "  ssg agent toggle cursor --mcp=ssg-governance=off")
	fmt.Fprintln(os.Stderr, "  ssg agent toggle codex --mcp-tools=core,fleet")
	fmt.Fprintln(os.Stderr, "  ssg agent toggle claude-code --list")
}

func agentIsProjectDir(cwd string) bool {
	fi, err := os.Stat(filepath.Join(cwd, ".sigmashake"))
	return err == nil && fi.IsDir()
}

func runAgentToggle(positional, hookFlags, mcpFlags []string, mcpTools, scopeFlag string, listMode, jsonOutput bool) error {
	var agentID string
	if len(positional) > 0 {
		agentID = positional[0]
	}

	if agentID == "" {
		printAgentToggleHelp()
		return nil
	}

	if !agentIDKnown(agentID) {
		fmt.Fprintf(os.Stderr, "[ssg] Unknown agent: \"%s\". Available: %s\n", agentID, strings.Join(agentKnownIDs, ", "))
		return errSilentFail
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("agent toggle: resolve cwd: %w", err)
	}

	if listMode {
		printAgentToggleState(agentID, cwd, jsonOutput)
		return nil
	}

	scope := agentResolveScope(scopeFlag, cwd)

	changes, err := agentCollectToggleChanges(hookFlags, mcpFlags, mcpTools)
	if err != nil {
		return err
	}

	if changes.Hooks == nil && changes.Mcp == nil {
		fmt.Fprintln(os.Stderr, "[ssg] No changes specified. Use --hook=, --mcp=, or --mcp-tools=")
		fmt.Fprintln(os.Stderr, "[ssg] Use --list to see current state.")
		printAgentToggleHelp()
		return nil
	}

	if err := agentSaveToggles(agentID, changes, cwd, scope); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "[ssg] Saved to %s scope (%s)\n", scope, agentScopeLabel(scope))

	printAgentToggleState(agentID, cwd, jsonOutput)

	fmt.Fprintf(os.Stderr, "[ssg] Run `ssg init --client=%s` to apply changes to config files.\n", agentID)
	return nil
}

func agentCollectToggleChanges(hookFlags, mcpFlags []string, mcpTools string) (agentSaveChanges, error) {
	changes := agentSaveChanges{}

	if len(hookFlags) > 0 {
		hookChanges, err := agentParseHookFlags(hookFlags)
		if err != nil {
			return changes, err
		}
		changes.Hooks = hookChanges
	}

	mcpChanges, err := agentParseMcpFlags(mcpFlags, mcpTools)
	if err != nil {
		return changes, err
	}

	if len(mcpChanges) > 0 {
		changes.Mcp = mcpChanges
	}
	return changes, nil
}

func agentScopeLabel(scope agentToggleScope) string {
	if scope == agentScopeGlobal {
		return "~/.sigmashake/agent-toggles.json"
	}
	return ".sigmashake/agent-toggles.json"
}

func agentResolveScope(scopeFlag, cwd string) agentToggleScope {
	switch scopeFlag {
	case "global":
		return agentScopeGlobal
	case "project":
		return agentScopeProject
	}
	if agentIsProjectDir(cwd) {
		return agentScopeProject
	}
	return agentScopeGlobal
}

func agentParseHookFlags(hookFlags []string) (map[string]bool, error) {
	hookChanges := map[string]bool{}
	for _, raw := range hookFlags {
		eventID, value, ok := agentParseKeyEqBool(raw)
		if !ok {
			fmt.Fprintf(os.Stderr, "[ssg] Invalid --hook value: \"%s\". Expected format: EventId=on|off\n", raw)
			return nil, errSilentFail
		}
		if !agentHookKnown(eventID) {
			fmt.Fprintf(os.Stderr, "[ssg] Unknown hook event: \"%s\". Available: %s\n", eventID, strings.Join(agentHookIDs(), ", "))
			return nil, errSilentFail
		}
		hookChanges[eventID] = value
	}
	return hookChanges, nil
}

func agentParseMcpFlags(mcpFlags []string, mcpTools string) (map[string]agentMcpChangePatch, error) {
	mcpChanges := map[string]agentMcpChangePatch{}
	for _, raw := range mcpFlags {
		serverID, value, ok := agentParseKeyEqBool(raw)
		if !ok {
			fmt.Fprintf(os.Stderr, "[ssg] Invalid --mcp value: \"%s\". Expected format: server-id=on|off\n", raw)
			return nil, errSilentFail
		}
		if !agentMcpServerKnown(serverID) {
			fmt.Fprintf(os.Stderr, "[ssg] Unknown MCP server: \"%s\". Available: %s\n", serverID, strings.Join(agentMcpServerIDs, ", "))
			return nil, errSilentFail
		}
		patch := mcpChanges[serverID]
		v := value
		patch.Enabled = &v
		mcpChanges[serverID] = patch
	}

	if mcpTools != "" {
		groups, err := agentParseToolGroups(mcpTools)
		if err != nil {
			return nil, err
		}
		patch := mcpChanges["ssg-governance"]
		patch.ToolGroups = groups
		mcpChanges["ssg-governance"] = patch
	}
	return mcpChanges, nil
}

func agentParseToolGroups(mcpTools string) ([]string, error) {
	var groups []string
	for _, g := range strings.Split(mcpTools, ",") {
		g = strings.TrimSpace(g)
		if g != "" {
			groups = append(groups, g)
		}
	}
	for _, g := range groups {
		if !agentMcpToolGroupKnown(g) {
			fmt.Fprintf(os.Stderr, "[ssg] Unknown tool group: \"%s\". Available: %s\n", g, strings.Join(agentMcpToolGroupIDs, ", "))
			return nil, errSilentFail
		}
	}
	return groups, nil
}

func agentParseKeyEqBool(raw string) (key string, value bool, ok bool) {
	idx := strings.LastIndex(raw, "=")
	if idx < 1 {
		return "", false, false
	}
	key = raw[:idx]
	valueStr := strings.ToLower(raw[idx+1:])
	value = valueStr == "on" || valueStr == "true" || valueStr == "1"
	return key, value, true
}

func printAgentToggleState(agentID, cwd string, jsonOutput bool) {
	resolved := agentLoadResolvedToggles(cwd)
	state, ok := resolved[agentID]
	if !ok {
		fmt.Fprintf(os.Stderr, "[ssg] No toggle state found for agent: %s\n", agentID)
		return
	}

	if jsonOutput {
		out := map[string]any{
			"agent": agentID,
			"hooks": state.Hooks,
			"mcp":   state.Mcp,
		}
		data, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(data))
		return
	}

	hookIDs := agentHookApplicability()[agentID]
	mcpIDs := agentMcpApplicability()[agentID]

	fmt.Fprintf(os.Stderr, "\n[ssg] Toggle state for: %s\n\n", agentID)

	agentPrintHookState(hookIDs, state)

	fmt.Fprintln(os.Stderr)

	agentPrintMcpState(mcpIDs, state)

	fmt.Fprintln(os.Stderr)
}

func agentToggleMark(enabled bool) string {
	if enabled {
		return "✓"
	}
	return "✗"
}

func agentPrintHookState(hookIDs []string, state agentResolvedToggles) {
	if len(hookIDs) == 0 {
		fmt.Fprintln(os.Stderr, "  Hooks: (not applicable for this agent)")
		return
	}
	fmt.Fprintln(os.Stderr, "  Hooks:")
	for _, id := range hookIDs {
		enabled, ok := state.Hooks[id]
		if !ok {
			enabled = true
		}
		fmt.Fprintf(os.Stderr, "    %s %-20s %s\n", agentToggleMark(enabled), id, agentHookLabel(id))
	}
}

func agentPrintMcpState(mcpIDs []string, state agentResolvedToggles) {
	if len(mcpIDs) == 0 {
		fmt.Fprintln(os.Stderr, "  MCP servers: (not applicable for this agent)")
		return
	}
	fmt.Fprintln(os.Stderr, "  MCP servers:")
	for _, serverID := range mcpIDs {
		serverState, ok := state.Mcp[serverID]
		enabled := true
		groups := []string{"core"}
		if ok {
			enabled = serverState.Enabled
			if len(serverState.ToolGroups) > 0 {
				groups = serverState.ToolGroups
			}
		}
		fmt.Fprintf(os.Stderr, "    %s %-20s tools: [%s]\n", agentToggleMark(enabled), serverID, strings.Join(groups, ", "))
	}
}
