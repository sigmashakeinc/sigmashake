package server

import "net/http"

type ruleCategoryAttack struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ruleCategoryMeta struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	Description string              `json:"description"`
	Icon        string              `json:"icon"`
	Color       string              `json:"color"`
	Attack      *ruleCategoryAttack `json:"attack"`
	D3fend      string              `json:"d3fend"`
	Security    bool                `json:"security"`
	Order       int                 `json:"order"`
}

var ruleCategoriesList = []ruleCategoryMeta{
	{
		ID:          "destructive-ops",
		Title:       "Destructive Operations",
		Description: "Commands that delete, overwrite, truncate, or irreversibly destroy files, data, or infrastructure.",
		Icon:        "💥",
		Color:       "#FF3B30",
		Attack:      &ruleCategoryAttack{ID: "TA0040", Name: "Impact"},
		D3fend:      "Harden",
		Security:    true,
		Order:       1,
	},
	{
		ID:          "privilege-escalation",
		Title:       "Privilege Escalation",
		Description: "sudo, permission and ownership changes, setuid manipulation, and capability grants.",
		Icon:        "⬆️",
		Color:       "#FF9500",
		Attack:      &ruleCategoryAttack{ID: "TA0004", Name: "Privilege Escalation"},
		D3fend:      "Isolate",
		Security:    true,
		Order:       2,
	},
	{
		ID:          "code-execution",
		Title:       "Untrusted Code Execution",
		Description: "Piping remote content into a shell, dynamic interpreters, and execution of unvetted code.",
		Icon:        "⚙️",
		Color:       "#FFCC00",
		Attack:      &ruleCategoryAttack{ID: "TA0002", Name: "Execution"},
		D3fend:      "Harden",
		Security:    true,
		Order:       3,
	},
	{
		ID:          "credential-access",
		Title:       "Credential & Secret Access",
		Description: "Reads of secrets, private keys, tokens, .env files, and cloud credentials.",
		Icon:        "🔑",
		Color:       "#AF52DE",
		Attack:      &ruleCategoryAttack{ID: "TA0006", Name: "Credential Access"},
		D3fend:      "Detect",
		Security:    true,
		Order:       4,
	},
	{
		ID:          "network-egress",
		Title:       "Network Egress & Exfiltration",
		Description: "Outbound network calls, uploads, reverse shells, and data leaving the machine.",
		Icon:        "🌐",
		Color:       "#5AC8FA",
		Attack:      &ruleCategoryAttack{ID: "TA0010", Name: "Exfiltration"},
		D3fend:      "Isolate",
		Security:    true,
		Order:       5,
	},
	{
		ID:          "supply-chain",
		Title:       "Supply Chain & Dependencies",
		Description: "Package installs, lockfile edits, registry changes, and dependency tampering.",
		Icon:        "📦",
		Color:       "#34C759",
		Attack:      &ruleCategoryAttack{ID: "TA0042", Name: "Resource Development"},
		D3fend:      "Harden",
		Security:    true,
		Order:       6,
	},
	{
		ID:          "process-control",
		Title:       "Process & System Control",
		Description: "Killing processes, daemonizing, service control, and resource exhaustion.",
		Icon:        "🔌",
		Color:       "#FF6482",
		Attack:      &ruleCategoryAttack{ID: "TA0003", Name: "Persistence"},
		D3fend:      "Isolate",
		Security:    true,
		Order:       7,
	},
	{
		ID:          "version-control",
		Title:       "Version Control Integrity",
		Description: "Force pushes, history rewrites, branch deletion, and git remote safety.",
		Icon:        "🔀",
		Color:       "#30B0C7",
		Attack:      &ruleCategoryAttack{ID: "TA0005", Name: "Defense Evasion"},
		D3fend:      "Harden",
		Security:    true,
		Order:       8,
	},
	{
		ID:          "source-integrity",
		Title:       "Source & Config Integrity",
		Description: "Edits to protected, generated, CI/CD, or governance-critical files.",
		Icon:        "📐",
		Color:       "#A2845E",
		Attack:      &ruleCategoryAttack{ID: "TA0003", Name: "Persistence"},
		D3fend:      "Harden",
		Security:    true,
		Order:       9,
	},
	{
		ID:          "data-handling",
		Title:       "Sensitive Data Handling",
		Description: "Database mutations, PII handling, and redaction of sensitive output.",
		Icon:        "🗄️",
		Color:       "#BF5AF2",
		Attack:      &ruleCategoryAttack{ID: "TA0009", Name: "Collection"},
		D3fend:      "Detect",
		Security:    true,
		Order:       10,
	},
	{
		ID:          "agent-hygiene",
		Title:       "Agent Hygiene & Efficiency",
		Description: "Tool-use best practices, token efficiency, and prompt hygiene — operational, not a security control.",
		Icon:        "🧭",
		Color:       "#8E8E93",
		Attack:      nil,
		D3fend:      "Model",
		Security:    false,
		Order:       11,
	},
	{
		ID:          "uncategorized",
		Title:       "Uncategorized",
		Description: "Rules that have not declared a category.",
		Icon:        "▫️",
		Color:       "#636366",
		Attack:      nil,
		D3fend:      "Model",
		Security:    false,
		Order:       99,
	},
}

func (r *Router) registerRuleCategories() {
	r.mux.HandleFunc("GET /api/json/rules/categories", r.handleJSONRuleCategories)
}

func (r *Router) handleJSONRuleCategories(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"categories": ruleCategoriesList})
}
