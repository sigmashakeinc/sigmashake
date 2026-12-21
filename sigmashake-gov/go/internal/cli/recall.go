package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

func newRecallCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "recall [query...]",
		Short: "Surface SSG ambient project knowledge entries",
		Long: `Query the ambient knowledge index.

Without a query: print the compact index (message headline per entry).
With a query: show full detail for matching entries (case-insensitive AND-of-terms over id + message + context).`,
		RunE: func(_ *cobra.Command, args []string) error {
			return runRecall(args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type ambientEntry struct {
	ID         string `json:"id"`
	Priority   int    `json:"priority"`
	Message    string `json:"message"`
	Context    string `json:"context,omitempty"`
	Area       string `json:"area"`
	sourceFile string
}

func runRecall(queryTerms []string, jsonOut bool) error {
	rulesDir := defaultRulesDir()
	entries, err := loadAmbientEntries(rulesDir)
	if err != nil {
		return fmt.Errorf("recall: %w", err)
	}

	query := strings.Join(queryTerms, " ")

	if len(entries) == 0 {
		if jsonOut {
			out := map[string]any{
				"ok":      true,
				"query":   query,
				"count":   0,
				"entries": []any{},
			}
			b, _ := json.Marshal(out)
			fmt.Println(string(b))
			return nil
		}
		fmt.Fprintln(os.Stdout, "No SSG ambient knowledge rules found for this project.")
		fmt.Fprintln(os.Stdout, "Author one with an AMBIENT rule in .sigmashake/rules/ — see `ssg man`.")
		return nil
	}

	if query == "" {
		if jsonOut {
			out := map[string]any{
				"ok":      true,
				"query":   "",
				"count":   len(entries),
				"entries": entries,
			}
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Println(buildKnowledgeDigest(entries))
		return nil
	}

	matches := recallMatches(entries, query)
	if jsonOut {
		out := map[string]any{
			"ok":      true,
			"query":   query,
			"count":   len(matches),
			"entries": matches,
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(matches) == 0 {
		fmt.Fprintf(os.Stdout, "No knowledge entry matches \"%s\".\n", query)
		fmt.Fprintln(os.Stdout, "Run `ssg recall` with no arguments to see the full index.")
		return nil
	}

	plural := "entries"
	if len(matches) == 1 {
		plural = "entry"
	}
	formatted := make([]string, len(matches))
	for i, e := range matches {
		formatted[i] = formatKnowledgeEntry(e)
	}
	fmt.Fprintf(os.Stdout, "# ssg recall \"%s\" — %d %s\n\n", query, len(matches), plural)
	fmt.Fprintf(os.Stdout, "%s\n", strings.Join(formatted, "\n\n"))
	return nil
}

func formatKnowledgeEntry(e ambientEntry) string {
	head := fmt.Sprintf("### %s  [%s]", e.ID, e.Area)
	if e.Context != "" {
		return fmt.Sprintf("%s\n%s\n\n%s", head, e.Message, e.Context)
	}
	return fmt.Sprintf("%s\n%s", head, e.Message)
}

func loadAmbientEntries(rulesDir string) ([]ambientEntry, error) {
	var entries []ambientEntry

	if _, err := os.Stat(rulesDir); err != nil {
		return nil, nil
	}

	err := filepath.WalkDir(rulesDir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fileEntries := parseAmbientBlocks(string(data), path)
		entries = append(entries, fileEntries...)
		return nil
	})
	return entries, err
}

func parseAmbientBlocks(src, sourceFile string) []ambientEntry {
	var out []ambientEntry
	lines := strings.Split(src, "\n")

	st := &ambientParseState{}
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
			out = st.closeRule(out, sourceFile)
			continue
		}

		if !st.inRule {
			continue
		}

		st.applyBodyLine(line)
	}
	return out
}

type ambientParseState struct {
	inRule    bool
	isAmbient bool
	id        string
	priority  int
	message   string
	ctx       string
}

func (st *ambientParseState) reset() {
	st.inRule = false
	st.isAmbient = false
	st.id = ""
	st.priority = 50
	st.message = ""
	st.ctx = ""
}

func (st *ambientParseState) closeRule(out []ambientEntry, sourceFile string) []ambientEntry {
	if st.isAmbient && st.id != "" {
		out = append(out, ambientEntry{
			ID:         st.id,
			Priority:   st.priority,
			Message:    st.message,
			Context:    st.ctx,
			Area:       deriveArea(sourceFile),
			sourceFile: sourceFile,
		})
	}
	st.reset()
	return out
}

func (st *ambientParseState) openRule(line string) {
	st.reset()
	st.inRule = true
	parts := strings.Fields(line)
	if len(parts) >= 2 && parts[1] != "{" {
		st.id = parts[1]
	}
}

func (st *ambientParseState) applyBodyLine(line string) {
	upper := strings.ToUpper(line)

	if upper == "AMBIENT" {
		st.isAmbient = true
		return
	}

	if strings.HasPrefix(upper, "PRIORITY ") {
		var p int
		if _, err := fmt.Sscanf(line[len("priority "):], "%d", &p); err == nil {
			st.priority = p
		}
		return
	}

	if strings.HasPrefix(upper, "MESSAGE ") {
		st.message = decodeAmbientEscapes(extractQuotedValue(line[len("MESSAGE "):]))
		return
	}

	if strings.HasPrefix(upper, "CONTEXT ") {
		st.ctx = decodeAmbientEscapes(extractQuotedValue(line[len("CONTEXT "):]))
	}
}

func extractQuotedValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

func deriveArea(sourceFile string) string {
	base := sourceFile
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".rules")
	if strings.HasPrefix(base, "mem_") || strings.HasPrefix(base, "mem-") {
		base = base[len("mem_"):]
	}
	label := strings.TrimSpace(base)
	if label == "" {
		return "general"
	}
	return label
}

func groupKnowledge(entries []ambientEntry) ([]string, map[string][]ambientEntry) {
	groups := map[string][]ambientEntry{}
	for _, e := range entries {
		groups[e.Area] = append(groups[e.Area], e)
	}
	for area := range groups {
		bucket := groups[area]
		sort.SliceStable(bucket, func(i, j int) bool {
			if bucket[i].Priority != bucket[j].Priority {
				return bucket[i].Priority > bucket[j].Priority
			}
			return bucket[i].ID < bucket[j].ID
		})
		groups[area] = bucket
	}
	areas := make([]string, 0, len(groups))
	for area := range groups {
		areas = append(areas, area)
	}
	sort.Strings(areas)
	return areas, groups
}

func buildKnowledgeDigest(entries []ambientEntry) string {
	if len(entries) == 0 {
		return ""
	}
	areas, groups := groupKnowledge(entries)
	lines := []string{
		fmt.Sprintf("# SSG Project Knowledge — %d entries", len(entries)),
		"Established facts and runbooks for this repo, governed by SSG ambient " +
			"rules. Each line below is one entry headline; for the full detail or " +
			"runbook on any entry, run `ssg recall <id-or-keyword>` (e.g. " +
			"`ssg recall navi tts`).",
	}
	for _, area := range areas {
		bucket := groups[area]
		lines = append(lines, "", fmt.Sprintf("## %s — %d", area, len(bucket)))
		for _, e := range bucket {
			lines = append(lines, fmt.Sprintf("- %s · %s", e.ID, e.Message))
		}
	}
	return strings.Join(lines, "\n")
}

func buildKnowledgeDigestCompact(entries []ambientEntry) string {
	if len(entries) == 0 {
		return ""
	}
	areas, groups := groupKnowledge(entries)
	lines := []string{
		fmt.Sprintf("# SSG Project Knowledge — %d entries (ids by area)", len(entries)),
		"For the full detail or runbook of any entry, run " +
			"`ssg recall <id|area|keyword>` before you work on that topic.",
	}
	for _, area := range areas {
		ids := make([]string, len(groups[area]))
		for i, e := range groups[area] {
			ids[i] = e.ID
		}
		lines = append(lines, fmt.Sprintf("## %s: %s", area, strings.Join(ids, ", ")))
	}
	return strings.Join(lines, "\n")
}

func recallMatches(entries []ambientEntry, query string) []ambientEntry {
	terms := strings.Fields(strings.ToLower(query))
	var out []ambientEntry
	for _, e := range entries {
		haystack := strings.ToLower(e.ID + " " + e.Area + " " + e.Message + " " + e.Context)
		match := true
		for _, t := range terms {
			if !strings.Contains(haystack, t) {
				match = false
				break
			}
		}
		if match {
			out = append(out, e)
		}
	}
	return out
}

func decodeAmbientEscapes(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				sb.WriteByte('\n')
				i++
				continue
			case '"', '\\':
				sb.WriteByte(s[i+1])
				i++
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}
