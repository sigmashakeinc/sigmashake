package agenttoggles

type Resolved struct {
	Hooks map[string]bool
	Mcp   map[string]ResolvedMcp
}

type ResolvedMcp struct {
	Enabled    bool
	ToolGroups []string
}

func Resolve(agentID string, saved *AgentState) Resolved {
	out := Resolved{Hooks: map[string]bool{}, Mcp: map[string]ResolvedMcp{}}

	for _, hookID := range HookApplicability[agentID] {
		out.Hooks[hookID] = resolveHook(saved, hookID)
	}

	for _, mcpID := range McpApplicability[agentID] {
		out.Mcp[mcpID] = resolveMcp(saved, mcpID)
	}

	return out
}

func resolveHook(saved *AgentState, hookID string) bool {
	if saved != nil {
		if v, ok := saved.Hooks[hookID]; ok {
			return v
		}
	}
	return true
}

func resolveMcp(saved *AgentState, mcpID string) ResolvedMcp {
	resolved := ResolvedMcp{Enabled: true, ToolGroups: []string{"core"}}
	if saved == nil {
		return resolved
	}
	s, ok := saved.Mcp[mcpID]
	if !ok {
		return resolved
	}
	if s.Enabled != nil {
		resolved.Enabled = *s.Enabled
	}
	if s.ToolGroups != nil {
		resolved.ToolGroups = append([]string(nil), s.ToolGroups...)
	}
	return resolved
}
