package agenttoggles

import (
	"fmt"
	"sort"
	"strings"
)

var (
	knownAgentIDs = toSet(AgentIDs)
	knownHookIDs  = toSet(HookIDs)
	knownMcpIDs   = toSet(McpIDs)
)

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

func ValidateAgentID(id string) error {
	if !knownAgentIDs[id] {
		return fmt.Errorf("unknown agent id %q (known: %s)", id, strings.Join(sortedKeys(knownAgentIDs), ", "))
	}
	return nil
}

func ValidateAgentState(agentID string, state AgentState) error {
	if err := ValidateAgentID(agentID); err != nil {
		return err
	}
	if err := validateHooks(agentID, state); err != nil {
		return err
	}

	applicableMcp := toSet(McpApplicability[agentID])
	for mcpID, mcpState := range state.Mcp {
		if err := validateMcpServer(agentID, mcpID, mcpState, applicableMcp); err != nil {
			return err
		}
	}

	return nil
}

func validateHooks(agentID string, state AgentState) error {
	applicableHooks := toSet(HookApplicability[agentID])
	for hookID := range state.Hooks {
		if !knownHookIDs[hookID] {
			return fmt.Errorf("unknown hook id %q", hookID)
		}
		if !applicableHooks[hookID] {
			return fmt.Errorf("hook %q is not applicable to agent %q", hookID, agentID)
		}
	}
	return nil
}

func validateMcpServer(agentID, mcpID string, mcpState McpState, applicableMcp map[string]bool) error {
	if !knownMcpIDs[mcpID] {
		return fmt.Errorf("unknown MCP server id %q", mcpID)
	}
	if !applicableMcp[mcpID] {
		return fmt.Errorf("MCP server %q is not applicable to agent %q", mcpID, agentID)
	}
	validGroups := toSet(McpToolGroupIDs[mcpID])
	for _, g := range mcpState.ToolGroups {
		if !validGroups[g] {
			return fmt.Errorf("unknown tool group %q for MCP server %q", g, mcpID)
		}
	}
	enabled := mcpState.Enabled == nil || *mcpState.Enabled
	if enabled && mcpState.ToolGroups != nil && len(mcpState.ToolGroups) == 0 {
		return fmt.Errorf("MCP server %q must keep at least one tool group enabled", mcpID)
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
