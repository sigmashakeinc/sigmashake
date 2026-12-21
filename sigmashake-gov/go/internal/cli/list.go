package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	var (
		jsonOut bool
		verbose bool
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all loaded governance rules (DB → .rules file fallback)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runList(jsonOut, verbose)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.BoolVar(&verbose, "verbose", false, "include extra metadata columns")
	return cmd
}

type listRule struct {
	ID       string `json:"id"`
	Priority int    `json:"priority"`
	Decision string `json:"decision"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	File     string `json:"file,omitempty"`
}

func runList(jsonOut, verbose bool) error {
	rules, source, err := loadRulesForList()
	if err != nil {
		return fmt.Errorf("list: %w", err)
	}

	if len(rules) == 0 {
		if jsonOut {
			b, _ := json.MarshalIndent(map[string]any{
				"ok":     true,
				"source": source,
				"count":  0,
				"rules":  []any{},
			}, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Fprintln(os.Stdout, "No rules loaded")
		fmt.Fprintln(os.Stdout, "Run: ssg init")
		return nil
	}

	if jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"ok":     true,
			"source": source,
			"count":  len(rules),
			"rules":  rules,
		}, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	listPrintTable(rules, verbose)
	return nil
}

func listPrintTable(rules []listRule, verbose bool) {
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Priority > rules[j].Priority
	})

	idWidth := 2
	for _, r := range rules {
		if len(r.ID) > idWidth {
			idWidth = len(r.ID)
		}
	}

	const (
		priW = 3
		decW = 8
		tgtW = 9
		enW  = 2
	)
	termWidth := 120
	if fi, err := os.Stdout.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		_ = fi
	}
	fixed := idWidth + (priW + decW + tgtW + enW) + 5*3
	msgWidth := termWidth - fixed
	if msgWidth < 10 {
		msgWidth = 10
	}

	sep := func(w int) string { return strings.Repeat("─", w) }
	separator := sep(idWidth) + "─|─" + sep(priW) + "─|─" + sep(decW) + "─|─" + sep(tgtW) + "─|─" + sep(enW) + "─|─" + sep(msgWidth)

	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, "Loaded Rules:")
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "%-*s | %-*s | %-*s | %-*s | %-*s | %s\n",
		idWidth, "ID", priW, "Pri", decW, "Decision", tgtW, "Target", enW, "En", "Message")
	fmt.Fprintln(os.Stdout, separator)

	for _, r := range rules {
		listPrintRow(r, idWidth, msgWidth, verbose)
	}
}

func listPrintRow(r listRule, idWidth, msgWidth int, verbose bool) {
	const (
		priW = 3
		decW = 8
		tgtW = 9
		enW  = 2
	)
	id := padRight(r.ID, idWidth)
	pri := padRight(fmt.Sprintf("%d", r.Priority), priW)
	dec := padRight(r.Decision, decW)
	tgt := padRight(r.Target, tgtW)
	en := "✓"
	if !r.Enabled {
		en = "✗"
	}
	en = padRight(en, enW)
	msg := r.Message
	if len(msg) > msgWidth {
		msg = msg[:msgWidth-1] + "…"
	}
	fmt.Fprintf(os.Stdout, "%s | %s | %s | %s | %s | %s\n", id, pri, dec, tgt, en, msg)
	if verbose && r.File != "" {
		fmt.Fprintf(os.Stdout, "%s   %s\n", strings.Repeat(" ", idWidth), r.File)
	}
}

func loadRulesForList() ([]listRule, string, error) {
	dbPath := config.DBPath()
	database, err := db.Open(dbPath)
	if err == nil {
		defer database.Close()
		dbRules, err2 := database.ListRules(context.Background())
		if err2 == nil && len(dbRules) > 0 {
			out := make([]listRule, 0, len(dbRules))
			for _, r := range dbRules {
				lr := listRule{
					ID:       r.ID,
					Priority: r.Priority,
					Decision: r.Decision,
					Target:   r.Target,
					Enabled:  r.Enabled != 0,
					Severity: r.Severity,
					Message:  r.Message,
				}
				if r.SourceFile != nil {
					lr.File = *r.SourceFile
				}
				out = append(out, lr)
			}
			return out, "sqlite", nil
		}
	}

	rulesDir := defaultRulesDir()
	rules, err := rulesFromFiles(rulesDir)
	return rules, "files", err
}

func rulesFromFiles(rulesDir string) ([]listRule, error) {
	var out []listRule
	if _, err := os.Stat(rulesDir); err != nil {
		return nil, nil
	}
	err := filepath.WalkDir(rulesDir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		rules := parseRuleHeaders(string(data), path)
		out = append(out, rules...)
		return nil
	})
	return out, err
}

func parseRuleHeaders(src, filePath string) []listRule {
	var out []listRule
	lines := strings.Split(src, "\n")

	st := &listHeaderState{}
	st.reset()

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "rule ") && strings.HasSuffix(line, "{") {
			st.openRule(line)
			continue
		}

		if line == "}" && st.inRule {
			if st.id != "" {
				out = append(out, st.toRule(filePath))
			}
			st.reset()
			continue
		}

		if !st.inRule {
			continue
		}

		st.applyBodyLine(line)
	}
	return out
}

type listHeaderState struct {
	id       string
	decision string
	target   string
	message  string
	severity string
	priority int
	inRule   bool
	enabled  bool
}

func (st *listHeaderState) reset() {
	st.inRule = false
	st.id = ""
	st.priority = 50
	st.decision = "allow"
	st.target = "execution"
	st.message = ""
	st.severity = "warning"
	st.enabled = true
}

func (st *listHeaderState) openRule(line string) {
	st.reset()
	st.inRule = true
	parts := strings.Fields(line)
	if len(parts) >= 2 && parts[1] != "{" {
		st.id = parts[1]
	}
}

func (st *listHeaderState) toRule(filePath string) listRule {
	return listRule{
		ID:       st.id,
		Priority: st.priority,
		Decision: st.decision,
		Target:   st.target,
		Enabled:  st.enabled,
		Severity: st.severity,
		Message:  st.message,
		File:     filePath,
	}
}

func (st *listHeaderState) applyBodyLine(line string) {
	upper := strings.ToUpper(line)
	parts := strings.Fields(line)

	switch {
	case strings.HasPrefix(upper, "PRIORITY ") && len(parts) >= 2:
		var p int
		if _, err := fmt.Sscanf(parts[1], "%d", &p); err == nil {
			st.priority = p
		}
	case strings.HasPrefix(upper, "SEVERITY ") && len(parts) >= 2:
		st.severity = strings.ToLower(parts[1])
	case strings.HasPrefix(upper, "ENABLED ") && len(parts) >= 2:
		st.enabled = strings.ToLower(parts[1]) != "false"
	case strings.HasPrefix(upper, "MESSAGE "):
		st.message = extractQuotedValue(line[len("MESSAGE "):])
	default:
		st.applyDecisionLine(upper, parts)
	}
}

func (st *listHeaderState) applyDecisionLine(upper string, parts []string) {
	for _, dec := range []string{"DENY", "ALLOW", "LOG", "SHADOW", "ASK", "FORCE"} {
		if strings.HasPrefix(upper, dec+" ") && len(parts) >= 2 {
			st.decision = strings.ToLower(dec)
			st.target = strings.ToLower(parts[1])
			break
		}
	}
}

func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}
