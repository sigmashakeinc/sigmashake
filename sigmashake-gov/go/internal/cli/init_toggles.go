package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/server"
)

var initDefaultMcpToolGroups = []string{"core"}

var initDefaultToggleState = initToggleState{McpEnabled: true, McpToolGroups: initDefaultMcpToolGroups}

type initToggleState struct {
	Hooks         map[string]bool
	McpEnabled    bool
	McpToolGroups []string
}

func initToggleAgentID(clientName string) string {
	if clientName == "codex-desktop" {
		return "codex"
	}
	return clientName
}

func initParseMcpToolGroupsFlag(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var groups []string
	for _, id := range strings.Split(raw, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			groups = append(groups, id)
		}
	}
	if len(groups) == 0 {
		return nil
	}
	return groups
}

func initLoadAgentToggles() (*server.AgentTogglesFile, error) {
	toggles, err := server.ReadGlobalAgentToggles()
	if err != nil {
		return nil, fmt.Errorf(
			"init: cannot resolve adapter toggles — %w\n"+
				"[ssg] Fix or delete the file above, then re-run ssg init.", err)
	}
	return toggles, nil
}

func initResolveAgentToggles(clientName string, agentApplicableHooks []string, mcpApplicable bool, toggles *server.AgentTogglesFile, f *initFlags) initToggleState {
	agentID := initToggleAgentID(clientName)

	state := initToggleState{
		McpEnabled:    true,
		McpToolGroups: initDefaultMcpToolGroups,
	}

	state.Hooks = initResolveHookSet(agentID, agentApplicableHooks, toggles, f)

	if !mcpApplicable {
		state.McpEnabled = false
		state.McpToolGroups = nil
		return state
	}

	initResolveMcpState(&state, agentID, toggles, f)

	return state
}

func initResolveHookSet(agentID string, agentApplicableHooks []string, toggles *server.AgentTogglesFile, f *initFlags) map[string]bool {
	switch {
	case f.hooksExplicit:
		return initFilterHookSet(initEnabledHooksFromFlag(f.hooks), agentApplicableHooks)
	case toggles != nil:
		if persisted, ok := toggles.Agents[agentID]; ok && persisted.Hooks != nil {
			return initPersistedHookSet(persisted.Hooks, agentApplicableHooks)
		}
	}
	return nil
}

func initPersistedHookSet(persistedHooks map[string]bool, agentApplicableHooks []string) map[string]bool {
	enabled := map[string]bool{}
	for _, id := range agentApplicableHooks {
		if v, present := persistedHooks[id]; present {
			if v {
				enabled[id] = true
			}
		} else {
			enabled[id] = true
		}
	}
	return enabled
}

func initResolveMcpState(state *initToggleState, agentID string, toggles *server.AgentTogglesFile, f *initFlags) {
	switch {
	case f.mcpToolsExplicit:
		if groups := initParseMcpToolGroupsFlag(f.mcpTools); groups != nil {
			state.McpToolGroups = groups
		}
	case toggles != nil:
		if persisted, ok := toggles.Agents[agentID]; ok {
			initApplyPersistedMcp(state, persisted)
		}
	}
}

func initApplyPersistedMcp(state *initToggleState, persisted server.AgentToggleState) {
	mcp, ok := persisted.Mcp["ssg-governance"]
	if !ok {
		return
	}
	if mcp.Enabled != nil {
		state.McpEnabled = *mcp.Enabled
	}
	if len(mcp.ToolGroups) > 0 {
		state.McpToolGroups = mcp.ToolGroups
	}
}

func initFilterHookSet(hooks map[string]bool, applicable []string) map[string]bool {
	if hooks == nil {
		return nil
	}
	allowed := map[string]bool{}
	for _, id := range applicable {
		allowed[id] = true
	}
	out := map[string]bool{}
	for id := range hooks {
		if allowed[id] {
			out[id] = true
		}
	}
	return out
}

func initClaudeCodeApplicableHooks() []string {
	out := make([]string, 0, len(initClaudeHookEvents))
	for _, ev := range initClaudeHookEvents {
		out = append(out, ev.EventKey)
	}
	return out
}

func initCodexApplicableHooks() []string {
	all := initClaudeCodeApplicableHooks()
	out := make([]string, 0, len(all))
	for _, id := range all {
		if id != "SessionEnd" {
			out = append(out, id)
		}
	}
	return out
}

func initRemoveJSONMcpEntry(path, mcpKey string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return nil
	}
	servers, ok := cfg[mcpKey].(map[string]any)
	if !ok || servers == nil {
		return nil
	}
	if _, has := servers["ssg-governance"]; !has {
		return nil
	}
	delete(servers, "ssg-governance")
	b, mErr := json.MarshalIndent(cfg, "", "  ")
	if mErr != nil {
		return mErr
	}
	if wErr := atomicWrite(path, string(b)+"\n"); wErr != nil {
		return wErr
	}
	fmt.Fprintf(os.Stderr, "[ssg] MCP disabled by toggle — removed ssg-governance from %s\n", path)
	return nil
}

func initApplyMcpToolGroups(spec ssgCommandSpec, mcpToolGroups []string) ssgCommandSpec {
	if len(mcpToolGroups) == 0 {
		return spec
	}
	next := spec
	next.Args = append(append([]string{}, spec.Args...), "--tools="+strings.Join(mcpToolGroups, ","))
	return next
}

func initToggleStateFor(clientName string, toggles *server.AgentTogglesFile, f *initFlags) initToggleState {
	var hookIDs []string
	mcpApplicable := false
	switch clientName {
	case "claude-code":
		hookIDs = initClaudeCodeApplicableHooks()
	case "codex", "codex-desktop":
		hookIDs = initCodexApplicableHooks()
		mcpApplicable = true
	case "cursor", "grok", "copilot", "antigravity", "pi", "opencode", "replit":
		mcpApplicable = true
	case "aider", "generic":
	}
	return initResolveAgentToggles(clientName, hookIDs, mcpApplicable, toggles, f)
}
