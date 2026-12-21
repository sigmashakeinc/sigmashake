package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/spf13/cobra"
)

func newAllowCmd() *cobra.Command {
	var (
		override    bool
		domainFlag  bool
		packageFlag bool
		manager     string
		nonInteract bool
		reconcile   bool
	)

	cmd := &cobra.Command{
		Use:   "allow [value...]",
		Short: "Add domains or packages to the allowlist",
		Long: `ssg allow — add one or more domains or packages to the allowlist.

With arguments (non-interactive):
  ssg allow example.com *.api.example.com
  ssg allow "npm install lodash" "pip install requests"
  ssg allow lodash --package --manager npm
  ssg allow example.com --override            # priority 110

An owned domain (a domain that you run, with no approval for any request) is not
set here. Use the Network tab of the dashboard. A plain 'ssg allow DOMAIN' of a
domain that has an owned rule is refused, so it never replaces the owned rule
with the narrower form.

Without arguments on a TTY (interactive):
  ssg allow                                   # checklist of recent pending ASK items

Non-TTY with no arguments exits with an error (no hang in CI).

Export DB-only orphan allow rules back into the allowlist file:
  ssg allow --reconcile

Each committed entry writes or updates a rule block in:
  ~/.sigmashake/rules/allowlist.rules

The daemon picks up changes immediately via rules.db mtime-triggered reload —
no manual 'ssg rule sync' required after allow.`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			forceKind, err := allowResolveKind(domainFlag, packageFlag)
			if err != nil {
				return err
			}

			rulesDir := config.Path("rules")
			if err := os.MkdirAll(rulesDir, 0o755); err != nil {
				return fmt.Errorf("cannot create rules dir %s: %w", rulesDir, err)
			}
			allowlistFile := filepath.Join(rulesDir, "allowlist.rules")

			if reconcile {
				n, err := allowReconcileOrphans(allowlistFile)
				if err != nil {
					return fmt.Errorf("reconcile failed: %w", err)
				}
				fmt.Printf("Reconciled %d orphan allow rule(s) → %s\n", n, allowlistFile)
				return nil
			}

			if len(args) > 0 {
				return runAllowBatch(args, forceKind, manager, override, allowlistFile)
			}
			if nonInteract {
				return fmt.Errorf("no entries provided (--non-interactive requires explicit arguments)")
			}
			if !allowIsTTY() {
				return fmt.Errorf("no entries provided — in non-TTY mode supply values as arguments (e.g. ssg allow example.com)")
			}
			return runAllowInteractive(allowlistFile, override)
		},
	}

	cmd.Flags().BoolVar(&override, "override", false,
		"Use override tier (priority 110) — outranks block/ask guards")
	cmd.Flags().BoolVar(&domainFlag, "domain", false, "Force domain kind")
	cmd.Flags().BoolVar(&packageFlag, "package", false, "Force package kind")
	cmd.Flags().StringVar(&manager, "manager", "",
		"Package manager (npm|pnpm|yarn|pip|cargo|brew|apt) — used when kind=package")
	cmd.Flags().BoolVarP(&nonInteract, "non-interactive", "n", false,
		"Never show interactive checklist; require explicit args")
	cmd.Flags().BoolVar(&reconcile, "reconcile", false,
		"Export DB-only allow rules (source_file=NULL) back into the allowlist file and make them file-backed")

	return cmd
}

func allowResolveKind(domainFlag, packageFlag bool) (string, error) {
	switch {
	case domainFlag && packageFlag:
		return "", fmt.Errorf("--domain and --package are mutually exclusive")
	case domainFlag:
		return "domain", nil
	case packageFlag:
		return "package", nil
	}
	return "", nil
}

func runAllowBatch(args []string, forceKind, manager string, override bool, allowlistFile string) error {
	entries := make([]allowrule.EntryInput, 0, len(args))
	for _, v := range args {
		kind := forceKind
		if kind == "" {
			kind = allowDetectKind(v)
		}
		entries = append(entries, allowrule.EntryInput{
			Kind:     kind,
			Value:    v,
			Manager:  manager,
			Wildcard: kind == "domain" && strings.HasPrefix(strings.TrimSpace(v), "*."),
			Override: override,
		})
	}

	syncer, stored, closeDB := allowMakeDBSyncer()
	defer closeDB()

	results := make([]allowrule.EntryResult, 0, len(entries))
	for _, e := range entries {
		results = append(results, allowrule.CommitEntryWith(e, allowlistFile, syncer, stored))
	}

	allowPrintResults(results)

	for _, r := range results {
		if r.Status == "error" {
			return &allowExitError{code: 1, msg: "one or more entries failed"}
		}
	}
	return nil
}

func runAllowInteractive(allowlistFile string, override bool) error {
	pending, err := allowFetchPending()
	if err != nil || len(pending) == 0 {
		allowPrintNoPending(err)
		return nil
	}

	fmt.Printf("Found %d pending ASK item(s). Toggle with number, commit with 'c', quit with 'q'.\n\n", len(pending))

	candidates := allowBuildCandidates(pending)
	if len(candidates) == 0 {
		fmt.Println("Pending items do not suggest any domain or package entries.")
		fmt.Println("Use explicit arguments: ssg allow example.com")
		return nil
	}

	syncer, stored, closeDB := allowMakeDBSyncer()
	defer closeDB()

	reader := bufio.NewReader(os.Stdin)
	for {
		allowPrintCandidates(candidates, override)
		fmt.Printf("\nToggle [1-%d] / (c)ommit / (q)uit: ", len(candidates))
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		switch strings.ToLower(line) {
		case "c", "commit":
			return allowCommitChecked(candidates, override, allowlistFile, syncer, stored)
		case "q", "quit", "exit":
			fmt.Println("Aborted.")
			return nil
		default:
			allowToggleCandidate(line, candidates)
		}
	}
}

type allowCandidateItem struct {
	label    string
	entry    allowrule.EntryInput
	selected bool
}

func allowPrintNoPending(err error) {
	fmt.Println("No pending ASK items found. Supply arguments to add entries directly:")
	fmt.Println("  ssg allow example.com")
	fmt.Println("  ssg allow \"npm install lodash\"")
	if err != nil {
		fmt.Fprintf(os.Stderr, "  (daemon not reachable: %v)\n", err)
	}
}

func allowBuildCandidates(pending []allowPendingItem) []allowCandidateItem {
	var candidates []allowCandidateItem
	for _, p := range pending {
		for _, s := range allowSuggestFromPending(p) {
			label := fmt.Sprintf("[%s] %s (%s)", p.Tool, s.Value, s.Kind)
			candidates = append(candidates, allowCandidateItem{label: label, entry: s, selected: true})
		}
	}
	return candidates
}

func allowPrintCandidates(candidates []allowCandidateItem, override bool) {
	fmt.Println()
	for i, c := range candidates {
		mark := " "
		if c.selected {
			mark = "✓"
		}
		overrideSuffix := ""
		if override {
			overrideSuffix = " [override]"
		}
		fmt.Printf("  %d. [%s] %s%s\n", i+1, mark, c.label, overrideSuffix)
	}
}

func allowCommitChecked(candidates []allowCandidateItem, override bool, allowlistFile string, syncer allowrule.DBSyncer, stored allowrule.StoredDomainFunc) error {
	var checked []allowrule.EntryInput
	for _, c := range candidates {
		if c.selected {
			e := c.entry
			e.Override = override
			checked = append(checked, e)
		}
	}
	if len(checked) == 0 {
		fmt.Println("Nothing selected.")
		return nil
	}
	results := make([]allowrule.EntryResult, 0, len(checked))
	for _, e := range checked {
		results = append(results, allowrule.CommitEntryWith(e, allowlistFile, syncer, stored))
	}
	allowPrintResults(results)
	for _, r := range results {
		if r.Status == "error" {
			return &allowExitError{code: 1, msg: "one or more entries failed"}
		}
	}
	return nil
}

func allowToggleCandidate(line string, candidates []allowCandidateItem) {
	var idx int
	if n, err2 := fmt.Sscan(line, &idx); n == 1 && err2 == nil && idx >= 1 && idx <= len(candidates) {
		candidates[idx-1].selected = !candidates[idx-1].selected
	} else if line != "" {
		fmt.Printf("Unknown input %q — enter a number, 'c' to commit, 'q' to quit.\n", line)
	}
}

func allowMakeDBSyncer() (allowrule.DBSyncer, allowrule.StoredDomainFunc, func()) {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return nil, nil, func() {}
	}
	syncer := func(ruleID, decision, target, message, sourceFile, block string, override bool) {
		rule, perr := rulesync.RuleFromBlock(block, sourceFile)
		if perr == nil && rule.ID != ruleID {
			perr = fmt.Errorf("rule block id %q does not match", rule.ID)
		}
		if perr != nil {
			fmt.Fprintf(os.Stderr, "allow: could not sync %s to the rules DB: %v\n", ruleID, perr)
			return
		}
		rule.Priority = allowrule.PriorityStandard
		if override {
			rule.Priority = allowrule.PriorityOverride
		}
		sf := sourceFile
		rule.Severity = "info"
		rule.Decision = decision
		rule.Target = target
		rule.Message = message
		rule.Enabled = 1
		rule.SourceFile = &sf
		if uerr := database.UpsertRule(context.Background(), rule); uerr != nil {
			fmt.Fprintf(os.Stderr, "allow: could not sync %s to the rules DB: %v\n", ruleID, uerr)
		}
	}
	return syncer, allowrule.DBStoredDomain(context.Background(), database), func() { _ = database.Close() }
}

func allowReconcileOrphans(allowlistFile string) (int, error) {
	database, err := db.Open(config.DBPath())
	if err != nil {
		return 0, fmt.Errorf("open DB: %w", err)
	}
	defer func() { _ = database.Close() }()

	orphans, err := allowQueryOrphans(database)
	if err != nil {
		return 0, err
	}

	if err := os.MkdirAll(filepath.Dir(allowlistFile), 0o755); err != nil {
		return 0, fmt.Errorf("create rules dir: %w", err)
	}

	reconciled := 0
	for _, o := range orphans {
		block, berr := allowReconstructBlockWidened(o.id, o.priority, allowrule.GroupsWidened(o.groups))
		if berr != nil {
			fmt.Fprintf(os.Stderr, "ssg allow --reconcile: skipping %s: %v\n", o.id, berr)
			continue
		}
		if _, werr := allowrule.AllowlistUpsertBlock(allowlistFile, o.id, block); werr != nil {
			return reconciled, fmt.Errorf("write block %s: %w", o.id, werr)
		}
		if _, uerr := database.SQLDB().ExecContext(context.Background(),
			`UPDATE rules SET source_file = ? WHERE id = ?`, allowlistFile, o.id); uerr != nil {
			return reconciled, fmt.Errorf("update source_file for %s: %w", o.id, uerr)
		}
		reconciled++
	}
	return reconciled, nil
}

type allowOrphanRow struct {
	id       string
	priority int
	groups   string
}

func allowQueryOrphans(database *db.DB) ([]allowOrphanRow, error) {
	rows, qErr := database.SQLDB().QueryContext(context.Background(),
		`SELECT id, priority, "groups" FROM rules
		 WHERE (id LIKE 'allow-domain-%' OR id LIKE 'allow-pkg-%')
		 AND (source_file IS NULL OR source_file = '')
		 AND "groups" NOT LIKE '%OWNED\_EGRESS%' ESCAPE '\'`)
	if qErr != nil {
		return nil, fmt.Errorf("query orphan allow rules: %w", qErr)
	}

	var orphans []allowOrphanRow
	for rows.Next() {
		var o allowOrphanRow
		if err := rows.Scan(&o.id, &o.priority, &o.groups); err != nil {
			_ = rows.Close()
			return nil, err
		}
		orphans = append(orphans, o)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return orphans, nil
}

func allowReconstructBlock(id string, priority int) (string, error) {
	return allowReconstructBlockWidened(id, priority, false)
}

func allowReconstructBlockWidened(id string, priority int, widened bool) (string, error) {
	override := priority >= allowrule.PriorityOverride

	switch {
	case strings.HasPrefix(id, "allow-domain-wild-"):
		slug := strings.TrimPrefix(id, "allow-domain-wild-")
		host := allowSlugToHost(slug)
		p, err := allowrule.ParseStoredDomain("*." + host)
		if err != nil {
			return "", fmt.Errorf("reconstruct wildcard domain from %q: %w", id, err)
		}
		return allowrule.RulesBlockForDomain(p, allowrule.DomainRuleOptions{Override: override, Widened: widened})

	case strings.HasPrefix(id, "allow-domain-"):
		slug := strings.TrimPrefix(id, "allow-domain-")
		host := allowSlugToHost(slug)
		p, err := allowrule.ParseStoredDomain(host)
		if err != nil {
			return "", fmt.Errorf("reconstruct domain from %q: %w", id, err)
		}
		return allowrule.RulesBlockForDomain(p, allowrule.DomainRuleOptions{Override: override, Widened: widened})

	case strings.HasPrefix(id, "allow-pkg-"):
		idBody := strings.TrimPrefix(id, "allow-pkg-")
		idx := strings.Index(idBody, "-")
		if idx < 0 {
			return "", fmt.Errorf("malformed package rule id %q: expected allow-pkg-<manager>-<name>", id)
		}
		manager := idBody[:idx]
		name := idBody[idx+1:]
		p, err := allowrule.ParsePackageInput(manager + " install " + name)
		if err != nil {
			return "", fmt.Errorf("reconstruct package from %q: %w", id, err)
		}
		return allowrule.RulesBlockForPackage(p, allowrule.PackageRuleOptions{Override: override})
	}

	return "", fmt.Errorf("not a recognizable allowlist rule id: %q", id)
}

func allowSlugToHost(slug string) string {
	knownTLDs := []string{"com", "io", "net", "org", "dev", "co", "uk", "gov", "edu", "app"}
	parts := strings.Split(slug, "-")
	if len(parts) >= 2 {
		last := parts[len(parts)-1]
		for _, tld := range knownTLDs {
			if last == tld {
				return strings.Join(parts[:len(parts)-1], ".") + "." + last
			}
		}
	}
	return strings.ReplaceAll(slug, "-", ".")
}

func allowDetectKind(v string) string {
	lower := strings.ToLower(strings.TrimSpace(v))
	for _, verb := range []string{"npm ", "pnpm ", "yarn ", "pip ", "pip3 ", "cargo ", "brew ", "apt ", "apt-get "} {
		if strings.HasPrefix(lower, verb) {
			return "package"
		}
	}
	return "domain"
}

func allowPrintResults(results []allowrule.EntryResult) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tRULE ID\tVALUE\tERROR")
	for _, entry := range results {
		for _, r := range append([]allowrule.EntryResult{entry}, entry.Related...) {
			allowPrintRow(w, r)
		}
	}
	_ = w.Flush()
}

func allowPrintRow(w io.Writer, r allowrule.EntryResult) {
	errMsg := r.Error
	if errMsg == "" {
		errMsg = "-"
	}
	ruleID := r.RuleID
	if ruleID == "" {
		ruleID = "-"
	}
	status := r.Status
	switch status {
	case "created":
		status = "created ✓"
	case "updated":
		status = "updated ✓"
	case "error":
		status = "error ✗"
	}
	fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", status, ruleID, r.Input.Value, errMsg)
}

func allowIsTTY() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

type allowPendingItem struct {
	ID    string         `json:"id"`
	Tool  string         `json:"tool"`
	Input map[string]any `json:"input"`
}

var allowPendingAPIBase = "http://127.0.0.1:7901"

func allowFetchPending() ([]allowPendingItem, error) {
	tok := dashReadTokenFile()
	if tok == nil || tok.Token == "" {
		return nil, fmt.Errorf("dashboard token not found (daemon not running?)")
	}
	token := tok.Token

	req, err := http.NewRequest(http.MethodGet, allowPendingAPIBase+"/api/json/pending", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-SigmaShake-Token", token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("daemon not reachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("daemon returned HTTP %d", resp.StatusCode)
	}

	var out struct {
		Pending []allowPendingItem `json:"pending"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode pending response: %w", err)
	}
	return out.Pending, nil
}

func allowSuggestFromPending(p allowPendingItem) []allowrule.EntryInput {
	tool := strings.ToLower(p.Tool)

	switch {
	case strings.Contains(tool, "fetch") || strings.Contains(tool, "web") || strings.Contains(tool, "curl"):
		return allowSuggestDomains(p)

	case strings.Contains(tool, "bash") || strings.Contains(tool, "shell") ||
		strings.Contains(tool, "exec") || strings.Contains(tool, "run"):
		return allowSuggestPackages(p)
	}
	return nil
}

func allowSuggestDomains(p allowPendingItem) []allowrule.EntryInput {
	var out []allowrule.EntryInput
	rawURL := allowExtractString(p.Input, "url", "query")
	if rawURL == "" {
		return nil
	}
	host := allowExtractHost(rawURL)
	if host == "" {
		return nil
	}
	out = append(out, allowrule.EntryInput{Kind: "domain", Value: host})
	if parent := allowParentDomain(host); parent != "" {
		out = append(out, allowrule.EntryInput{Kind: "domain", Value: "*." + parent, Wildcard: true})
	}
	return out
}

func allowSuggestPackages(p allowPendingItem) []allowrule.EntryInput {
	var out []allowrule.EntryInput
	cmd := allowExtractString(p.Input, "command", "cmd")
	if cmd == "" {
		return nil
	}
	for _, line := range strings.Split(cmd, "\n") {
		line = strings.TrimSpace(line)
		if allowDetectKind(line) == "package" {
			out = append(out, allowrule.EntryInput{Kind: "package", Value: line})
		}
	}
	return out
}

func allowExtractString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok2 := v.(string); ok2 && s != "" {
				return s
			}
		}
	}
	return ""
}

func allowExtractHost(rawURL string) string {
	s := rawURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if i := strings.IndexAny(s, "/\\?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		suffix := s[i+1:]
		allDigits := len(suffix) > 0
		for _, c := range suffix {
			if c < '0' || c > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			s = s[:i]
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func allowParentDomain(host string) string {
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return ""
	}
	return strings.Join(parts[1:], ".")
}

type allowExitError struct {
	code int
	msg  string
}

func (e *allowExitError) Error() string { return e.msg }
