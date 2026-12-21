package rules

import "encoding/json"

const (
	MaxDataEntries       = 4096
	MaxDataEntryBytes    = 512
	MaxDataBlocksPerFile = 64
	MaxFileDataBytes     = 2 << 20
	MaxRuleDataBytes     = 16 << 20
	MaxBranchesPerRule   = 16
	MaxV2NestingDepth    = 16
)

const (
	DataKindSet      = "set"
	DataKindDomains  = "domains"
	DataKindPrefixes = "prefixes"
	DataKindMap      = "map"
)

const (
	OpNameIn     = "IN"
	OpNameHostIn = "HOST_IN"
	OpNameUnder  = "UNDER"
	OpNameMap    = "MAP"
)

type DataRef struct {
	Kind    string     `json:"kind"`
	Name    string     `json:"name"`
	Op      string     `json:"op,omitempty"`
	Entries []string   `json:"entries,omitempty"`
	Pairs   []DataPair `json:"pairs,omitempty"`
}

type DataPair struct {
	K string `json:"k"`
	V string `json:"v"`
}

type BranchRef struct {
	N          int    `json:"n"`
	Decision   string `json:"decision"`
	Target     string `json:"target"`
	Message    string `json:"message,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	Substitute string `json:"substitute,omitempty"`
	Line       int    `json:"-"`
}

func dedupeData(groups []ConditionGroup) []ConditionGroup {
	var seen map[string]bool
	var out []ConditionGroup
	for gi := range groups {
		out, seen = dedupeGroup(groups, out, seen, gi)
	}
	if out == nil {
		return groups
	}
	return out
}

func dedupeGroup(groups, out []ConditionGroup, seen map[string]bool, gi int) ([]ConditionGroup, map[string]bool) {
	for ci := range groups[gi].Conditions {
		d := groups[gi].Conditions[ci].Data
		if d == nil {
			continue
		}
		if seen == nil {
			seen = map[string]bool{}
		}
		if !seen[d.Name] {
			seen[d.Name] = true
			continue
		}
		if out == nil {
			out = copyGroups(groups)
		}
		out[gi].Conditions[ci].Data = &DataRef{Kind: d.Kind, Name: d.Name, Op: d.Op}
	}
	return out, seen
}

func copyGroups(groups []ConditionGroup) []ConditionGroup {
	out := make([]ConditionGroup, len(groups))
	for i, g := range groups {
		out[i] = ConditionGroup{Conditions: append([]Condition(nil), g.Conditions...), Branch: g.Branch}
	}
	return out
}

func GroupsHaveAllowClassBranch(groupsJSON string) bool {
	return GroupsHaveBranchDecision(groupsJSON, "allow") || GroupsHaveBranchDecision(groupsJSON, "force")
}

func GroupsHaveBranchDecision(groupsJSON, decision string) bool {
	var groups []struct {
		Branch *struct {
			Decision string `json:"decision"`
		} `json:"branch"`
	}
	if json.Unmarshal([]byte(groupsJSON), &groups) != nil {
		return false
	}
	for _, g := range groups {
		if g.Branch != nil && g.Branch.Decision == decision {
			return true
		}
	}
	return false
}

var permissiveOrder = [...]string{"allow", "force", "shadow", "log", "ask", "block"}

func summarizeBranches(branches []BranchRef) (decision, target, message, prompt, substitute string) {
	rank := len(permissiveOrder)
	for i, b := range branches {
		for r, name := range permissiveOrder {
			if name == b.Decision && r < rank {
				rank, decision = r, b.Decision
			}
		}
		if i == 0 {
			target = b.Target
		} else if b.Target != target {
			target = "any"
		}
		message = firstText(message, b.Message)
		prompt = firstText(prompt, b.Prompt)
		substitute = firstText(substitute, b.Substitute)
	}
	return decision, target, message, prompt, substitute
}

func firstText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func dataBytes(d *DataRef) int {
	n := 0
	for _, e := range d.Entries {
		n += len(e)
	}
	for _, p := range d.Pairs {
		n += len(p.K) + len(p.V)
	}
	return n
}
