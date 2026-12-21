package server

import (
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type rulesByProjectRule struct {
	ID         string  `json:"id"`
	Decision   string  `json:"decision"`
	Message    string  `json:"message"`
	Substitute *string `json:"substitute"`
}

type rulesByProjectCounts struct {
	Block int `json:"block"`
	Ask   int `json:"ask"`
	Force int `json:"force"`
}

type rulesByProjectGroup struct {
	Name   string               `json:"name"`
	Root   string               `json:"root"`
	Counts rulesByProjectCounts `json:"counts"`
	Rules  []rulesByProjectRule `json:"rules"`
}

type rulesByProjectResponse struct {
	PolicySource   string `json:"policy_source"`
	Mode           string `json:"mode"`
	GuardrailLevel string `json:"guardrail_level"`
	Daemon         struct {
		Status string `json:"status"`
	} `json:"daemon"`
	Projects []rulesByProjectGroup `json:"projects"`
}

func (r *Router) handleJSONRulesByProject(w http.ResponseWriter, req *http.Request) {
	rows, ok := r.rulesListDB(req.Context())
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "storage_unavailable"})
		return
	}

	level := config.GuardrailsLevel()
	rows = guardrails.ApplyToRules(rows)
	govMode := mode.Effective()
	resp := rulesByProjectResponse{
		PolicySource:   "configured",
		Mode:           govMode,
		GuardrailLevel: level,
		Projects:       []rulesByProjectGroup{},
	}
	resp.Daemon.Status = resolveDaemonStatus(r.store.DaemonStatus())
	if govMode == mode.Off {
		writeJSON(w, http.StatusOK, resp)
		return
	}

	groups := rulesByProjectCollect(rows, govMode)
	resp.Projects = rulesByProjectSortGroups(groups, resp.Projects)

	writeJSON(w, http.StatusOK, resp)
}

func rulesByProjectCollect(rows []db.Rule, govMode string) map[string]*rulesByProjectGroup {
	groups := make(map[string]*rulesByProjectGroup)
	for _, row := range rows {
		if row.Enabled == 0 {
			continue
		}
		decision := rulesByProjectEngineDecision(row.Decision)
		projected := &wire.EvalResult{Decision: decision}
		if row.Substitute != nil {
			projected.Substitute = *row.Substitute
		}
		mode.Apply(projected, govMode)
		decision = projected.Decision
		if decision != wire.Block && decision != wire.Ask && decision != wire.Force {
			continue
		}

		name, root := rulesByProjectAttribution(row.SourceFile)
		key := name + "\x00" + root
		group := groups[key]
		if group == nil {
			group = &rulesByProjectGroup{Name: name, Root: root, Rules: []rulesByProjectRule{}}
			groups[key] = group
		}
		group.Rules = append(group.Rules, rulesByProjectRule{
			ID:         row.ID,
			Decision:   decision,
			Message:    row.Message,
			Substitute: row.Substitute,
		})
		rulesByProjectCount(&group.Counts, decision)
	}
	return groups
}

func rulesByProjectCount(counts *rulesByProjectCounts, decision string) {
	switch decision {
	case wire.Block:
		counts.Block++
	case wire.Ask:
		counts.Ask++
	case wire.Force:
		counts.Force++
	}
}

func rulesByProjectSortGroups(groups map[string]*rulesByProjectGroup, projects []rulesByProjectGroup) []rulesByProjectGroup {
	for _, group := range groups {
		sort.Slice(group.Rules, func(i, j int) bool {
			left, right := rulesByProjectDecisionOrder(group.Rules[i].Decision), rulesByProjectDecisionOrder(group.Rules[j].Decision)
			if left != right {
				return left < right
			}
			return group.Rules[i].ID < group.Rules[j].ID
		})
		projects = append(projects, *group)
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].Name != projects[j].Name {
			return projects[i].Name < projects[j].Name
		}
		return projects[i].Root < projects[j].Root
	})
	return projects
}

func rulesByProjectEngineDecision(decision string) string {
	switch decision {
	case wire.Allow, wire.Block, wire.Log, wire.Shadow, wire.Ask, wire.Force:
		return decision
	default:
		return wire.Allow
	}
}

func rulesByProjectAttribution(sourceFile *string) (string, string) {
	if sourceFile == nil || !filepath.IsAbs(*sourceFile) {
		return "Ungrouped (database)", ""
	}
	source := filepath.Clean(*sourceFile)
	globalDir := filepath.Clean(config.Path("rules"))
	if rulesByProjectUnderDir(globalDir, source) {
		return "All projects", globalDir
	}
	if root, found := rulesByProjectRoot(source); found {
		return filepath.Base(root), root
	}
	return "Ungrouped (database)", ""
}

func rulesByProjectUnderDir(dir, source string) bool {
	rel, err := filepath.Rel(dir, source)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func rulesByProjectRoot(source string) (string, bool) {
	parts := strings.Split(source, string(filepath.Separator))
	for i := len(parts) - 3; i >= 1; i-- {
		if parts[i] == ".sigmashake" && parts[i+1] == "rules" && i+2 < len(parts) {
			root := filepath.Clean(strings.Join(parts[:i], string(filepath.Separator)))
			if root != "." && root != string(filepath.Separator) {
				return root, true
			}
		}
	}
	return "", false
}

func rulesByProjectDecisionOrder(decision string) int {
	switch decision {
	case wire.Block:
		return 0
	case wire.Ask:
		return 1
	default:
		return 2
	}
}
