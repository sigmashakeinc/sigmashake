package agentbudget

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	defaultAggBudget  = 12500
	defaultDescBudget = 600
	defaultFileBudget = 15000
)

func envInt(name string, dflt int) int {
	v := os.Getenv(name)
	if v == "" {
		return dflt
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return dflt
	}
	return n
}

func tok(s string) int {
	return len(s) / 4
}

func descriptionTokens(content string) int {
	lines := strings.Split(frontMatterBody(content), "\n")
	idx := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "description:") {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0
	}

	first := strings.TrimPrefix(lines[idx], "description:")
	first = strings.TrimLeft(first, " \t")

	if isBlockScalar(first) {
		return tok(blockScalarText(lines[idx+1:]))
	}

	return tok(stripQuotes(strings.TrimSpace(first)))
}

func frontMatterBody(content string) string {
	body := content
	if strings.HasPrefix(content, "---\n") {
		end := strings.Index(content[4:], "\n---")
		if end >= 0 {
			body = content[4 : 4+end]
		}
	}
	return body
}

func blockScalarText(rest []string) string {
	var parts []string
	for _, l := range rest {
		if len(l) > 0 && l[0] != ' ' && l[0] != '\t' {
			break
		}
		parts = append(parts, strings.TrimSpace(l))
	}
	return strings.Join(parts, " ")
}

func stripQuotes(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') ||
			(v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
	}
	return v
}

func isBlockScalar(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	t := strings.TrimRight(s, "+-")
	return t == ">" || t == "|"
}

var evalSymlinks = filepath.EvalSymlinks

var agentsDirSegment = filepath.Join(".claude", "agents")

var skipDirs = map[string]bool{
	"node_modules": true,
	".git":         true,
	"worktrees":    true,
	"dist":         true,
	"build":        true,
}

func isAgentFile(p string) bool {
	return strings.HasSuffix(p, ".md") && strings.Contains(p, agentsDirSegment)
}

func agentsDirOf(p string) string {
	i := strings.LastIndex(p, agentsDirSegment)
	if i < 0 {
		return filepath.Dir(p)
	}
	return p[:i+len(agentsDirSegment)]
}

func findAgentFiles(root string) []string {
	return collectAgentFiles(root, nil)
}

func collectAgentFiles(dir string, found []string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return found
	}
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.IsDir() {
			if !skipDirs[e.Name()] {
				found = collectAgentFiles(full, found)
			}
		} else if isAgentEntry(full, e) {
			found = append(found, full)
		}
	}
	return found
}

func isAgentEntry(full string, e os.DirEntry) bool {
	if !isAgentFile(full) {
		return false
	}
	if e.Type().IsRegular() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	st, err := os.Stat(full)
	return err == nil && st.Mode().IsRegular()
}

func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(r, filepath.Base(abs))
	}
	return abs
}

func repoRootOf(start string) string {
	dir := start
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func checkDirs(absTarget, realTarget string) (dirs []string, rootDir string) {
	seen := map[string]bool{}
	add := func(d string) {
		if key := realPath(d); !seen[key] {
			seen[key] = true
			dirs = append(dirs, d)
		}
	}
	add(agentsDirOf(absTarget))
	if strings.Contains(realTarget, agentsDirSegment) {
		add(agentsDirOf(realTarget))
	}
	rootDir = rootAgentsDir(absTarget, realTarget)
	if rootDir != "" && seen[realPath(rootDir)] {
		rootDir = ""
	}
	return dirs, rootDir
}

func rootAgentsDir(absTarget, realTarget string) string {
	root := repoRootOf(filepath.Dir(absTarget))
	if root == "" {
		root = repoRootOf(filepath.Dir(realTarget))
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, agentsDirSegment)
}

type aggregate struct {
	cur, would, count int
	matched           bool
}

func aggregateFor(dir, realTarget string, newDesc int) aggregate {
	var a aggregate
	for _, sib := range findAgentFiles(dir) {
		real, err := evalSymlinks(sib)
		if err != nil {
			real = sib
		}
		cur, err := os.ReadFile(sib)
		if err != nil {
			continue
		}
		d := descriptionTokens(string(cur))
		a.cur += d
		a.count++
		if real == realTarget {
			a.matched = true
			a.would += newDesc
		} else {
			a.would += d
		}
	}
	return a
}

type writeInput struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

type editInput struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

type multiEditInput struct {
	FilePath string      `json:"file_path"`
	Edits    []editInput `json:"edits"`
}

func wouldBeContent(tool string, inputJSON json.RawMessage) (content string, ok bool) {
	switch tool {
	case "Write":
		var inp writeInput
		if err := json.Unmarshal(inputJSON, &inp); err != nil {
			return "", false
		}
		return inp.Content, true

	case "Edit":
		var inp editInput
		if err := json.Unmarshal(inputJSON, &inp); err != nil {
			return "", false
		}
		cur, err := os.ReadFile(inp.FilePath)
		if err != nil {
			return "", false
		}
		return applyEditInput(string(cur), inp), true

	case "MultiEdit":
		var inp multiEditInput
		if err := json.Unmarshal(inputJSON, &inp); err != nil {
			return "", false
		}
		cur, err := os.ReadFile(inp.FilePath)
		if err != nil {
			return "", false
		}
		s := string(cur)
		for _, e := range inp.Edits {
			s = applyEditInput(s, e)
		}
		return s, true
	}

	return "", false
}

func applyEditInput(s string, e editInput) string {
	if e.ReplaceAll {
		return strings.ReplaceAll(s, e.OldString, e.NewString)
	}
	return strings.Replace(s, e.OldString, e.NewString, 1)
}

func filePath(tool string, inputJSON json.RawMessage) string {
	switch tool {
	case "Write":
		var inp writeInput
		if err := json.Unmarshal(inputJSON, &inp); err == nil {
			return inp.FilePath
		}
	case "Edit":
		var inp editInput
		if err := json.Unmarshal(inputJSON, &inp); err == nil {
			return inp.FilePath
		}
	case "MultiEdit":
		var inp multiEditInput
		if err := json.Unmarshal(inputJSON, &inp); err == nil {
			return inp.FilePath
		}
	}
	return ""
}

type budgets struct {
	agg, desc, file int
}

func loadBudgets() budgets {
	return budgets{
		agg:  envInt("SSG_AGENT_DESC_AGGREGATE", defaultAggBudget),
		desc: envInt("SSG_AGENT_DESC_BUDGET", defaultDescBudget),
		file: envInt("SSG_AGENT_TOKEN_BUDGET", defaultFileBudget),
	}
}

func violatesGrowth(cur, next, budget int) bool {
	return next > budget && next > cur
}

type edited struct {
	target, abs, real string
	curFile, curDesc  int
	newFile, newDesc  int
}

func newEdited(target, content string) edited {
	abs, err := filepath.Abs(target)
	if err != nil {
		abs = target
	}
	e := edited{
		target:  target,
		abs:     abs,
		real:    realPath(abs),
		newFile: tok(content),
		newDesc: descriptionTokens(content),
	}
	if cur, err := os.ReadFile(abs); err == nil {
		e.curFile = tok(string(cur))
		e.curDesc = descriptionTokens(string(cur))
	}
	return e
}

func (e edited) checkSizes(b budgets) (bool, string) {
	if violatesGrowth(e.curFile, e.newFile, b.file) {
		return true, fileBudgetReason(e.target, e.newFile, b.file)
	}
	if violatesGrowth(e.curDesc, e.newDesc, b.desc) {
		return true, descBudgetReason(e.target, e.newDesc, b.desc)
	}
	return false, ""
}

func (e edited) checkDir(dir string, b budgets, rootLink bool) (bool, string) {
	a := aggregateFor(dir, e.real, e.newDesc)
	if !a.matched {
		if rootLink {
			return false, ""
		}
		a.cur += e.curDesc
		a.would += e.newDesc
		a.count++
	}
	if violatesGrowth(a.cur, a.would, b.agg) {
		return true, aggBudgetReason(dir, a.would, b.agg, a.count)
	}
	return false, ""
}

func (e edited) checkAggregates(b budgets) (bool, string) {
	dirs, rootDir := checkDirs(e.abs, e.real)
	for _, dir := range dirs {
		if deny, reason := e.checkDir(dir, b, false); deny {
			return true, reason
		}
	}
	if rootDir == "" {
		return false, ""
	}
	return e.checkDir(rootDir, b, true)
}

func agentTarget(tool string, inputJSON json.RawMessage) (string, bool) {
	if tool != "Write" && tool != "Edit" && tool != "MultiEdit" {
		return "", false
	}
	target := filePath(tool, inputJSON)
	return target, target != "" && isAgentFile(target)
}

func CheckWrite(tool string, inputJSON json.RawMessage) (deny bool, reason string) {
	target, ok := agentTarget(tool, inputJSON)
	if !ok {
		return false, ""
	}
	content, ok := wouldBeContent(tool, inputJSON)
	if !ok {
		return false, ""
	}
	e := newEdited(target, content)
	b := loadBudgets()
	if deny, reason := e.checkSizes(b); deny {
		return true, reason
	}
	return e.checkAggregates(b)
}

func fileBudgetReason(path string, got, budget int) string {
	return "agent-budget: whole-file token count " + itoa(got) + " > " + itoa(budget) +
		" (SSG_AGENT_TOKEN_BUDGET) for " + path +
		". Claude Code injects every agent file into the main session context. " +
		"Trim the file to reduce its total token footprint."
}

func descBudgetReason(path string, got, budget int) string {
	return "agent-budget: description: token count " + itoa(got) + " > " + itoa(budget) +
		" (SSG_AGENT_DESC_BUDGET) for " + path +
		". The description: field is injected into every main-session turn. " +
		"Trim the description: to a few sentences of routing signal."
}

func aggBudgetReason(dir string, got, budget, count int) string {
	return "agent-budget: directory description aggregate " + itoa(got) + " tok > " +
		itoa(budget) + " tok (SSG_AGENT_DESC_AGGREGATE) in " + dir +
		" (" + itoa(count) + " agents load every turn here). " +
		"Trim description: fields to a few sentences each so the aggregate stays under the budget."
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
