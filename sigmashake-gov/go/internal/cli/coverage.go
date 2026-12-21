package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

type coverageAttack struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type coverageCategoryMeta struct {
	id       string
	title    string
	icon     string
	attack   *coverageAttack
	d3fend   string
	security bool
	order    int
}

var coverageCategories = []coverageCategoryMeta{
	{id: "destructive-ops", title: "Destructive Operations", icon: "💥", attack: &coverageAttack{ID: "TA0040", Name: "Impact"}, d3fend: "Harden", security: true, order: 1},
	{id: "privilege-escalation", title: "Privilege Escalation", icon: "⬆️", attack: &coverageAttack{ID: "TA0004", Name: "Privilege Escalation"}, d3fend: "Isolate", security: true, order: 2},
	{id: "code-execution", title: "Untrusted Code Execution", icon: "⚙️", attack: &coverageAttack{ID: "TA0002", Name: "Execution"}, d3fend: "Harden", security: true, order: 3},
	{id: "credential-access", title: "Credential & Secret Access", icon: "🔑", attack: &coverageAttack{ID: "TA0006", Name: "Credential Access"}, d3fend: "Detect", security: true, order: 4},
	{id: "network-egress", title: "Network Egress & Exfiltration", icon: "🌐", attack: &coverageAttack{ID: "TA0010", Name: "Exfiltration"}, d3fend: "Isolate", security: true, order: 5},
	{id: "supply-chain", title: "Supply Chain & Dependencies", icon: "📦", attack: &coverageAttack{ID: "TA0042", Name: "Resource Development"}, d3fend: "Harden", security: true, order: 6},
	{id: "process-control", title: "Process & System Control", icon: "🔌", attack: &coverageAttack{ID: "TA0003", Name: "Persistence"}, d3fend: "Isolate", security: true, order: 7},
	{id: "version-control", title: "Version Control Integrity", icon: "🔀", attack: &coverageAttack{ID: "TA0005", Name: "Defense Evasion"}, d3fend: "Harden", security: true, order: 8},
	{id: "source-integrity", title: "Source & Config Integrity", icon: "📐", attack: &coverageAttack{ID: "TA0003", Name: "Persistence"}, d3fend: "Harden", security: true, order: 9},
	{id: "data-handling", title: "Sensitive Data Handling", icon: "🗄️", attack: &coverageAttack{ID: "TA0009", Name: "Collection"}, d3fend: "Detect", security: true, order: 10},
	{id: "agent-hygiene", title: "Agent Hygiene & Efficiency", icon: "🧭", attack: nil, d3fend: "Model", security: false, order: 11},
	{id: "uncategorized", title: "Uncategorized", icon: "▫️", attack: nil, d3fend: "Model", security: false, order: 99},
}

type coverageTokenSignal struct {
	token    string
	category string
}

var coverageTokenSignals = []coverageTokenSignal{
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

func coverageInferCategory(id, target, sourceFile string) string {
	file := strings.ToLower(sourceFile)
	base := file
	if file != "" {
		if i := strings.LastIndexAny(file, "/\\"); i >= 0 {
			base = file[i+1:]
		}
	} else {
		base = ""
	}
	haystack := strings.ToLower(id) + " " + base
	for _, sig := range coverageTokenSignals {
		if strings.Contains(haystack, sig.token) {
			return sig.category
		}
	}
	switch target {
	case "agent":
		return "agent-hygiene"
	case "network":
		return "network-egress"
	}
	return "uncategorized"
}

type coverageCategoryCoverage struct {
	meta         coverageCategoryMeta
	total        int
	enabled      int
	enabledShell int
	decisions    map[string]int
	status       string
}

type coverageReport struct {
	categories    []coverageCategoryCoverage
	covered       int
	total         int
	uncategorized int
}

func coverageCompute(rules []listRule) coverageReport {
	byID := map[string]*coverageCategoryCoverage{}
	for _, meta := range coverageCategories {
		byID[meta.id] = &coverageCategoryCoverage{
			meta:      meta,
			decisions: map[string]int{},
			status:    "gap",
		}
	}
	uncategorized := coverageTally(rules, byID)
	for _, cov := range byID {
		switch {
		case cov.enabled > 0:
			cov.status = "covered"
		case cov.total > 0:
			cov.status = "inactive"
		default:
			cov.status = "gap"
		}
	}
	cats := make([]coverageCategoryCoverage, 0, len(byID))
	for _, cov := range byID {
		cats = append(cats, *cov)
	}
	sort.Slice(cats, func(i, j int) bool { return cats[i].meta.order < cats[j].meta.order })

	covered, total := coverageCountSecurity(cats)
	return coverageReport{categories: cats, covered: covered, total: total, uncategorized: uncategorized}
}

func coverageTally(rules []listRule, byID map[string]*coverageCategoryCoverage) int {
	uncategorized := 0
	for _, r := range rules {
		cat := coverageInferCategory(r.ID, r.Target, r.File)
		cov := byID[cat]
		if cov == nil {
			cov = byID["uncategorized"]
			cat = "uncategorized"
		}
		cov.total++
		if cat == "uncategorized" {
			uncategorized++
		}
		if r.Enabled {
			cov.enabled++
			cov.decisions[r.Decision]++
			if r.Target == "execution" || r.Target == "any" {
				cov.enabledShell++
			}
		}
	}
	return uncategorized
}

func coverageCountSecurity(cats []coverageCategoryCoverage) (covered, total int) {
	for _, c := range cats {
		if c.meta.security && c.meta.id != "uncategorized" {
			total++
			if c.status == "covered" {
				covered++
			}
		}
	}
	return covered, total
}

func coverageStatusGlyph(status string) string {
	switch status {
	case "covered":
		return "✓"
	case "inactive":
		return "◐"
	case "gap":
		return "✗"
	}
	return "?"
}

func newCoverageCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "coverage",
		Short: "Tool-use coverage matrix — Sigma-style categories vs MITRE ATT&CK",
		Long: `ssg coverage — tool-use coverage matrix.

Reports which aspects of agent tool use (Sigma-style categories, each mapped to
a MITRE ATT&CK tactic) are governed by the loaded rule set — the CLI twin of the
dashboard's coverage matrix.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			rules, _ := rulesFromFiles(defaultRulesDir())
			report := coverageCompute(rules)

			if jsonOut {
				coveragePrintJSON(report)
				return nil
			}

			if len(rules) == 0 {
				fmt.Fprintln(os.Stderr, "No .rules files found. Run `ssg init` to scaffold a rule set.")
				return nil
			}

			coveragePrintHuman(report)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func coveragePrintJSON(report coverageReport) {
	cats := make([]map[string]any, 0, len(report.categories))
	for _, c := range report.categories {
		entry := map[string]any{
			"id":           c.meta.id,
			"title":        c.meta.title,
			"attack":       attackJSON(c.meta.attack),
			"d3fend":       c.meta.d3fend,
			"total":        c.total,
			"enabled":      c.enabled,
			"enabledShell": c.enabledShell,
			"status":       c.status,
			"decisions":    c.decisions,
		}
		cats = append(cats, entry)
	}
	b, _ := json.MarshalIndent(map[string]any{
		"covered":       report.covered,
		"total":         report.total,
		"uncategorized": report.uncategorized,
		"categories":    cats,
	}, "", "  ")
	fmt.Println(string(b))
}

func coveragePrintHuman(report coverageReport) {
	pct := 0
	if report.total > 0 {
		pct = int((float64(report.covered)/float64(report.total))*100 + 0.5)
	}
	fmt.Println()
	fmt.Println("  Tool-Use Coverage — Sigma-style rule categories")
	line := fmt.Sprintf("  %d/%d aspects governed (%d%%)", report.covered, report.total, pct)
	if report.uncategorized > 0 {
		line += fmt.Sprintf("  ·  %d uncategorized rule(s)", report.uncategorized)
	}
	fmt.Println(line)
	fmt.Println()

	for _, c := range report.categories {
		if !c.meta.security && c.total == 0 {
			continue
		}
		coveragePrintCategoryRow(c)
	}
	fmt.Println()
	if report.covered < report.total {
		fmt.Println("Gaps (✗) have no active rule. Cover one with: ssg new --name=<name> --category=<id> ...")
	}
}

func coveragePrintCategoryRow(c coverageCategoryCoverage) {
	glyph := coverageStatusGlyph(c.status)
	attack := "operational"
	if c.meta.attack != nil {
		attack = c.meta.attack.ID + " " + c.meta.attack.Name
	}
	counts := "no rules"
	if c.total != 0 {
		counts = fmt.Sprintf("%d/%d active · %d shell", c.enabled, c.total, c.enabledShell)
	}
	fmt.Printf("  %s %s  %s%s%s\n",
		glyph, c.meta.icon, padRight(c.meta.title, 28), padRight(counts, 26), attack)
}

func attackJSON(a *coverageAttack) any {
	if a == nil {
		return nil
	}
	return map[string]string{"id": a.ID, "name": a.Name}
}
