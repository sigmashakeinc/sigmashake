package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	configureWalkMaxDepth   = 8
	configureMaxLanguages   = 20
	configureMaxManifests   = 30
	configureMaxHosts       = 20
	configureMaxRuleIDs     = 200
	configureMaxRuleFiles   = 50
	configureMaxRulesBytes  = 1 << 20
	configureMaxLanguageLen = 1000000
)

var configureWalkMaxFiles = 20000

var (
	configureHostRe     = lazyRe(`^[a-z0-9-]{1,32}$`)
	configureRuleIDRe   = lazyRe(`^[A-Za-z0-9_.:-]{1,64}$`)
	configureRuleFileRe = lazyRe(`^[A-Za-z0-9_.-]{1,64}\.rules$`)
)

var configureSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, ".venv": true, "target": true,
}

var configureLanguageByExt = map[string]string{
	".go": "go", ".ts": "typescript", ".tsx": "typescript", ".js": "javascript",
	".jsx": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".py": "python", ".rs": "rust", ".java": "java", ".kt": "kotlin",
	".rb": "ruby", ".php": "php", ".cs": "csharp", ".c": "c", ".h": "c",
	".cc": "cpp", ".cpp": "cpp", ".hpp": "cpp", ".swift": "swift",
	".ex": "elixir", ".exs": "elixir", ".zig": "zig", ".sh": "shell",
	".sql": "sql", ".tf": "terraform", ".lua": "lua", ".dart": "dart",
	".scala": "scala",
}

var configureDetectHosts = func() []string {
	var hosts []string
	for _, name := range initInstallableAdapters() {
		if initDetectAdapter(name) {
			hosts = append(hosts, name)
		}
	}
	return hosts
}

type configureProfileResult struct {
	Profile rulechain.ConfigureProfile
	AllIDs  []string
}

func configureBuildProfile(root, rulesDir string) configureProfileResult {
	langs, manifests := configureWalk(root)
	ids, files := configureReadRules(rulesDir)
	profile := rulechain.ConfigureProfile{
		OS:                configureOSName(),
		Languages:         langs,
		Manifests:         manifests,
		AgentHosts:        configureCapped(configureFilterHosts(configureDetectHosts()), configureMaxHosts),
		ExistingRuleIDs:   configureCapped(configureFilter(ids, configureRuleIDRe), configureMaxRuleIDs),
		ExistingRuleFiles: configureCapped(configureFilter(files, configureRuleFileRe), configureMaxRuleFiles),
	}
	return configureProfileResult{Profile: profile, AllIDs: ids}
}

func configureOSName() string {
	switch runtime.GOOS {
	case "darwin", "windows":
		return runtime.GOOS
	}
	return "linux"
}

func configureWalk(root string) (langs []rulechain.ConfigureLanguage, manifests []string) {
	st := configureWalkState{counts: map[string]int{}, seen: map[string]bool{}}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		return st.visit(root, path, d, err)
	})
	return configureSortLanguages(st.counts), configureManifestList(st.seen)
}

type configureWalkState struct {
	counts  map[string]int
	seen    map[string]bool
	visited int
}

func (st *configureWalkState) visit(root, path string, d fs.DirEntry, err error) error {
	if err != nil {
		return nil
	}
	if d.IsDir() {
		return configureWalkDir(root, path, d)
	}
	if !d.Type().IsRegular() {
		return nil
	}
	st.visited++
	if m := configureManifestName(d.Name()); m != "" {
		st.seen[m] = true
	}
	if lang := configureLanguageByExt[strings.ToLower(filepath.Ext(d.Name()))]; lang != "" {
		st.counts[lang]++
	}
	if st.visited >= configureWalkMaxFiles {
		return filepath.SkipAll
	}
	return nil
}

func configureSortLanguages(counts map[string]int) []rulechain.ConfigureLanguage {
	var langs []rulechain.ConfigureLanguage
	for name, n := range counts {
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		langs = append(langs, rulechain.ConfigureLanguage{Name: name, Files: min(n, configureMaxLanguageLen)})
	}
	sort.Slice(langs, func(i, j int) bool {
		if langs[i].Files != langs[j].Files {
			return langs[i].Files > langs[j].Files
		}
		return langs[i].Name < langs[j].Name
	})
	if len(langs) > configureMaxLanguages {
		langs = langs[:configureMaxLanguages]
	}
	return langs
}

func configureManifestList(seen map[string]bool) []string {
	manifests := make([]string, 0, len(seen))
	for m := range seen {
		manifests = append(manifests, m)
	}
	sort.Strings(manifests)
	return configureCapped(manifests, configureMaxManifests)
}

func configureWalkDir(root, path string, d fs.DirEntry) error {
	if path == root {
		return nil
	}
	if configureSkipDirs[d.Name()] {
		return filepath.SkipDir
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.Count(filepath.ToSlash(rel), "/")+1 > configureWalkMaxDepth {
		return filepath.SkipDir
	}
	return nil
}

func configureManifestName(base string) string {
	if strings.HasSuffix(base, ".csproj") {
		return "*.csproj"
	}
	for _, m := range rulechain.ConfigureManifestAllowlist {
		if m == base {
			return m
		}
	}
	return ""
}

func configureReadRules(dir string) (ids, files []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		files = append(files, e.Name())
		text, rErr := configureReadBounded(filepath.Join(dir, e.Name()))
		if rErr != nil {
			continue
		}
		_, _, parsed := rulechain.Diagnose(text, e.Name())
		for _, pr := range parsed {
			ids = append(ids, pr.ID)
		}
	}
	sort.Strings(files)
	sort.Strings(ids)
	return ids, files
}

func configureInstalledDirs(rulesDir string) []string {
	candidates := append([]string{rulesDir, config.Path("rules")}, rulesync.DefaultLoadDirs()...)
	var dirs []string
	seen := map[string]bool{}
	for _, d := range candidates {
		if d == "" || seen[filepath.Clean(d)] {
			continue
		}
		seen[filepath.Clean(d)] = true
		dirs = append(dirs, d)
	}
	return dirs
}

func configureInstalled(rulesDir string) rulechain.ConfigureInstalled {
	inst := rulechain.NewConfigureInstalled(rulesync.IsKernelID)
	configureAddKernelRows(&inst)
	configureAddStoreRows(&inst, rulesDir)
	configureAddRuleFiles(&inst, rulesDir)
	return inst
}

func configureAddKernelRows(inst *rulechain.ConfigureInstalled) {
	kernel, err := rulesync.KernelDBRules()
	if err != nil || len(kernel) < len(rulesync.KernelRuleIDs) {
		inst.MarkUnknown()
	}
	for _, r := range kernel {
		inst.AddRow(r.ID, r.Decision, r.Groups, r.Priority, r.Enabled != 0)
	}
}

func configureAddStoreRows(inst *rulechain.ConfigureInstalled, rulesDir string) {
	path := config.DBPath()
	if _, err := os.Stat(path); err != nil {
		inst.MarkUnknown()
		return
	}
	database, err := db.Open(path)
	if err != nil {
		inst.MarkUnknown()
		return
	}
	defer func() { _ = database.Close() }()
	rows, err := database.ListRules(context.Background())
	if err != nil {
		inst.MarkUnknown()
		return
	}
	effective, notes := configureEffectiveRules(database, configureInstalledDirs(rulesDir))
	configureMarkDegraded(inst, notes)
	for _, r := range append(rows, effective...) {
		inst.AddRow(r.ID, r.Decision, r.Groups, r.Priority, r.Enabled != 0)
	}
}

var configureEffectiveRules = rulesync.EffectiveRules

func configureMarkDegraded(inst *rulechain.ConfigureInstalled, notes []string) {
	for _, note := range notes {
		if !configureNoteIsInformation(note) {
			inst.MarkUnknown()
			return
		}
	}
}

func configureNoteIsInformation(note string) bool {
	if strings.HasPrefix(note, "rules directory empty or produced no gating rules") {
		return true
	}
	if strings.HasPrefix(note, "rules.db row for ") && strings.HasSuffix(note, "planning the reconcile in memory") {
		return true
	}
	return configureNoteIsKnownDrop(note)
}

func configureNoteIsKnownDrop(note string) bool {
	if rest, ok := strings.CutPrefix(note, "kept fleet rule "); ok {
		id, ok := strings.CutSuffix(rest, ": a local rule with the same id is ignored")
		return ok && id != "" && !strings.ContainsAny(id, " :")
	}
	rest, ok := strings.CutPrefix(note, "ignored file rule ")
	if !ok {
		return false
	}
	id, reason, ok := strings.Cut(rest, ": ")
	if !ok || id == "" || strings.ContainsAny(id, " :") {
		return false
	}
	switch reason {
	case "cannot disable sealed kernel rule",
		db.OwnedRuleRefusal,
		"file-backed ALLOW rejected: add ALLOW rules from the dashboard or CLI",
		"file-backed rule with an ALLOW or FORCE branch rejected: add allow-class rules from the dashboard or CLI":
		return true
	}
	return strings.HasPrefix(reason, "cannot overwrite sealed kernel rule with weaker decision ")
}

func configureAddRuleFiles(inst *rulechain.ConfigureInstalled, rulesDir string) {
	for _, dir := range configureInstalledDirs(rulesDir) {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			return configureAddRuleFile(inst, path, d, err)
		})
		if walkErr != nil {
			inst.MarkUnknown()
		}
	}
}

func configureAddRuleFile(inst *rulechain.ConfigureInstalled, path string, d fs.DirEntry, err error) error {
	if err != nil {
		inst.MarkUnknown()
		return nil
	}
	if d.IsDir() || !strings.HasSuffix(d.Name(), ".rules") {
		return nil
	}
	text, rErr := configureReadBounded(path)
	if rErr != nil || len(text) >= configureMaxRulesBytes {
		inst.MarkUnknown()
		return nil
	}
	errs, _, parsed := rulechain.Diagnose(text, d.Name())
	if len(errs) > 0 {
		inst.MarkUnknown()
	}
	inst.AddRules(parsed)
	return nil
}

func configureReadBounded(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, configureMaxRulesBytes))
	return string(raw), err
}

func configureFilterHosts(hosts []string) []string {
	out := configureFilter(hosts, configureHostRe)
	sort.Strings(out)
	return out
}

func configureFilter(values []string, lazy func() *regexp.Regexp) []string {
	re := lazy()
	out := make([]string, 0, len(values))
	for _, v := range values {
		if re.MatchString(v) {
			out = append(out, v)
		}
	}
	return out
}

func configureCapped(values []string, n int) []string {
	if values == nil {
		return []string{}
	}
	if len(values) > n {
		return values[:n]
	}
	return values
}
