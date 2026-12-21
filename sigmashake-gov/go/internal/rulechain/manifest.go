package rulechain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/tomlzero"
)

const (
	manifestMaxBytes = 1 << 20
	manifestMaxCount = 12
)

type StackFact struct {
	Kind   string
	Value  string
	Source string
}

func ReadManifestFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, manifestMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > manifestMaxBytes {
		return nil, fmt.Errorf("rulechain: %s exceeds the %d byte manifest size limit", path, manifestMaxBytes)
	}
	return raw, nil
}

func ParseManifests(manifests map[string][]byte) ([]StackFact, error) {
	if len(manifests) > manifestMaxCount {
		return nil, fmt.Errorf("rulechain: %d manifests exceeds the %d manifest cap", len(manifests), manifestMaxCount)
	}

	var facts []StackFact
	for name, content := range manifests {
		if len(content) > manifestMaxBytes {
			return nil, fmt.Errorf("rulechain: %s exceeds the %d byte manifest size limit", name, manifestMaxBytes)
		}

		parse := manifestParser(strings.ToLower(filepath.Base(name)))
		if parse == nil {
			continue
		}
		parsed, err := parse(name, content)
		if err != nil {
			return nil, fmt.Errorf("rulechain: parsing %s: %w", name, err)
		}
		facts = append(facts, parsed...)
	}
	return dedupeFacts(facts), nil
}

func manifestParser(base string) func(source string, content []byte) ([]StackFact, error) {
	switch {
	case base == "package.json":
		return parsePackageJSON
	case base == "go.mod":
		return parseGoMod
	case base == "requirements.txt":
		return parseRequirementsTxt
	case base == "pyproject.toml":
		return parsePyprojectToml
	case base == "cargo.toml":
		return parseCargoToml
	case base == "dockerfile" || strings.HasPrefix(base, "dockerfile."):
		return parseDockerfile
	}
	return nil
}

func dedupeFacts(facts []StackFact) []StackFact {
	seen := make(map[string]bool, len(facts))
	out := make([]StackFact, 0, len(facts))
	for _, f := range facts {
		key := f.Kind + "|" + f.Value
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

type npmManifest struct {
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Scripts         map[string]string `json:"scripts"`
	PackageManager  string            `json:"packageManager"`
}

var npmFrameworkDeps = []string{
	"react", "next", "vue", "nuxt", "svelte", "angular",
	"express", "fastify", "hono", "nestjs", "koa",
}

var npmRiskyDeps = map[string]bool{"vm2": true, "child_process": true, "serialize-javascript": true}

func parsePackageJSON(source string, content []byte) ([]StackFact, error) {
	var m npmManifest
	dec := json.NewDecoder(bytes.NewReader(content))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("invalid package.json: %w", err)
	}

	facts := []StackFact{{Kind: "package_manager", Value: npmPackageManagerName(m.PackageManager), Source: source}}

	allDeps := make(map[string]string, len(m.Dependencies)+len(m.DevDependencies))
	for k, v := range m.Dependencies {
		allDeps[k] = v
	}
	for k, v := range m.DevDependencies {
		allDeps[k] = v
	}

	if _, ok := allDeps["typescript"]; ok {
		facts = append(facts, StackFact{Kind: "language", Value: "typescript", Source: source})
	} else {
		facts = append(facts, StackFact{Kind: "language", Value: "javascript", Source: source})
	}

	for _, fw := range npmFrameworkDeps {
		if _, ok := allDeps[fw]; ok {
			facts = append(facts, StackFact{Kind: "framework", Value: fw, Source: source})
		}
	}

	if _, ok := m.Scripts["postinstall"]; ok {
		facts = append(facts, StackFact{Kind: "risky_dependency", Value: "postinstall-script", Source: source})
	}
	for dep := range allDeps {
		if npmRiskyDeps[dep] {
			facts = append(facts, StackFact{Kind: "risky_dependency", Value: dep, Source: source})
		}
	}
	return facts, nil
}

func npmPackageManagerName(packageManager string) string {
	switch {
	case strings.HasPrefix(packageManager, "pnpm"):
		return "pnpm"
	case strings.HasPrefix(packageManager, "yarn"):
		return "yarn"
	case strings.HasPrefix(packageManager, "bun"):
		return "bun"
	}
	return "npm"
}

var goFrameworkModules = map[string]string{
	"github.com/gin-gonic/gin": "gin",
	"github.com/labstack/echo": "echo",
}

var goRiskyModulePrefixes = []string{"github.com/mattn/go-sqlite3"}

func parseGoMod(source string, content []byte) ([]StackFact, error) {
	facts := []StackFact{
		{Kind: "language", Value: "go", Source: source},
		{Kind: "package_manager", Value: "go modules", Source: source},
	}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		for mod, fw := range goFrameworkModules {
			if strings.Contains(line, mod) {
				facts = append(facts, StackFact{Kind: "framework", Value: fw, Source: source})
			}
		}
		for _, mod := range goRiskyModulePrefixes {
			if strings.Contains(line, mod) {
				facts = append(facts, StackFact{Kind: "risky_dependency", Value: mod, Source: source})
			}
		}
	}
	return facts, nil
}

var pyDepSplitRE = regexp.MustCompile(`[<>=!~\[; ]`)

var pyFrameworkPackages = map[string]string{"django": "django", "flask": "flask", "fastapi": "fastapi"}
var pyRiskyPackages = map[string]bool{"pyyaml": true, "pycrypto": true}

func parseRequirementsTxt(source string, content []byte) ([]StackFact, error) {
	facts := []StackFact{
		{Kind: "language", Value: "python", Source: source},
		{Kind: "package_manager", Value: "pip", Source: source},
	}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		name := strings.ToLower(pyDepSplitRE.Split(line, 2)[0])
		if name == "" {
			continue
		}
		if fw, ok := pyFrameworkPackages[name]; ok {
			facts = append(facts, StackFact{Kind: "framework", Value: fw, Source: source})
		}
		if pyRiskyPackages[name] {
			facts = append(facts, StackFact{Kind: "risky_dependency", Value: name, Source: source})
		}
	}
	return facts, nil
}

func tomlTablePath(root map[string]any, path ...string) map[string]any {
	cur := root
	for _, key := range path {
		v, ok := cur[key]
		if !ok {
			return nil
		}
		t, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		cur = t
	}
	return cur
}

func parsePyprojectToml(source string, content []byte) ([]StackFact, error) {
	doc, err := tomlzero.Parse(content)
	if err != nil {
		return nil, fmt.Errorf("invalid pyproject.toml: %w", err)
	}
	facts := []StackFact{{Kind: "language", Value: "python", Source: source}}

	depNames := map[string]bool{}
	manager := "pip"

	if poetryDeps := tomlTablePath(doc.Root, "tool", "poetry", "dependencies"); poetryDeps != nil {
		manager = "poetry"
		addPoetryDeps(depNames, poetryDeps)
	}
	addProjectDeps(depNames, doc.Root)

	facts = append(facts, StackFact{Kind: "package_manager", Value: manager, Source: source})
	for dep := range depNames {
		if fw, ok := pyFrameworkPackages[dep]; ok {
			facts = append(facts, StackFact{Kind: "framework", Value: fw, Source: source})
		}
		if pyRiskyPackages[dep] {
			facts = append(facts, StackFact{Kind: "risky_dependency", Value: dep, Source: source})
		}
	}
	return facts, nil
}

func addPoetryDeps(depNames map[string]bool, poetryDeps map[string]any) {
	for k := range poetryDeps {
		if k == "python" {
			continue
		}
		depNames[strings.ToLower(k)] = true
	}
}

func addProjectDeps(depNames map[string]bool, root map[string]any) {
	project := tomlTablePath(root, "project")
	if project == nil {
		return
	}
	deps, ok := project["dependencies"].([]any)
	if !ok {
		return
	}
	for _, d := range deps {
		s, ok := d.(string)
		if !ok {
			continue
		}
		name := strings.ToLower(pyDepSplitRE.Split(strings.TrimSpace(s), 2)[0])
		if name != "" {
			depNames[name] = true
		}
	}
}

var rustFrameworkCrates = map[string]string{"actix-web": "actix-web", "axum": "axum", "rocket": "rocket"}
var rustRiskyCrates = map[string]bool{"unsafe-libyaml": true}

func parseCargoToml(source string, content []byte) ([]StackFact, error) {
	doc, err := tomlzero.Parse(content)
	if err != nil {
		return nil, fmt.Errorf("invalid Cargo.toml: %w", err)
	}
	facts := []StackFact{
		{Kind: "language", Value: "rust", Source: source},
		{Kind: "package_manager", Value: "cargo", Source: source},
	}

	deps := map[string]bool{}
	for _, table := range []string{"dependencies", "build-dependencies"} {
		if t := tomlTablePath(doc.Root, table); t != nil {
			for k := range t {
				deps[strings.ToLower(k)] = true
			}
		}
	}
	for dep := range deps {
		if fw, ok := rustFrameworkCrates[dep]; ok {
			facts = append(facts, StackFact{Kind: "framework", Value: fw, Source: source})
		}
		if rustRiskyCrates[dep] {
			facts = append(facts, StackFact{Kind: "risky_dependency", Value: dep, Source: source})
		}
	}
	return facts, nil
}

func parseDockerfile(source string, content []byte) ([]StackFact, error) {
	scan := dockerfileScan{
		source:   source,
		facts:    []StackFact{{Kind: "container", Value: "docker", Source: source}},
		rootUser: true,
	}

	for _, raw := range strings.Split(string(content), "\n") {
		scan.line(raw)
	}
	if !scan.sawUser || scan.rootUser {
		scan.facts = append(scan.facts, StackFact{Kind: "risky_dependency", Value: "runs-as-root", Source: source})
	}
	return scan.facts, nil
}

type dockerfileScan struct {
	source   string
	facts    []StackFact
	sawUser  bool
	rootUser bool
}

func (s *dockerfileScan) line(raw string) {
	line := strings.TrimSpace(raw)
	upper := strings.ToUpper(line)
	switch {
	case strings.HasPrefix(upper, "FROM "):
		s.from(line)
	case strings.HasPrefix(upper, "USER "):
		s.user(line)
	case strings.HasPrefix(upper, "RUN "):
		s.run(line)
	}
}

func (s *dockerfileScan) from(line string) {
	image := strings.TrimSpace(line[len("FROM "):])
	if image != "" {
		s.facts = append(s.facts, StackFact{Kind: "base_image", Value: image, Source: s.source})
	}
}

func (s *dockerfileScan) user(line string) {
	s.sawUser = true
	user := strings.TrimSpace(line[len("USER "):])
	if user != "root" && user != "0" {
		s.rootUser = false
	}
}

func (s *dockerfileScan) run(line string) {
	lower := strings.ToLower(line)
	pipesToShell := strings.Contains(lower, "| sh") || strings.Contains(lower, "|sh") ||
		strings.Contains(lower, "| bash") || strings.Contains(lower, "|bash")
	fetches := strings.Contains(lower, "curl") || strings.Contains(lower, "wget")
	if fetches && pipesToShell {
		s.facts = append(s.facts, StackFact{Kind: "risky_dependency", Value: "curl-pipe-sh", Source: s.source})
	}
}
