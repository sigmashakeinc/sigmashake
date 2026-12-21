package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var detectStackToRuleset = map[string]string{
	"typescript":     "rules-typescript",
	"react":          "rules-react",
	"nextjs":         "rules-react",
	"go":             "rules-go",
	"rust":           "rules-rust",
	"python":         "rules-python",
	"docker":         "rules-docker",
	"terraform":      "rules-terraform",
	"kubernetes":     "rules-kubernetes",
	"github_actions": "rules-github-actions",
}

var detectStackLabels = map[string]string{
	"typescript":     "TypeScript",
	"react":          "React",
	"nextjs":         "Next.js",
	"go":             "Go",
	"rust":           "Rust",
	"python":         "Python",
	"docker":         "Docker",
	"terraform":      "Terraform",
	"kubernetes":     "Kubernetes",
	"github_actions": "GitHub Actions",
}

type detectStackResult struct {
	Stacks   []string `json:"stacks"`
	Rulesets []string `json:"rulesets"`
	Summary  string   `json:"summary"`
}

func detectStackProbeDir(cwd string) detectStackResult {
	st := &detectStackScan{cwd: cwd, set: map[string]bool{}, order: []string{}}

	st.probeNode()

	if st.hasAny("go.mod", "go.sum") {
		st.add("go")
	}

	if st.hasAny("Cargo.toml", "Cargo.lock") {
		st.add("rust")
	}

	if st.hasAny("requirements.txt", "pyproject.toml", "setup.py", "Pipfile", "poetry.lock") {
		st.add("python")
	}

	if st.hasAny("Dockerfile", "docker-compose.yml", "docker-compose.yaml") {
		st.add("docker")
	}

	if st.hasTerraformFile() || st.hasAny("terraform.tfvars", ".terraform") {
		st.add("terraform")
	}

	if st.hasAny("k8s", "kubernetes", "helm", "Chart.yaml") {
		st.add("kubernetes")
	}

	if st.has(".github/workflows") {
		st.add("github_actions")
	}

	return detectStackResult{
		Stacks:   st.order,
		Rulesets: detectStackRulesets(st.order),
		Summary:  detectStackSummary(st.order),
	}
}

type detectStackScan struct {
	cwd   string
	set   map[string]bool
	order []string
}

func (s *detectStackScan) add(slug string) {
	if !s.set[slug] {
		s.set[slug] = true
		s.order = append(s.order, slug)
	}
}

func (s *detectStackScan) del(slug string) {
	if s.set[slug] {
		s.set[slug] = false
		filtered := s.order[:0]
		for _, o := range s.order {
			if o != slug {
				filtered = append(filtered, o)
			}
		}
		s.order = filtered
	}
}

func (s *detectStackScan) has(rel string) bool {
	_, err := os.Stat(filepath.Join(s.cwd, rel))
	return err == nil
}

func (s *detectStackScan) hasAny(rels ...string) bool {
	for _, rel := range rels {
		if s.has(rel) {
			return true
		}
	}
	return false
}

func (s *detectStackScan) hasTerraformFile() bool {
	entries, err := os.ReadDir(s.cwd)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".tf") {
			return true
		}
	}
	return false
}

func (s *detectStackScan) nodeDeps() map[string]string {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if raw, err := os.ReadFile(filepath.Join(s.cwd, "package.json")); err == nil {
		_ = json.Unmarshal(raw, &pkg)
	}
	allDeps := map[string]string{}
	for k, v := range pkg.Dependencies {
		allDeps[k] = v
	}
	for k, v := range pkg.DevDependencies {
		allDeps[k] = v
	}
	return allDeps
}

func (s *detectStackScan) probeNode() {
	if !s.has("package.json") {
		return
	}
	allDeps := s.nodeDeps()

	if s.has("tsconfig.json") || allDeps["typescript"] != "" {
		s.add("typescript")
	}

	if allDeps["react"] != "" || allDeps["react-dom"] != "" {
		s.add("react")
	}

	if allDeps["next"] != "" || s.hasAny("next.config.js", "next.config.ts", "next.config.mjs") {
		s.add("nextjs")
		s.del("react")
	}
}

func detectStackRulesets(order []string) []string {
	rulesetSeen := map[string]bool{}
	rulesets := []string{}
	for _, slug := range order {
		if rs, ok := detectStackToRuleset[slug]; ok && !rulesetSeen[rs] {
			rulesetSeen[rs] = true
			rulesets = append(rulesets, rs)
		}
	}
	return rulesets
}

func detectStackSummary(order []string) string {
	labels := make([]string, 0, len(order))
	for _, slug := range order {
		if lbl, ok := detectStackLabels[slug]; ok {
			labels = append(labels, lbl)
		} else {
			labels = append(labels, slug)
		}
	}
	summary := strings.Join(labels, " + ")
	if summary == "" {
		summary = "Generic"
	}
	return summary
}

type detectStackRulesetEntry struct {
	ID               string `json:"id"`
	AlreadyInstalled bool   `json:"already_installed"`
}

type detectStackResponse struct {
	Cwd      string                    `json:"cwd"`
	Stacks   []string                  `json:"stacks"`
	Summary  string                    `json:"summary"`
	Rulesets []detectStackRulesetEntry `json:"rulesets"`
}

func (r *Router) registerDetectStack() {
	r.mux.HandleFunc("GET /api/json/detect-stack", r.handleGetDetectStack)
}

func (r *Router) handleGetDetectStack(w http.ResponseWriter, _ *http.Request) {
	cwd, err := os.Getwd()
	if err != nil {
		writeJSON(w, http.StatusOK, detectStackResponse{
			Cwd:      "",
			Stacks:   []string{},
			Summary:  "Generic",
			Rulesets: []detectStackRulesetEntry{},
		})
		return
	}

	detection := detectStackProbeDir(cwd)

	installed := hubInstalledIDSet()

	rulesets := make([]detectStackRulesetEntry, 0, len(detection.Rulesets))
	for _, id := range detection.Rulesets {
		rulesets = append(rulesets, detectStackRulesetEntry{
			ID:               id,
			AlreadyInstalled: installed[id],
		})
	}

	writeJSON(w, http.StatusOK, detectStackResponse{
		Cwd:      cwd,
		Stacks:   detection.Stacks,
		Summary:  detection.Summary,
		Rulesets: rulesets,
	})
}
