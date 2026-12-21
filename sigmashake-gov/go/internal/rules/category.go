package rules

import "strings"

type CategoryRule struct {
	ID         string
	Target     string
	Category   *string
	SourceFile string
}

type categoryTokenSignal struct {
	token    string
	category string
}

var categoryTokenSignals = []categoryTokenSignal{
	{"destructive", "destructive-ops"},
	{"exfil", "network-egress"},
	{"credential", "credential-access"},
	{"secret", "credential-access"},
	{"privilege", "privilege-escalation"},
	{"privesc", "privilege-escalation"},
	{"powergate", "process-control"},
	{"process", "process-control"},
	{"powersafety", "process-control"},
	{"injection", "code-execution"},
	{"untrusted", "code-execution"},
	{"supply", "supply-chain"},
	{"dependenc", "supply-chain"},
	{"npm", "supply-chain"},
	{"pnpm", "supply-chain"},
	{"cargo", "supply-chain"},
	{"cicd", "supply-chain"},
	{"publish", "supply-chain"},
	{"git", "version-control"},
	{"network", "network-egress"},
	{"egress", "network-egress"},
	{"database", "data-handling"},
	{"sql", "data-handling"},
	{"critical", "source-integrity"},
	{"drm", "source-integrity"},
	{"config", "source-integrity"},
	{"integrity", "source-integrity"},
	{"infra", "source-integrity"},
	{"agent", "agent-hygiene"},
	{"efficiency", "agent-hygiene"},
	{"hygiene", "agent-hygiene"},
}

func IsCategoryID(id string) bool {
	switch id {
	case "destructive-ops", "privilege-escalation", "code-execution",
		"credential-access", "network-egress", "supply-chain",
		"process-control", "version-control", "source-integrity",
		"data-handling", "agent-hygiene":
		return true
	}
	return false
}

func InferCategory(r CategoryRule, filename string) string {
	file := filename
	if file == "" {
		file = r.SourceFile
	}
	file = strings.ToLower(file)
	base := file
	if i := strings.LastIndexAny(file, `\/`); i >= 0 {
		base = file[i+1:]
	}
	haystack := strings.ToLower(r.ID) + " " + base
	for _, sig := range categoryTokenSignals {
		if strings.Contains(haystack, sig.token) {
			return sig.category
		}
	}
	switch r.Target {
	case "agent":
		return "agent-hygiene"
	case "network":
		return "network-egress"
	}
	return "uncategorized"
}

func EffectiveCategory(r CategoryRule, filename string) string {
	if r.Category != nil && IsCategoryID(*r.Category) {
		return *r.Category
	}
	return InferCategory(r, filename)
}
