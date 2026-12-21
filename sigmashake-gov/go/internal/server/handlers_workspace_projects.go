package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func (r *Router) registerWorkspaceProjects() {
	r.mux.HandleFunc("GET /api/json/workspace/projects", r.handleJSONWorkspaceProjects)
	r.mux.HandleFunc("POST /api/json/workspace/ai-assign", r.handleJSONWorkspaceAiAssign)
}

type wsprojProjectCard struct {
	Slug            string          `json:"slug"`
	Dir             string          `json:"dir"`
	Type            string          `json:"type"`
	Description     string          `json:"description"`
	Scripts         []string        `json:"scripts"`
	HasWranglerToml bool            `json:"hasWranglerToml"`
	HasClaudeMd     bool            `json:"hasClaudeMd"`
	TestKinds       json.RawMessage `json:"testKinds,omitempty"`
}

func (r *Router) handleJSONWorkspaceProjects(w http.ResponseWriter, req *http.Request) {
	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cards := miscDiscoverProjects(root)
	projects := make([]wsprojProjectCard, 0, len(cards))
	for _, c := range cards {
		scripts := wsprojReadPackageScripts(c.dir)
		hasWrangler := miscPathExists(filepath.Join(c.dir, "wrangler.toml"))
		hasClaudeMd := miscPathExists(filepath.Join(c.dir, "CLAUDE.md"))

		card := wsprojProjectCard{
			Slug:            c.slug,
			Dir:             c.dir,
			Type:            c.typ,
			Description:     c.description,
			Scripts:         scripts,
			HasWranglerToml: hasWrangler,
			HasClaudeMd:     hasClaudeMd,
		}
		if tk := wsprojDetectTestKinds(c.dir); len(tk) > 0 {
			card.TestKinds = wsprojEncodeTestKinds(tk)
		}
		projects = append(projects, card)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"root":     root,
		"projects": projects,
	})
}

func wsprojReadPackageScripts(dir string) []string {
	out := []string{}
	raw, ok := miscReadFile(filepath.Join(dir, "package.json"))
	if !ok {
		return out
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal([]byte(raw), &pkg) != nil {
		return out
	}
	for k := range pkg.Scripts {
		if strings.HasPrefix(k, "//") {
			continue
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type wsprojKindSpec struct {
	id           string
	dirs         []string
	suffix       string
	elixirSuffix string
}

var wsprojKindSpecs = []wsprojKindSpec{
	{"unit", []string{"unit"}, "unit", "unit"},
	{"integration", []string{"integration"}, "integration", "integration"},
	{"component", []string{"component"}, "component", "component"},
	{"e2e", []string{"e2e"}, "e2e", "e2e"},
	{"regression", []string{"regression"}, "regression", "regression"},
	{"api", []string{"api"}, "api", "api"},
	{"load", []string{"load", "bench"}, "load", "load"},
	{"stress", []string{"stress"}, "stress", "stress"},
	{"spike", []string{"spike"}, "spike", "spike"},
	{"soak", []string{"soak"}, "soak", "soak"},
	{"scalability", []string{"scalability", "scale"}, "scalability", "scalability"},
	{"chaos", []string{"chaos"}, "chaos", "chaos"},
	{"failover", []string{"failover", "ha"}, "failover", "failover"},
	{"dr", []string{"dr", "disaster-recovery"}, "dr", "dr"},
	{"configuration", []string{"configuration", "config"}, "configuration", "configuration"},
	{"onboarding", []string{"onboarding", "e2e-onboarding", "startup"}, "onboarding", "onboarding"},
	{"sast", []string{"sast", "security/static"}, "sast", "sast"},
	{"dast", []string{"dast", "security/dynamic"}, "dast", "dast"},
	{"pen", []string{"pen", "pentest"}, "pen", "pen"},
	{"dependencies", []string{"dependencies", "audit"}, "dependencies", "dependencies"},
}

var wsprojSkipDirs = map[string]bool{
	"node_modules": true,
	"_build":       true,
	"target":       true,
	".git":         true,
	"deps":         true,
	"priv":         true,
}

var wsprojTestRoots = []string{"test", "tests", "__tests__", "Tests"}

var wsprojTestFileRe = lazyRe(`\.(test|spec)\.(ts|tsx|js|mjs|cjs)$|_test\.exs$|(^|/)test_[^/]+\.py$|_test\.py$|\.rs$|_test\.go$|[A-Za-z0-9]Tests?\.cs$|[A-Za-z0-9]Tests?\.swift$`)

var wsprojLuauTestFileRe = lazyRe(`\.(test|spec)\.luau$`)

func wsprojIsTestFile(f string) bool {
	return wsprojTestFileRe().MatchString(f) || wsprojLuauTestFileRe().MatchString(f)
}

var wsprojTestRootSegRe = lazyRe(`/(test|tests|__tests__|Tests)/`)

func wsprojMakeSuffixRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`\.` + regexp.QuoteMeta(suffix) + `\.(test|spec)\.(ts|tsx|js|mjs|cjs)$`)
}

func wsprojMakeElixirRe(elixirSuffix string) *regexp.Regexp {
	return regexp.MustCompile(`_` + regexp.QuoteMeta(elixirSuffix) + `_test\.exs$`)
}

func wsprojMakePythonRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(^|/)test_` + regexp.QuoteMeta(suffix) + `(_[^/]*)?\.py$`)
}

func wsprojMakeRustRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(^|/)` + regexp.QuoteMeta(suffix) + `(_[^/]*)?\.rs$`)
}

func wsprojMakeGoRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`_` + regexp.QuoteMeta(suffix) + `_test\.go$`)
}

func wsprojMakeSwiftRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)` + regexp.QuoteMeta(suffix) + `Tests?\.swift$`)
}

func wsprojMakeCSharpRe(suffix string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)` + regexp.QuoteMeta(suffix) + `Tests?\.cs$`)
}

func wsprojListFiles(dir string, maxDepth int) []string {
	if maxDepth < 0 {
		return nil
	}
	results := []string{}
	entries, err := fpReadDir(dir)
	if err != nil {
		return results
	}
	for _, e := range entries {
		name := e.Name()
		if wsprojSkipDirs[name] {
			continue
		}
		full := filepath.Join(dir, name)
		fi, statErr := os.Stat(full) // fp-ok: the stamp of the dir is the input
		if statErr != nil {
			continue
		}
		if fi.IsDir() {
			results = append(results, wsprojListFiles(full, maxDepth-1)...)
		} else {
			results = append(results, full)
		}
	}
	return results
}

func wsprojDirHasTestFiles(dir string) bool {
	for _, f := range wsprojListFiles(dir, 1) {
		if wsprojIsTestFile(filepath.ToSlash(f)) {
			return true
		}
	}
	return false
}

func wsprojIsDir(path string) bool {
	fi, err := fpStatKind(path)
	return err == nil && fi.IsDir()
}

func wsprojDetectTestKinds(projectDir string) map[string]bool {
	result := map[string]bool{}

	slashFiles := wsprojSlashTestFiles(projectDir)
	if len(slashFiles) == 0 || !wsprojAnyTestFile(slashFiles) {
		return result
	}

	anyKindMatched := false

	for _, spec := range wsprojKindSpecs {
		if wsprojKindDirMatch(projectDir, spec) || wsprojKindSuffixMatch(spec, slashFiles) {
			result[spec.id] = true
			anyKindMatched = true
		}
	}

	if !result["unit"] && (wsprojHasNonKindTestFile(slashFiles) || !anyKindMatched) {
		result["unit"] = true
	}

	return result
}

func wsprojSlashTestFiles(projectDir string) []string {
	allTestFiles := wsprojCollectTestFiles(projectDir)
	slashFiles := make([]string, len(allTestFiles))
	for i, f := range allTestFiles {
		slashFiles[i] = filepath.ToSlash(f)
	}
	return slashFiles
}

func wsprojAnyTestFile(slashFiles []string) bool {
	for _, f := range slashFiles {
		if wsprojIsTestFile(f) {
			return true
		}
	}
	return false
}

func wsprojCollectTestFiles(projectDir string) []string {
	var allTestFiles []string
	for _, root := range wsprojTestRoots {
		rootDir := filepath.Join(projectDir, root)
		if !wsprojIsDir(rootDir) {
			continue
		}
		allTestFiles = append(allTestFiles, wsprojListFiles(rootDir, 3)...)
	}

	topE2eDir := filepath.Join(projectDir, "e2e")
	if wsprojIsDir(topE2eDir) {
		allTestFiles = append(allTestFiles, wsprojListFiles(topE2eDir, 3)...)
	}
	return allTestFiles
}

func wsprojKindDirMatch(projectDir string, spec wsprojKindSpec) bool {
	for _, root := range wsprojTestRoots {
		for _, dirName := range spec.dirs {
			candidate := filepath.Join(projectDir, root, filepath.FromSlash(dirName))
			if wsprojIsDir(candidate) && wsprojDirHasTestFiles(candidate) {
				return true
			}
		}
	}
	if spec.id == "e2e" {
		candidate := filepath.Join(projectDir, filepath.FromSlash("e2e"))
		if wsprojIsDir(candidate) && wsprojDirHasTestFiles(candidate) {
			return true
		}
	}
	return false
}

func wsprojKindSuffixMatch(spec wsprojKindSpec, slashFiles []string) bool {
	suffixRe := wsprojMakeSuffixRe(spec.suffix)
	elixirRe := wsprojMakeElixirRe(spec.elixirSuffix)
	pythonRe := wsprojMakePythonRe(spec.suffix)
	rustRe := wsprojMakeRustRe(spec.suffix)
	goRe := wsprojMakeGoRe(spec.suffix)
	swiftRe := wsprojMakeSwiftRe(spec.suffix)
	csharpRe := wsprojMakeCSharpRe(spec.suffix)
	for _, f := range slashFiles {
		if suffixRe.MatchString(f) || elixirRe.MatchString(f) || pythonRe.MatchString(f) || rustRe.MatchString(f) || goRe.MatchString(f) || swiftRe.MatchString(f) || csharpRe.MatchString(f) {
			return true
		}
	}
	return false
}

func wsprojHasNonKindTestFile(slashFiles []string) bool {
	kindDirNames := map[string]bool{}
	for _, spec := range wsprojKindSpecs {
		for _, d := range spec.dirs {
			kindDirNames[d] = true
		}
	}
	for _, f := range slashFiles {
		loc := wsprojTestRootSegRe().FindStringIndex(f)
		if loc == nil {
			continue
		}
		parts := strings.Split(f[loc[0]:], "/")
		if len(parts) < 3 {
			return true
		}
		after := parts[2:]
		firstSeg := after[0]
		if len(after) == 1 {
			return true
		}
		if !kindDirNames[firstSeg] {
			return true
		}
	}
	return false
}

func wsprojEncodeTestKinds(kinds map[string]bool) json.RawMessage {
	if len(kinds) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for _, spec := range wsprojKindSpecs {
		if !kinds[spec.id] {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		kb, _ := json.Marshal(spec.id)
		b.Write(kb)
		b.WriteString(":true")
	}
	b.WriteByte('}')
	return json.RawMessage(b.String())
}

var wsprojAssignKinds = []string{"fix-tests", "fix-deploy", "fix-build", "push", "investigate"}

func wsprojIsAssignKind(kind string) bool {
	for _, k := range wsprojAssignKinds {
		if k == kind {
			return true
		}
	}
	return false
}

type wsprojAssignBody struct {
	Slug   *string `json:"slug"`
	Kind   *string `json:"kind"`
	Reason *string `json:"reason"`
}

func wsprojAssignmentLog() string { return config.Path("workspace-assignments.jsonl") }

func (r *Router) handleJSONWorkspaceAiAssign(w http.ResponseWriter, req *http.Request) {
	var body wsprojAssignBody
	_ = readJSONBody(req, &body)

	slug := strings.TrimSpace(wsprojDeref(body.Slug))
	kind := strings.TrimSpace(wsprojDeref(body.Kind))
	reason := strings.TrimSpace(wsprojDeref(body.Reason))
	reason = wsprojSliceRunes(reason, 500)

	if slug == "" {
		writeError(w, http.StatusBadRequest, "slug required")
		return
	}
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		writeError(w, http.StatusBadRequest, "invalid slug")
		return
	}
	if !wsprojIsAssignKind(kind) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "invalid kind",
			"valid": wsprojAssignKinds,
		})
		return
	}

	if reason == "" {
		reason = kind + " requested via workspace UI"
	}

	ts := time.Now().UnixMilli()
	record := wsprojBuildAssignRecord(ts, slug, kind, reason)

	if err := wsprojAppendAssignment(record); err != nil {
		writeError(w, http.StatusInternalServerError, "assignment-log write failed: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"recorded": record})
}

func wsprojBuildAssignRecord(ts int64, slug, kind, reason string) json.RawMessage {
	rec := struct {
		Ts     int64  `json:"ts"`
		Slug   string `json:"slug"`
		Kind   string `json:"kind"`
		Reason string `json:"reason"`
	}{Ts: ts, Slug: slug, Kind: kind, Reason: reason}
	b, err := json.Marshal(rec)
	if err != nil {
		return json.RawMessage("{}")
	}
	return json.RawMessage(b)
}

func wsprojAppendAssignment(record json.RawMessage) error {
	logPath := wsprojAssignmentLog()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	line := append(append([]byte{}, record...), '\n')
	if _, err := f.Write(line); err != nil {
		return err
	}
	return nil
}

func wsprojDeref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func wsprojSliceRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
