package agenttoggles

import "encoding/json"

func MergeAgentState(existing, changes AgentState) AgentState {
	out := AgentState{
		Hooks: cloneHooks(existing.Hooks),
		Mcp:   cloneMcp(existing.Mcp),
		extra: cloneExtra(existing.extra),
	}
	mergeExtraInto(&out.extra, changes.extra)

	if out.Hooks == nil && len(changes.Hooks) > 0 {
		out.Hooks = map[string]bool{}
	}
	for id, v := range changes.Hooks {
		out.Hooks[id] = v
	}

	if out.Mcp == nil && len(changes.Mcp) > 0 {
		out.Mcp = map[string]McpState{}
	}
	for id, change := range changes.Mcp {
		merged := out.Mcp[id]
		if change.Enabled != nil {
			merged.Enabled = change.Enabled
		}
		if change.ToolGroups != nil {
			merged.ToolGroups = append([]string(nil), change.ToolGroups...)
		}
		mergeExtraInto(&merged.extra, change.extra)
		out.Mcp[id] = merged
	}

	return out
}

func cloneHooks(src map[string]bool) map[string]bool {
	if src == nil {
		return nil
	}
	out := make(map[string]bool, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneMcp(src map[string]McpState) map[string]McpState {
	if src == nil {
		return nil
	}
	out := make(map[string]McpState, len(src))
	for k, v := range src {
		out[k] = McpState{
			Enabled:    v.Enabled,
			ToolGroups: append([]string(nil), v.ToolGroups...),
			extra:      cloneExtra(v.extra),
		}
	}
	return out
}

func cloneExtra(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	out := make(map[string]json.RawMessage, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func mergeExtraInto(dst *map[string]json.RawMessage, src map[string]json.RawMessage) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]json.RawMessage{}
	}
	for k, v := range src {
		(*dst)[k] = v
	}
}
