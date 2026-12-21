package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/spf13/cobra"
)

func policyDir() string             { return config.Path("policy") }
func policyManifestPath() string    { return filepath.Join(policyDir(), "manifest.toml") }
func policyUserRulesDir() string    { return filepath.Join(policyDir(), "user") }
func policyProfilesDir() string     { return filepath.Join(policyDir(), "profiles") }
func policySessionRulesDir() string { return filepath.Join(policyDir(), "session") }

func policyBuildParanoidGitProfile() string {
	forcePush := "git push --" + "force"
	forceShort := "git push -" + "f"
	resetHard := "git reset --" + "hard"
	cleanFd := "git clean -" + "fd"
	return `rule paranoid-git-block-force-push {
  priority 100
  severity error
  DENY execution
  IF command CONTAINS "` + forcePush + `"
  OR command CONTAINS "` + forceShort + `"
  MESSAGE "Block destructive git history rewrites by default."
}

rule paranoid-git-ask-reset-hard {
  priority 95
  severity error
  ASK execution
  IF command CONTAINS "` + resetHard + `"
  OR command CONTAINS "` + cleanFd + `"
  MESSAGE "Ask before destructive git cleanup commands."
  PROMPT "Approve the destructive git command?"
}
`
}

var policyBuiltInProfiles = map[string]string{
	"cost-efficient-agent": `rule cost-efficient-agent-ask-bulk-network {
  priority 70
  severity warning
  ASK execution
  IF command CONTAINS "npm audit"
  OR command CONTAINS "npm outdated"
  OR command CONTAINS "cargo search"
  MESSAGE "Ask before expensive network-heavy dependency inspection."
  PROMPT "Approve the network-heavy dependency inspection?"
}
`,
	"deploy-guard": `rule deploy-guard-ask-prod-apply {
  priority 90
  severity error
  ASK execution
  IF command CONTAINS "terraform apply"
  OR command CONTAINS "kubectl apply"
  OR command CONTAINS "helm upgrade"
  MESSAGE "Ask before deployment-impacting infrastructure changes."
  PROMPT "Approve the deployment command?"
}
`,
	"no-network": `rule no-network-block-fetch {
  priority 100
  severity error
  DENY execution
  IF command CONTAINS "curl "
  OR command CONTAINS "wget "
  OR command CONTAINS "http "
  MESSAGE "Block direct network fetches unless the user opts in."
}
`,
	"paranoid-git": policyBuildParanoidGitProfile(),
	"safe-coding": `rule safe-coding-ask-package-install {
  priority 85
  severity warning
  ASK execution
  IF command CONTAINS "npm install"
  OR command CONTAINS "pnpm add"
  OR command CONTAINS "yarn add"
  OR command CONTAINS "bun add"
  MESSAGE "Ask before changing project dependencies."
  PROMPT "Approve the dependency installation?"
}
`,
	"strict-secrets": `rule strict-secrets-block-env-write {
  priority 100
  severity error
  DENY write
  IF path ENDS_WITH ".env"
  OR path CONTAINS ".pem"
  OR path CONTAINS ".key"
  MESSAGE "Block writes to common secret-bearing files unless a local rule narrows it."
}
`,
}

func policyListBuiltInProfiles() []string {
	names := make([]string, 0, len(policyBuiltInProfiles))
	for name := range policyBuiltInProfiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func policyGetBuiltInProfile(name string) (string, bool) {
	src, ok := policyBuiltInProfiles[name]
	return src, ok
}

type policyManifest struct {
	activeProfiles       []string
	defaultScope         string
	sessionEnabled       bool
	importLegacyGlobalDb bool
}

func policyDefaultManifest() policyManifest {
	return policyManifest{
		activeProfiles:       []string{},
		defaultScope:         "user-global",
		sessionEnabled:       true,
		importLegacyGlobalDb: true,
	}
}

var policyCommentRe = lazyRe(`#.*$`)

func policyStripTomlComment(value string) string {
	return strings.TrimSpace(policyCommentRe().ReplaceAllString(value, ""))
}

var policyQuotedRe = lazyRe(`"([^"]+)"`)

func policyParseStringArray(raw string) []string {
	matches := policyQuotedRe().FindAllStringSubmatch(policyStripTomlComment(raw), -1)
	seen := map[string]struct{}{}
	out := []string{}
	for _, m := range matches {
		v := m[1]
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func policySerializeManifest(m policyManifest) string {
	sorted := append([]string(nil), m.activeProfiles...)
	sort.Strings(sorted)
	quoted := make([]string, len(sorted))
	for i, name := range sorted {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	profiles := strings.Join(quoted, ", ")

	sessionEnabled := "false"
	if m.sessionEnabled {
		sessionEnabled = "true"
	}
	importLegacy := "false"
	if m.importLegacyGlobalDb {
		importLegacy = "true"
	}

	lines := []string{
		"[policy]",
		fmt.Sprintf("active_profiles = [%s]", profiles),
		fmt.Sprintf("default_scope = %q", m.defaultScope),
		"",
		"[session]",
		fmt.Sprintf("enabled = %s", sessionEnabled),
		"",
		"[compat]",
		fmt.Sprintf("import_legacy_global_db = %s", importLegacy),
		"",
	}
	return strings.Join(lines, "\n")
}

func policyReadManifest() policyManifest {
	data, err := os.ReadFile(policyManifestPath())
	if err != nil {
		return policyDefaultManifest()
	}

	m := policyDefaultManifest()
	section := ""

	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line
			continue
		}

		eqIdx := strings.Index(line, "=")
		if eqIdx == -1 {
			continue
		}
		key := strings.TrimSpace(line[:eqIdx])
		value := strings.TrimSpace(line[eqIdx+1:])

		policyApplyManifestKey(&m, section, key, value)
	}

	return m
}

func policyApplyManifestKey(m *policyManifest, section, key, value string) {
	switch section {
	case "[policy]":
		switch key {
		case "active_profiles":
			m.activeProfiles = policyParseStringArray(value)
		case "default_scope":
			parsed := strings.Trim(policyStripTomlComment(value), `"'`)
			if parsed == "user-global" {
				m.defaultScope = parsed
			}
		}
	case "[session]":
		if key == "enabled" {
			m.sessionEnabled = policyStripTomlComment(value) == "true"
		}
	case "[compat]":
		if key == "import_legacy_global_db" {
			m.importLegacyGlobalDb = policyStripTomlComment(value) == "true"
		}
	}
}

func policyWriteManifest(m policyManifest) error {
	if err := os.MkdirAll(policyDir(), 0o755); err != nil {
		return err
	}
	return atomicWrite(policyManifestPath(), policySerializeManifest(m))
}

func policyEnsureLayout() error {
	for _, d := range []string{policyUserRulesDir(), policyProfilesDir(), policySessionRulesDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if _, err := os.Stat(policyManifestPath()); err != nil {
		return policyWriteManifest(policyDefaultManifest())
	}
	return nil
}

func policyActivateProfile(name string) error {
	src, ok := policyGetBuiltInProfile(name)
	if !ok {
		return fmt.Errorf("Unknown built-in policy profile %q", name)
	}
	if err := policyEnsureLayout(); err != nil {
		return err
	}
	if err := atomicWrite(filepath.Join(policyProfilesDir(), name+".rules"), src); err != nil {
		return err
	}
	m := policyReadManifest()
	m.activeProfiles = policyUniqueSorted(append(m.activeProfiles, name))
	return policyWriteManifest(m)
}

func policyDeactivateProfile(name string) error {
	if err := policyEnsureLayout(); err != nil {
		return err
	}
	m := policyReadManifest()
	filtered := m.activeProfiles[:0:0]
	for _, p := range m.activeProfiles {
		if p != name {
			filtered = append(filtered, p)
		}
	}
	m.activeProfiles = filtered
	if err := policyWriteManifest(m); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(policyProfilesDir(), name+".rules")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func policyUniqueSorted(in []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

type policyEffectiveRule struct {
	ID          string  `json:"id"`
	Priority    int     `json:"priority"`
	Severity    string  `json:"severity"`
	Decision    string  `json:"decision"`
	Target      string  `json:"target"`
	Enabled     bool    `json:"enabled"`
	Message     string  `json:"message"`
	SourceScope *string `json:"source_scope"`
	SourceKind  *string `json:"source_kind"`
	ProfileName *string `json:"profile_name"`
	SourceFile  *string `json:"source_file"`
}

func policyPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func policyAdaptListRule(r listRule, scope, kind, profileName string) policyEffectiveRule {
	return policyEffectiveRule{
		ID:          r.ID,
		Priority:    r.Priority,
		Severity:    r.Severity,
		Decision:    r.Decision,
		Target:      r.Target,
		Enabled:     r.Enabled,
		Message:     r.Message,
		SourceScope: policyPtr(scope),
		SourceKind:  policyPtr(kind),
		ProfileName: policyPtr(profileName),
		SourceFile:  policyPtr(r.File),
	}
}

func policyLoadUserGlobalRules() []policyEffectiveRule {
	rules, _ := rulesFromFiles(policyUserRulesDir())
	out := make([]policyEffectiveRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, policyAdaptListRule(r, "user-global", "user-file", ""))
	}
	return out
}

func policyLoadProfileRules(activeProfiles []string) []policyEffectiveRule {
	if len(activeProfiles) == 0 {
		return nil
	}
	active := map[string]struct{}{}
	for _, p := range activeProfiles {
		active[p] = struct{}{}
	}
	rules, _ := rulesFromFiles(policyProfilesDir())
	out := []policyEffectiveRule{}
	for _, r := range rules {
		if r.File == "" {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(r.File), ".rules")
		if _, ok := active[name]; !ok {
			continue
		}
		out = append(out, policyAdaptListRule(r, "user-global", "profile", name))
	}
	return out
}

func policyAdaptDBRule(r db.Rule, scope, kind string) policyEffectiveRule {
	sourceFile := ""
	if r.SourceFile != nil {
		sourceFile = *r.SourceFile
	}
	return policyEffectiveRule{
		ID:          r.ID,
		Priority:    r.Priority,
		Severity:    r.Severity,
		Decision:    r.Decision,
		Target:      r.Target,
		Enabled:     r.Enabled != 0,
		Message:     r.Message,
		SourceScope: policyPtr(scope),
		SourceKind:  policyPtr(kind),
		ProfileName: nil,
		SourceFile:  policyPtr(sourceFile),
	}
}

func policyLoadLegacyGlobalRules(manifest policyManifest) []policyEffectiveRule {
	if !manifest.importLegacyGlobalDb {
		return nil
	}
	dbCfg := evalReadDatabaseConfig()
	if !dbCfg.globalStore {
		return nil
	}
	globalDB, err := db.Open(dbCfg.globalDBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"[ssg] ⚠ [database].global_store is enabled but the global rule store could not be opened (%s): %v\n",
			dbCfg.globalDBPath, err)
		return nil
	}
	defer globalDB.Close()
	rules, listErr := globalDB.ListRules(context.Background())
	if listErr != nil {
		fmt.Fprintf(os.Stderr,
			"[ssg] ⚠ [database].global_store is enabled but the global rule store could not be read (%s): %v\n",
			dbCfg.globalDBPath, listErr)
		return nil
	}
	out := make([]policyEffectiveRule, 0, len(rules))
	for _, r := range rules {
		r.Priority += dbCfg.globalPriorityOffset
		out = append(out, policyAdaptDBRule(r, "legacy-global", "legacy-db"))
	}
	return out
}

func policyLoadSessionRules(enabled bool) []policyEffectiveRule {
	if !enabled {
		return nil
	}
	rules, _ := rulesFromFiles(policySessionRulesDir())
	out := make([]policyEffectiveRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, policyAdaptListRule(r, "session", "session-file", ""))
	}
	return out
}

func policyLoadProjectRules() []policyEffectiveRule {
	cwd, _ := os.Getwd()
	rulesDir := findRulesDir(cwd)
	rules, _ := rulesFromFiles(rulesDir)
	out := make([]policyEffectiveRule, 0, len(rules))
	for _, r := range rules {
		kind := "project-rule"
		if r.File != "" {
			kind = "project-file"
		}
		out = append(out, policyAdaptListRule(r, "project", kind, ""))
	}
	return out
}

func policyMergeEffectiveRules() []policyEffectiveRule {
	manifest := policyReadManifest()

	userRules := policyLoadUserGlobalRules()
	profileRules := policyLoadProfileRules(manifest.activeProfiles)
	legacyRules := policyLoadLegacyGlobalRules(manifest)
	projectRules := policyLoadProjectRules()

	sessionRules := policyLoadSessionRules(manifest.sessionEnabled)

	merged := make([]policyEffectiveRule, 0,
		len(userRules)+len(profileRules)+len(legacyRules)+len(projectRules)+len(sessionRules))
	merged = append(merged, userRules...)
	merged = append(merged, profileRules...)
	merged = append(merged, legacyRules...)
	merged = append(merged, projectRules...)
	merged = append(merged, sessionRules...)

	seen := map[string]struct{}{}
	deduped := merged[:0:0]
	for _, r := range merged {
		if _, ok := seen[r.ID]; ok {
			continue
		}
		seen[r.ID] = struct{}{}
		deduped = append(deduped, r)
	}
	return deduped
}

type policyStatus struct {
	PolicyDir                string   `json:"policy_dir"`
	ManifestPath             string   `json:"manifest_path"`
	UserRulesDir             string   `json:"user_rules_dir"`
	ProfilesDir              string   `json:"profiles_dir"`
	SessionRulesDir          string   `json:"session_rules_dir"`
	ActiveProfiles           []string `json:"active_profiles"`
	AvailableProfiles        []string `json:"available_profiles"`
	DefaultScope             string   `json:"default_scope"`
	SessionEnabled           bool     `json:"session_enabled"`
	ImportLegacyGlobalDb     bool     `json:"import_legacy_global_db"`
	LegacyGlobalStoreEnabled bool     `json:"legacy_global_store_enabled"`
}

func policyGetStatus() policyStatus {
	m := policyReadManifest()
	active := m.activeProfiles
	if active == nil {
		active = []string{}
	}
	return policyStatus{
		PolicyDir:                policyDir(),
		ManifestPath:             policyManifestPath(),
		UserRulesDir:             policyUserRulesDir(),
		ProfilesDir:              policyProfilesDir(),
		SessionRulesDir:          policySessionRulesDir(),
		ActiveProfiles:           active,
		AvailableProfiles:        policyListBuiltInProfiles(),
		DefaultScope:             m.defaultScope,
		SessionEnabled:           m.sessionEnabled,
		ImportLegacyGlobalDb:     m.importLegacyGlobalDb,
		LegacyGlobalStoreEnabled: evalReadDatabaseConfig().globalStore,
	}
}

func newPolicyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Global policy management",
		Long: `ssg policy — global policy management

Subcommands:
  status [--json]                Show the active global policy stack
  list [--json]                  List effective rules with origin metadata
  profile list [--json]          Show built-in policy profiles
  profile use <name> [--json]    Activate a built-in profile globally
  profile unuse <name> [--json]  Deactivate a built-in profile globally
  install [--global] [--json]    Create policy directories and install global hooks`,
	}
	cmd.AddCommand(
		newPolicyStatusCmd(),
		newPolicyListCmd(),
		newPolicyProfileCmd(),
		newPolicyInstallCmd(),
	)
	return cmd
}

func newPolicyStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the active global policy stack",
		RunE: func(_ *cobra.Command, _ []string) error {
			status := policyGetStatus()
			if jsonOut {
				return policyWriteJSON(status)
			}
			fmt.Fprintln(os.Stdout, "Global policy status")
			fmt.Fprintf(os.Stdout, "Policy dir: %s\n", status.PolicyDir)
			fmt.Fprintf(os.Stdout, "Manifest: %s\n", status.ManifestPath)
			active := "(none)"
			if len(status.ActiveProfiles) > 0 {
				active = strings.Join(status.ActiveProfiles, ", ")
			}
			fmt.Fprintf(os.Stdout, "Active profiles: %s\n", active)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPolicyListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List effective rules with origin metadata",
		RunE: func(_ *cobra.Command, _ []string) error {
			rules := policyMergeEffectiveRules()
			sort.SliceStable(rules, func(i, j int) bool {
				return rules[i].Priority > rules[j].Priority
			})
			if jsonOut {
				return policyWriteJSON(rules)
			}
			policyPrintRuleTable(rules)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPolicyProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage built-in policy profiles",
	}
	cmd.AddCommand(
		newPolicyProfileListCmd(),
		newPolicyProfileUseCmd(),
		newPolicyProfileUnuseCmd(),
	)
	return cmd
}

func newPolicyProfileListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show built-in policy profiles",
		RunE: func(_ *cobra.Command, _ []string) error {
			status := policyGetStatus()
			active := map[string]struct{}{}
			for _, p := range status.ActiveProfiles {
				active[p] = struct{}{}
			}
			if jsonOut {
				type profileEntry struct {
					Name   string `json:"name"`
					Active bool   `json:"active"`
				}
				out := make([]profileEntry, 0, len(status.AvailableProfiles))
				for _, name := range policyListBuiltInProfiles() {
					_, isActive := active[name]
					out = append(out, profileEntry{Name: name, Active: isActive})
				}
				return policyWriteJSON(out)
			}
			for _, name := range policyListBuiltInProfiles() {
				marker := " "
				if _, ok := active[name]; ok {
					marker = "*"
				}
				fmt.Fprintf(os.Stdout, "%s %s\n", marker, name)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPolicyProfileUseCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "use <name>",
		Short: "Activate a built-in profile globally",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if err := policyActivateProfile(name); err != nil {
				return fmt.Errorf("policy: %w", err)
			}
			if jsonOut {
				return policyWriteJSON(map[string]any{
					"ok":      true,
					"profile": name,
					"active":  true,
				})
			}
			fmt.Fprintf(os.Stdout, "Activated global profile %q.\n", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPolicyProfileUnuseCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "unuse <name>",
		Short: "Deactivate a built-in profile globally",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if err := policyDeactivateProfile(name); err != nil {
				return fmt.Errorf("policy: %w", err)
			}
			if jsonOut {
				return policyWriteJSON(map[string]any{
					"ok":      true,
					"profile": name,
					"active":  false,
				})
			}
			fmt.Fprintf(os.Stdout, "Deactivated global profile %q.\n", name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newPolicyInstallCmd() *cobra.Command {
	var (
		global  bool
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Create policy directories and install global Claude hooks",
		RunE: func(_ *cobra.Command, _ []string) error {
			return policyRunInstall(global, jsonOut)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&global, "global", false, "also wire Claude Code global hooks")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func policyRunInstall(global, jsonOut bool) error {
	if err := policyEnsureLayout(); err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	managedClients := []string{}
	if global {
		if err := initInstallClaudeCodeGlobal(policyEnabledClaudeHooks()); err != nil {
			return fmt.Errorf("policy: %w", err)
		}
		managedClients = append(managedClients, "claude-code")
	}
	policyDirPath := policyGetStatus().PolicyDir
	if jsonOut {
		return policyWriteJSON(map[string]any{
			"ok":              true,
			"policy_dir":      policyDirPath,
			"managed_clients": managedClients,
		})
	}
	fmt.Fprintf(os.Stdout, "Initialized global policy layout at %s.\n", policyDirPath)
	if len(managedClients) > 0 {
		fmt.Fprintf(os.Stdout, "Installed global hooks for: %s.\n", strings.Join(managedClients, ", "))
	}
	return nil
}

func policyEnabledClaudeHooks() map[string]bool {
	var enabledHooks map[string]bool
	if hooks, ok := server.ResolvedGlobalHooksFor("claude-code"); ok {
		enabledHooks = map[string]bool{}
		for id, v := range hooks {
			if v {
				enabledHooks[id] = true
			}
		}
	}
	return enabledHooks
}

func policyWriteJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	fmt.Fprintf(os.Stdout, "%s\n", string(b))
	return nil
}

func policyPrintRuleTable(rules []policyEffectiveRule) {
	if len(rules) == 0 {
		fmt.Fprintln(os.Stdout, "No effective rules loaded.")
		return
	}
	header := fmt.Sprintf("%s %s %s %s MESSAGE",
		padRight("ID", 38), padRight("DECISION", 8),
		padRight("SCOPE", 14), padRight("KIND", 12))
	fmt.Fprintln(os.Stdout, header)
	fmt.Fprintln(os.Stdout, strings.Repeat("-", 120))
	for _, r := range rules {
		scope := ""
		if r.SourceScope != nil {
			scope = *r.SourceScope
		}
		kind := ""
		if r.SourceKind != nil {
			kind = *r.SourceKind
		}
		fmt.Fprintf(os.Stdout, "%s %s %s %s %s\n",
			padRight(r.ID, 38), padRight(r.Decision, 8),
			padRight(scope, 14), padRight(kind, 12), r.Message)
	}
}
