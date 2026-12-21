package agenttoggles

import (
	"encoding/json"
	"fmt"
	"sort"
)

const SchemaVersion = 1

type File struct {
	Version int
	Agents  map[string]AgentState

	extra map[string]json.RawMessage
}

type AgentState struct {
	Hooks map[string]bool
	Mcp   map[string]McpState

	extra map[string]json.RawMessage
}

type McpState struct {
	Enabled    *bool
	ToolGroups []string

	extra map[string]json.RawMessage
}

func NewEmptyFile() *File {
	return &File{Version: SchemaVersion, Agents: map[string]AgentState{}}
}

func (f *File) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	if v, ok := raw["version"]; ok {
		if err := json.Unmarshal(v, &f.Version); err != nil {
			return fmt.Errorf(`"version" is not a number: %w`, err)
		}
		delete(raw, "version")
	}

	f.Agents = map[string]AgentState{}
	if a, ok := raw["agents"]; ok {
		var rawAgents map[string]json.RawMessage
		if err := json.Unmarshal(a, &rawAgents); err != nil {
			return fmt.Errorf(`"agents" is not an object: %w`, err)
		}
		for id, entryRaw := range rawAgents {
			var state AgentState
			if err := state.fromJSON(entryRaw); err != nil {
				return fmt.Errorf("agents[%q]: %w", id, err)
			}
			f.Agents[id] = state
		}
		delete(raw, "agents")
	}

	f.extra = raw
	return nil
}

func (f *File) MarshalJSON() ([]byte, error) {
	out := map[string]json.RawMessage{}
	for k, v := range f.extra {
		out[k] = v
	}

	versionRaw, err := json.Marshal(f.Version)
	if err != nil {
		return nil, err
	}
	out["version"] = versionRaw

	agentsOut := map[string]json.RawMessage{}
	for id, state := range f.Agents {
		entryRaw, mErr := state.toJSON()
		if mErr != nil {
			return nil, fmt.Errorf("agents[%q]: %w", id, mErr)
		}
		agentsOut[id] = entryRaw
	}
	agentsRaw, err := json.Marshal(agentsOut)
	if err != nil {
		return nil, err
	}
	out["agents"] = agentsRaw

	return marshalSortedKeys(out)
}

func (s *AgentState) fromJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	if h, ok := raw["hooks"]; ok {
		if err := json.Unmarshal(h, &s.Hooks); err != nil {
			return fmt.Errorf(`"hooks" field: %w`, err)
		}
		delete(raw, "hooks")
	}

	if m, ok := raw["mcp"]; ok {
		var rawMcp map[string]json.RawMessage
		if err := json.Unmarshal(m, &rawMcp); err != nil {
			return fmt.Errorf(`"mcp" field is not an object: %w`, err)
		}
		s.Mcp = map[string]McpState{}
		for id, entryRaw := range rawMcp {
			var one McpState
			if err := one.fromJSON(entryRaw); err != nil {
				return fmt.Errorf("mcp[%q]: %w", id, err)
			}
			s.Mcp[id] = one
		}
		delete(raw, "mcp")
	}

	s.extra = raw
	return nil
}

func (s *AgentState) toJSON() ([]byte, error) {
	out := map[string]json.RawMessage{}
	for k, v := range s.extra {
		out[k] = v
	}
	if len(s.Hooks) > 0 {
		raw, err := json.Marshal(s.Hooks)
		if err != nil {
			return nil, err
		}
		out["hooks"] = raw
	}
	if len(s.Mcp) > 0 {
		mcpOut := map[string]json.RawMessage{}
		for id, one := range s.Mcp {
			raw, err := one.toJSON()
			if err != nil {
				return nil, fmt.Errorf("mcp[%q]: %w", id, err)
			}
			mcpOut[id] = raw
		}
		raw, err := json.Marshal(mcpOut)
		if err != nil {
			return nil, err
		}
		out["mcp"] = raw
	}
	return marshalSortedKeys(out)
}

func (m *McpState) fromJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if e, ok := raw["enabled"]; ok {
		if err := json.Unmarshal(e, &m.Enabled); err != nil {
			return fmt.Errorf(`"enabled" field: %w`, err)
		}
		delete(raw, "enabled")
	}
	if tg, ok := raw["toolGroups"]; ok {
		if err := json.Unmarshal(tg, &m.ToolGroups); err != nil {
			return fmt.Errorf(`"toolGroups" field: %w`, err)
		}
		delete(raw, "toolGroups")
	}
	m.extra = raw
	return nil
}

func (m *McpState) toJSON() ([]byte, error) {
	out := map[string]json.RawMessage{}
	for k, v := range m.extra {
		out[k] = v
	}
	enabledRaw, err := json.Marshal(m.Enabled)
	if err != nil {
		return nil, err
	}
	out["enabled"] = enabledRaw
	if len(m.ToolGroups) > 0 {
		raw, err := json.Marshal(m.ToolGroups)
		if err != nil {
			return nil, err
		}
		out["toolGroups"] = raw
	}
	return marshalSortedKeys(out)
}

func marshalSortedKeys(m map[string]json.RawMessage) ([]byte, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	buf := []byte("{")
	for i, k := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		buf = append(buf, kb...)
		buf = append(buf, ':')
		buf = append(buf, m[k]...)
	}
	buf = append(buf, '}')
	return buf, nil
}
