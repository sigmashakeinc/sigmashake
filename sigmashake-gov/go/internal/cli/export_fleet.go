package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	fleetPayloadOrgSlug      = "sigmashake"
	fleetPayloadMaxBytes     = 512 * 1024
	fleetPayloadGlobalFile   = "global-db.rules"
	fleetPayloadKernelSource = "ssg:sealed-kernel"
)

var fleetPayloadNameRE = lazyRe(`(?i)[^a-z0-9._-]`)

type fleetPayloadRule struct {
	ID         string          `json:"id"`
	Priority   int             `json:"priority"`
	Severity   string          `json:"severity"`
	Decision   string          `json:"decision"`
	Target     string          `json:"target"`
	Groups     json.RawMessage `json:"groups"`
	Message    string          `json:"message"`
	Prompt     *string         `json:"prompt,omitempty"`
	Substitute *string         `json:"substitute,omitempty"`
	Context    *string         `json:"context,omitempty"`
	Run        *string         `json:"run,omitempty"`
	Webhook    *string         `json:"webhook,omitempty"`
	Category   *string         `json:"category,omitempty"`
	Tags       json.RawMessage `json:"tags,omitempty"`
	Enabled    bool            `json:"enabled"`
	Exceptions json.RawMessage `json:"exceptions,omitempty"`
	SourceFile *string         `json:"source_file"`
}

type fleetPayload struct {
	Name           string  `json:"name"`
	PriorityLayer  int     `json:"priority_layer"`
	TeamID         *string `json:"team_id"`
	ProjectPattern *string `json:"project_pattern"`
	RulesContent   string  `json:"rules_content"`
}

type fleetManifestEntry struct {
	File   string `json:"file"`
	Policy string `json:"policy"`
	Rules  int    `json:"rules"`
	Bytes  int    `json:"bytes"`
}

type fleetManifest struct {
	OrgSlug           string               `json:"org_slug"`
	GeneratedAt       string               `json:"generated_at"`
	TotalRules        int                  `json:"total_rules"`
	TotalPolicies     int                  `json:"total_policies"`
	InvalidRules      int                  `json:"invalid_rules"`
	OversizedPolicies []string             `json:"oversized_policies"`
	Policies          []fleetManifestEntry `json:"policies"`
}

func fleetPayloadJSON(v any, indent bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func fleetPayloadOpt(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}
	return p
}

func fleetPayloadRaw(p *string) json.RawMessage {
	if p == nil || strings.TrimSpace(*p) == "" || !json.Valid([]byte(*p)) {
		return nil
	}
	return json.RawMessage(*p)
}

type fleetRunHook struct {
	run, webhook string
}

type fleetRunHooks map[string]fleetRunHook

func fleetRunHookKey(sourceFile *string, id string) string {
	if sourceFile == nil {
		return "\x00" + id
	}
	return *sourceFile + "\x00" + id
}

func fleetPayloadRunHooks(dirs ...string) fleetRunHooks {
	hooks := fleetRunHooks{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
				return nil
			}
			fleetPayloadFileHooks(hooks, path)
			return nil
		})
	}
	return hooks
}

func fleetPayloadFileHooks(hooks fleetRunHooks, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	parsed, err := rules.ParseRulesText(string(data), path)
	if err != nil {
		return
	}
	for _, pr := range parsed {
		if pr.Run != "" || pr.Webhook != "" {
			p := path
			hooks[fleetRunHookKey(&p, pr.ID)] = fleetRunHook{run: pr.Run, webhook: pr.Webhook}
		}
	}
}

func fleetPayloadFromDB(r db.Rule, hooks fleetRunHooks) fleetPayloadRule {
	groups := json.RawMessage(r.Groups)
	if !json.Valid(groups) {
		groups = json.RawMessage("[]")
	}
	h := hooks[fleetRunHookKey(r.SourceFile, r.ID)]
	return fleetPayloadRule{
		ID: r.ID, Priority: r.Priority, Severity: r.Severity, Decision: r.Decision,
		Target: r.Target, Groups: groups, Message: r.Message,
		Prompt: fleetPayloadOpt(r.Prompt), Substitute: fleetPayloadOpt(r.Substitute),
		Context: fleetPayloadOpt(r.Context), Category: fleetPayloadOpt(r.Category),
		Run: fleetPayloadOpt(&h.run), Webhook: fleetPayloadOpt(&h.webhook),
		Tags: fleetPayloadRaw(r.Tags), Enabled: r.Enabled != 0,
		Exceptions: fleetPayloadRaw(r.ExceptionsJSON),
	}
}

func fleetPayloadInvalid(r db.Rule) bool {
	switch r.Decision {
	case "allow", "block", "log", "shadow", "ask", "force":
	default:
		return true
	}
	switch r.Target {
	case "execution", "read", "write", "edit", "search", "agent", "network", "any":
	default:
		return true
	}
	return r.ID == ""
}

func fleetPayloadUnder(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func fleetPayloadSkipRow(r db.Rule) bool {
	if r.SourceFile == nil {
		return false
	}
	return *r.SourceFile == fleetPayloadKernelSource ||
		fleetPayloadUnder(*r.SourceFile, rulesync.FleetRulesRoot())
}

func fleetPayloadFileRules() []db.Rule {
	var out []db.Rule
	index := map[string]int{}
	for _, r := range rulesync.LoadFileBacked() {
		if i, ok := index[r.ID]; ok {
			out[i] = r
			continue
		}
		index[r.ID] = len(out)
		out = append(out, r)
	}
	return out
}

func fleetPayloadDBRules(fileIDs map[string]bool) []db.Rule {
	if _, err := os.Stat(config.DBPath()); err != nil {
		return nil
	}
	database, err := db.Open(config.DBPath())
	if err != nil {
		return nil
	}
	defer database.Close()
	rows, err := database.ListRules(context.Background())
	if err != nil {
		return nil
	}
	var out []db.Rule
	for _, r := range rows {
		if !fileIDs[r.ID] && !fleetPayloadSkipRow(r) {
			out = append(out, r)
		}
	}
	return out
}

func fleetPayloadEffectiveRules() []db.Rule {
	files := fleetPayloadFileRules()
	ids := make(map[string]bool, len(files))
	for _, r := range files {
		ids[r.ID] = true
	}
	base := append(files, fleetPayloadDBRules(ids)...)
	merged := evalMergeGlobalStoreRules(base, false)
	out := base
	for _, r := range merged[len(base):] {
		if !fleetPayloadSkipRow(r) {
			out = append(out, r)
		}
	}
	return out
}

func fleetPayloadGroupKey(r db.Rule) string {
	if r.SourceFile == nil || *r.SourceFile == "" {
		return fleetPayloadGlobalFile
	}
	return filepath.Base(*r.SourceFile)
}

func fleetPayloadWrite(path string, v any) error {
	b, err := fleetPayloadJSON(v, true)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func fleetPayloadPolicy(file string, rules []db.Rule, hooks fleetRunHooks) (fleetPayload, fleetManifestEntry, error) {
	portable := make([]fleetPayloadRule, 0, len(rules))
	for _, r := range rules {
		portable = append(portable, fleetPayloadFromDB(r, hooks))
	}
	content, err := fleetPayloadJSON(portable, false)
	if err != nil {
		return fleetPayload{}, fleetManifestEntry{}, err
	}
	name := "local:" + strings.TrimSuffix(file, ".rules")
	p := fleetPayload{Name: name, RulesContent: string(content)}
	return p, fleetManifestEntry{File: file, Policy: name, Rules: len(rules), Bytes: len(content)}, nil
}

func fleetPayloadGroups(rules []db.Rule) (map[string][]db.Rule, []string) {
	groups := map[string][]db.Rule{}
	for _, r := range rules {
		k := fleetPayloadGroupKey(r)
		groups[k] = append(groups[k], r)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return groups, keys
}

func fleetPayloadManifest(entries []fleetManifestEntry, total, invalid int) fleetManifest {
	big := []string{}
	for _, e := range entries {
		if e.Bytes > fleetPayloadMaxBytes {
			big = append(big, e.Policy)
		}
	}
	return fleetManifest{
		OrgSlug: fleetPayloadOrgSlug, GeneratedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		TotalRules: total, TotalPolicies: len(entries), InvalidRules: invalid,
		OversizedPolicies: big, Policies: entries,
	}
}

func runExportFleetPayload(rules []db.Rule, hooks fleetRunHooks, outDir string) error {
	policyDir := filepath.Join(outDir, "policies")
	if err := os.MkdirAll(policyDir, 0o755); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	groups, keys := fleetPayloadGroups(rules)
	entries := []fleetManifestEntry{}
	invalid := 0
	for _, file := range keys {
		for _, r := range groups[file] {
			if fleetPayloadInvalid(r) {
				invalid++
				fmt.Fprintf(os.Stderr, "  x %s: unknown decision or target\n", r.ID)
			}
		}
		p, entry, err := fleetPayloadPolicy(file, groups[file], hooks)
		if err != nil {
			return fmt.Errorf("export: %w", err)
		}
		name := fleetPayloadNameRE().ReplaceAllString(file, "_") + ".json"
		if err := fleetPayloadWrite(filepath.Join(policyDir, name), p); err != nil {
			return fmt.Errorf("export: %w", err)
		}
		entries = append(entries, entry)
	}
	return fleetPayloadWriteSummary(rules, hooks, entries, invalid, outDir)
}

func fleetPayloadWriteSummary(rules []db.Rule, hooks fleetRunHooks, entries []fleetManifestEntry, invalid int, outDir string) error {
	all := make([]fleetPayloadRule, 0, len(rules))
	for _, r := range rules {
		all = append(all, fleetPayloadFromDB(r, hooks))
	}
	if err := fleetPayloadWrite(filepath.Join(outDir, "all-rules.json"), all); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	m := fleetPayloadManifest(entries, len(rules), invalid)
	if err := fleetPayloadWrite(filepath.Join(outDir, "manifest.json"), m); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	fmt.Printf("Effective rules exported: %d\n", len(rules))
	fmt.Printf("Policies written:         %d  → %s\n", len(entries), filepath.Join(outDir, "policies"))
	fmt.Printf("Invalid (counted):        %d\n", invalid)
	if len(m.OversizedPolicies) > 0 {
		fmt.Printf("Oversized (>512KB):       %s\n", strings.Join(m.OversizedPolicies, ", "))
	}
	return nil
}

func exportFleetPayload(dir string) error {
	if dir == "" {
		dir = config.Path("fleet-migration")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	hooks := fleetPayloadRunHooks(rulesync.PolicyUserRulesDir(), rulesync.ProjectRulesDir())
	return runExportFleetPayload(fleetPayloadEffectiveRules(), hooks, abs)
}
