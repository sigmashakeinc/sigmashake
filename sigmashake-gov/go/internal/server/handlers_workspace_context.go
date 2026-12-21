package server

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (r *Router) registerWorkspaceContext() {
	r.mux.HandleFunc("GET /api/json/workspace/context", r.handleJSONWorkspaceContext)
}

type wsctxEntry struct {
	Path            string `json:"path"`
	Label           string `json:"label"`
	Scope           string `json:"scope"`
	Kind            string `json:"kind"`
	LoadMode        string `json:"loadMode"`
	Bytes           int64  `json:"bytes"`
	Lines           int    `json:"lines"`
	EstimatedTokens int64  `json:"estimatedTokens"`
	Hint            string `json:"hint"`
}

type wsctxGroup struct {
	ID                   string       `json:"id"`
	Label                string       `json:"label"`
	Description          string       `json:"description"`
	Entries              []wsctxEntry `json:"entries"`
	TotalEstimatedTokens int64        `json:"totalEstimatedTokens"`
	TotalBytes           int64        `json:"totalBytes"`
}

type wsctxUsage struct {
	Slug                 string       `json:"slug"`
	GeneratedAt          int64        `json:"generatedAt"`
	Groups               []wsctxGroup `json:"groups"`
	AlwaysOnTokens       int64        `json:"alwaysOnTokens"`
	OnDemandTokens       int64        `json:"onDemandTokens"`
	TotalEstimatedTokens int64        `json:"totalEstimatedTokens"`
	TotalBytes           int64        `json:"totalBytes"`
}

const wsctxDirEntriesMaxFiles = 200

func (r *Router) handleJSONWorkspaceContext(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()

	root, err := miscResolveWorkspaceRoot(q.Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	slug := strings.TrimSpace(q.Get("project"))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "missing project")
		return
	}

	usage := wsctxComputeUsage(root, slug)
	if usage == nil {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"usage": usage})
}

func wsctxComputeUsage(root, slug string) *wsctxUsage {
	projectDir, ok := wsctxResolveProjectDir(root, slug)
	if !ok {
		return nil
	}

	project := wsctxProjectEntries(projectDir)
	shared := wsctxSharedEntries(root)
	global := wsctxGlobalEntries()
	memory := wsctxMemoryEntries(root)
	skills := wsctxSkillEntries()

	groups := []wsctxGroup{
		wsctxBuildGroup(
			"project",
			"In this project",
			"Files inside this subproject. Loaded only when the agent is working here.",
			project,
		),
		wsctxBuildGroup(
			"shared",
			"Shared across the monorepo",
			"Files at the monorepo root. Loaded for every subproject under this tree.",
			shared,
		),
		wsctxBuildGroup(
			"global",
			"Personal (this machine)",
			"Your ~/.claude/ defaults. Apply to every project on this machine.",
			global,
		),
		wsctxBuildGroup(
			"memory",
			"Auto-memory",
			"Persistent facts saved across conversations. The index loads on every turn; individual pages pull in on demand.",
			memory,
		),
		wsctxBuildGroup(
			"skills",
			"Installed skills",
			"Skills available to invoke. Each skill only loads when you call /<name>.",
			skills,
		),
	}

	var alwaysOnTokens, onDemandTokens, totalBytes, totalEstimatedTokens int64
	for _, g := range groups {
		totalBytes += g.TotalBytes
		totalEstimatedTokens += g.TotalEstimatedTokens
		always, onDemand := wsctxSplitLoadTokens(g.Entries)
		alwaysOnTokens += always
		onDemandTokens += onDemand
	}

	return &wsctxUsage{
		Slug:                 slug,
		GeneratedAt:          time.Now().UnixMilli(),
		Groups:               groups,
		AlwaysOnTokens:       alwaysOnTokens,
		OnDemandTokens:       onDemandTokens,
		TotalEstimatedTokens: totalEstimatedTokens,
		TotalBytes:           totalBytes,
	}
}

func wsctxResolveProjectDir(root, slug string) (string, bool) {
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		return "", false
	}

	projectDir, err := filepath.Abs(filepath.Join(root, slug))
	if err != nil {
		return "", false
	}
	rootResolved, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	rootResolvedPrefix := rootResolved + string(os.PathSeparator)
	if !strings.HasPrefix(projectDir+string(os.PathSeparator), rootResolvedPrefix) {
		return "", false
	}
	if !wsctxProjectDirOK(root, slug) {
		return "", false
	}
	return projectDir, true
}

func wsctxSplitLoadTokens(entries []wsctxEntry) (always, onDemand int64) {
	for _, e := range entries {
		if e.LoadMode == "always" {
			always += e.EstimatedTokens
		} else {
			onDemand += e.EstimatedTokens
		}
	}
	return always, onDemand
}

func wsctxBuildGroup(id, label, description string, entries []wsctxEntry) wsctxGroup {
	if entries == nil {
		entries = []wsctxEntry{}
	}
	var totalBytes, totalEstimatedTokens int64
	for _, e := range entries {
		totalBytes += e.Bytes
		totalEstimatedTokens += e.EstimatedTokens
	}
	return wsctxGroup{
		ID:                   id,
		Label:                label,
		Description:          description,
		Entries:              entries,
		TotalEstimatedTokens: totalEstimatedTokens,
		TotalBytes:           totalBytes,
	}
}

func wsctxEstimateTokens(bytes int64) int64 {
	return int64(math.Round(float64(bytes) / 4))
}

func wsctxCountLines(path string) int {
	buf, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return wsctxCountLineBytes(buf)
}

const wsctxUnderReadCap = 16 << 20

func wsctxCountLinesUnder(root, rel string) int {
	buf, err := safeReadUnderRoot(root, rel, wsctxUnderReadCap)
	if err != nil {
		return 0
	}
	return wsctxCountLineBytes(buf)
}

func wsctxCountLineBytes(buf []byte) int {
	count := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] == 0x0a {
			count++
		}
	}
	if len(buf) > 0 && buf[len(buf)-1] != 0x0a {
		count++
	}
	return count
}

func wsctxFileEntryUnder(root, rel, label, scope, kind, loadMode, hint string) (wsctxEntry, bool) {
	fi, err := safeStatUnderRoot(root, rel)
	if err != nil || !fi.Mode().IsRegular() {
		return wsctxEntry{}, false
	}
	return wsctxEntry{
		Path:            filepath.Join(root, rel),
		Label:           label,
		Scope:           scope,
		Kind:            kind,
		LoadMode:        loadMode,
		Bytes:           fi.Size(),
		Lines:           wsctxCountLinesUnder(root, rel),
		EstimatedTokens: wsctxEstimateTokens(fi.Size()),
		Hint:            hint,
	}, true
}

func wsctxDirEntriesUnder(root, relDir, scope, kind, loadMode, hint, prefix string, maxFiles int) []wsctxEntry {
	scan := wsctxScan{root: root, relDir: relDir, scope: scope, kind: kind, loadMode: loadMode, hint: hint, prefix: prefix}
	out := []wsctxEntry{}
	stack := []string{relDir}
	for len(stack) > 0 && len(out) < maxFiles {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		files, subdirs := scan.listDir(cur, maxFiles-len(out))
		out = append(out, files...)
		stack = append(stack, subdirs...)
	}
	return out
}

type wsctxScan struct {
	root, relDir                        string
	scope, kind, loadMode, hint, prefix string
}

func (s wsctxScan) listDir(cur string, room int) (files []wsctxEntry, subdirs []string) {
	curAbs, err := safeDirUnderRoot(s.root, cur)
	if err != nil {
		return nil, nil
	}
	children, err := os.ReadDir(curAbs)
	if err != nil {
		return nil, nil
	}
	for _, e := range children {
		if len(files) >= room {
			break
		}
		rel := filepath.Join(cur, e.Name())
		fi, ok := s.child(e.Name(), rel)
		if !ok {
			continue
		}
		if fi.IsDir() {
			subdirs = append(subdirs, rel)
		} else if fi.Mode().IsRegular() {
			files = append(files, s.entry(rel, fi.Size()))
		}
	}
	return files, subdirs
}

func (s wsctxScan) child(name, rel string) (os.FileInfo, bool) {
	if strings.HasPrefix(name, ".") || name == "node_modules" {
		return nil, false
	}
	fi, err := safeStatUnderRoot(s.root, rel)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	return fi, true
}

func (s wsctxScan) entry(rel string, size int64) wsctxEntry {
	label := filepath.ToSlash(rel[len(s.relDir)+1:])
	if s.prefix != "" {
		label = s.prefix + "/" + label
	}
	return wsctxEntry{
		Path:            filepath.Join(s.root, rel),
		Label:           label,
		Scope:           s.scope,
		Kind:            s.kind,
		LoadMode:        s.loadMode,
		Bytes:           size,
		Lines:           wsctxCountLinesUnder(s.root, rel),
		EstimatedTokens: wsctxEstimateTokens(size),
		Hint:            s.hint,
	}
}

func wsctxProjectDirOK(root, slug string) bool {
	fi, err := safeStatUnderRoot(root, slug)
	return err == nil && fi.Mode()&os.ModeSymlink == 0 && fi.IsDir()
}

func wsctxDirExistsUnder(root, rel string) bool {
	_, err := safeDirUnderRoot(root, rel)
	return err == nil
}

func wsctxFileEntry(path, label, scope, kind, loadMode, hint string) (wsctxEntry, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return wsctxEntry{}, false
	}
	return wsctxEntry{
		Path:            path,
		Label:           label,
		Scope:           scope,
		Kind:            kind,
		LoadMode:        loadMode,
		Bytes:           fi.Size(),
		Lines:           wsctxCountLines(path),
		EstimatedTokens: wsctxEstimateTokens(fi.Size()),
		Hint:            hint,
	}, true
}

type wsctxDirSummaryResult struct {
	bytes int64
	lines int
	files int
}

func wsctxDirSummary(dir string) wsctxDirSummaryResult {
	var res wsctxDirSummaryResult
	stack := []string{dir}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := os.ReadDir(cur)
		if err != nil {
			continue
		}
		for _, e := range entries {
			stack = wsctxSummarizeDirEntry(cur, e.Name(), stack, &res)
		}
	}
	return res
}

func wsctxSummarizeDirEntry(cur, name string, stack []string, res *wsctxDirSummaryResult) []string {
	if strings.HasPrefix(name, ".") || name == "node_modules" {
		return stack
	}
	full := filepath.Join(cur, name)
	fi, statErr := os.Stat(full)
	if statErr != nil {
		return stack
	}
	if fi.IsDir() {
		stack = append(stack, full)
	} else if fi.Mode().IsRegular() {
		res.bytes += fi.Size()
		res.lines += wsctxCountLines(full)
		res.files++
	}
	return stack
}

func wsctxDirEntries(root, scope, kind, loadMode, hint, prefix string, maxFiles int) []wsctxEntry {
	return wsctxDirEntriesUnder(filepath.Dir(root), filepath.Base(root), scope, kind, loadMode, hint, prefix, maxFiles)
}

func wsctxExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func wsctxProjectEntries(projectDir string) []wsctxEntry {
	out := []wsctxEntry{}
	root := filepath.Dir(projectDir)
	slug := filepath.Base(projectDir)
	push := func(rel, label, scope, kind, loadMode, hint string) {
		if e, ok := wsctxFileEntryUnder(root, filepath.Join(slug, rel), label, scope, kind, loadMode, hint); ok {
			out = append(out, e)
		}
	}

	push("CLAUDE.md", "CLAUDE.md", "project", "claude-md", "always",
		"Loaded into every Claude turn while you work in this project.")
	push("AGENTS.md", "AGENTS.md", "project", "agents-md", "always",
		"Loaded by Codex / generic AGENTS.md-aware agents on every turn.")
	push("AGENT.md", "AGENT.md", "project", "agents-md", "always",
		"Loaded by Codex / generic AGENT.md-aware agents on every turn.")
	push(".cursorrules", ".cursorrules", "project", "cursor-rules", "always",
		"Loaded by Cursor on every chat / composer call.")
	push(filepath.Join(".github", "copilot-instructions.md"), ".github/copilot-instructions.md",
		"project", "copilot-instructions", "always",
		"Loaded by GitHub Copilot Chat on every request.")

	cursorRulesRel := filepath.Join(slug, ".cursor", "rules")
	if wsctxDirExistsUnder(root, cursorRulesRel) {
		out = append(out, wsctxDirEntriesUnder(
			root, cursorRulesRel, "project", "cursor-rules", "always",
			"Loaded by Cursor on every chat / composer call.",
			".cursor/rules", wsctxDirEntriesMaxFiles,
		)...)
	}

	ssRel := filepath.Join(slug, ".sigmashake")
	if wsctxDirExistsUnder(root, ssRel) {
		for _, e := range wsctxDirEntriesUnder(
			root, ssRel, "project", "governance-rule", "on-demand",
			"ssg governance rules — block / warn on tool calls (not in the LLM context).",
			".sigmashake", wsctxDirEntriesMaxFiles,
		) {
			if strings.HasSuffix(e.Path, ".rules") || strings.HasSuffix(e.Path, ".toml") {
				out = append(out, e)
			}
		}
	}

	return out
}

func wsctxSharedEntries(root string) []wsctxEntry {
	out := []wsctxEntry{}
	push := func(rel, label, scope, kind, loadMode, hint string) {
		if e, ok := wsctxFileEntryUnder(root, rel, label, scope, kind, loadMode, hint); ok {
			out = append(out, e)
		}
	}

	push("CLAUDE.md", "CLAUDE.md", "shared", "claude-md", "always",
		"Monorepo-root guide — loaded on every Claude turn for any subproject under this tree.")
	push("AGENTS.md", "AGENTS.md", "shared", "agents-md", "always",
		"Monorepo-root guide for Codex / generic agents — loaded for every subproject.")
	push(".cursorrules", ".cursorrules", "shared", "cursor-rules", "always",
		"Monorepo-root rules — loaded by Cursor for every subproject.")
	return out
}

func wsctxGlobalEntries() []wsctxEntry {
	out := []wsctxEntry{}
	push := func(path, label, scope, kind, loadMode, hint string) {
		if e, ok := wsctxFileEntry(path, label, scope, kind, loadMode, hint); ok {
			out = append(out, e)
		}
	}
	home := wsctxHomeDir()
	push(filepath.Join(home, ".claude", "CLAUDE.md"), "~/.claude/CLAUDE.md", "global", "claude-md", "always",
		"Your personal Claude Code defaults — loaded on every turn in every project.")
	push(filepath.Join(home, ".claude", "AGENTS.md"), "~/.claude/AGENTS.md", "global", "agents-md", "always",
		"Personal AGENTS.md — loaded by Codex / generic agents on every turn.")
	return out
}

func wsctxMemoryEntries(root string) []wsctxEntry {
	home := wsctxHomeDir()
	encoded := claudeProjectSlug(root)
	memoryDir := filepath.Join(home, ".claude", "projects", encoded, "memory")
	if !wsctxExists(memoryDir) {
		return []wsctxEntry{}
	}
	entries := []wsctxEntry{}

	if idx, ok := wsctxFileEntry(
		filepath.Join(memoryDir, "MEMORY.md"), "MEMORY.md", "global", "memory-index", "always",
		"Auto-memory index — Claude reads this every turn to know what to recall.",
	); ok {
		entries = append(entries, idx)
	}

	names, err := wsctxReadDirNames(memoryDir)
	if err != nil {
		return entries
	}
	for _, name := range names {
		if name == "MEMORY.md" {
			continue
		}
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if e, ok := wsctxFileEntry(
			filepath.Join(memoryDir, name), name, "global", "memory-page", "on-demand",
			"Auto-memory page — pulled in only when the index references it.",
		); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

func wsctxSkillEntries() []wsctxEntry {
	home := wsctxHomeDir()
	skillsDir := filepath.Join(home, ".claude", "skills")
	if !wsctxExists(skillsDir) {
		return []wsctxEntry{}
	}
	out := []wsctxEntry{}
	names, err := wsctxReadDirNames(skillsDir)
	if err != nil {
		return out
	}
	for _, name := range names {
		if e, ok := wsctxSkillEntryFor(skillsDir, name); ok {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

func wsctxSkillEntryFor(skillsDir, name string) (wsctxEntry, bool) {
	if strings.HasPrefix(name, ".") {
		return wsctxEntry{}, false
	}
	full := filepath.Join(skillsDir, name)
	fi, statErr := os.Stat(full)
	if statErr != nil {
		return wsctxEntry{}, false
	}
	if fi.IsDir() {
		sum := wsctxDirSummary(full)
		fileWord := "files"
		if sum.files == 1 {
			fileWord = "file"
		}
		return wsctxEntry{
			Path:            full,
			Label:           name,
			Scope:           "global",
			Kind:            "skill",
			LoadMode:        "on-demand",
			Bytes:           sum.bytes,
			Lines:           sum.lines,
			EstimatedTokens: wsctxEstimateTokens(sum.bytes),
			Hint:            strconv.Itoa(sum.files) + " " + fileWord + " — loaded only when you invoke /" + name + ".",
		}, true
	}
	if fi.Mode().IsRegular() {
		return wsctxFileEntry(
			full, name, "global", "skill", "on-demand",
			"Single-file skill — loaded only when invoked.",
		)
	}
	return wsctxEntry{}, false
}

func wsctxReadDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func wsctxHomeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return os.Getenv("USERPROFILE")
}
