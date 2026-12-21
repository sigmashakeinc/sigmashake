package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

const (
	memorySearchDefaultLimit = 20
	memoryDefaultAgent       = "default"
	memoryMaxBodyBytes       = 256 * 1024
	memorySSGClientEnv       = "SSG_CLIENT"

	insightsMaxFiles             = 50
	insightsMaxLines             = 50_000
	insightsLoopThreshold        = 3
	insightsErrorSpiralThresh    = 3
	insightsApprovalFatigueRatio = 0.6
	insightsInputSummaryMax      = 200

	productivityDailyTable       = "productivity_daily"
	productivityTrendDefaultDays = 30
	productivityTrendMaxDays     = 365
	productivityRetryWindowSecs  = 60
	productivityGlobalProject    = "_global"
	productivityGlobalAgent      = "_global"
)

func memoryDir() string { return config.Path("memory") }

func claudeProjectsDir() string {
	return filepath.Join(config.Home(), ".claude", "projects")
}

func newMemoryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Local agent memory store (project + agent scoped, file-backed)",
		Long: "ssg memory — local agent memory store\n\n" +
			"Cross-session, project+agent scoped, file-backed at\n" +
			"~/.sigmashake/memory/<project_id>/<agent_id>/<id>.md.\n\n" +
			"Types: user, feedback, project, reference",
	}
	cmd.AddCommand(
		newMemoryListCmd(),
		newMemoryPutCmd(),
		newMemoryGetCmd(),
		newMemorySearchCmd(),
		newMemoryDeleteCmd(),
	)
	return cmd
}

func newMemoryListCmd() *cobra.Command {
	var (
		project, agent, typeFlag string
		jsonOut                  bool
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List memory entries",
		RunE: func(_ *cobra.Command, _ []string) error {
			filter, err := memoryEntryFilter(project, agent, typeFlag)
			if err != nil {
				return memoryFail(jsonOut, err)
			}
			entries := memoryListEntries(filter)
			if jsonOut {
				return memoryPrintJSON(map[string]any{
					"project_id": memoryNullable(filter.projectID),
					"agent_id":   memoryNullable(filter.agentID),
					"count":      len(entries),
					"entries":    memoryEntriesToWire(entries),
				})
			}
			memoryPrintListPretty(entries)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "scope to a project id")
	f.StringVar(&agent, "agent", "", "scope to an agent id")
	f.StringVar(&typeFlag, "type", "", "filter by type: user|feedback|project|reference")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newMemoryPutCmd() *cobra.Command {
	var (
		name, typeFlag, body, description, id, project, agent string
		jsonOut                                               bool
	)
	cmd := &cobra.Command{
		Use:   "put",
		Short: "Create or update a memory entry",
		RunE: func(_ *cobra.Command, _ []string) error {
			if name == "" || body == "" || typeFlag == "" {
				return memoryFail(jsonOut, fmt.Errorf("ssg memory put: --name, --type, and --body are required"))
			}
			mt, err := memoryParseType(typeFlag)
			if err != nil {
				return memoryFail(jsonOut, err)
			}
			entry, err := memoryPutEntry(memoryPutInput{
				name:        name,
				typ:         mt,
				body:        body,
				description: description,
				id:          id,
				projectID:   project,
				agentID:     agent,
			})
			if err != nil {
				return memoryFail(jsonOut, err)
			}
			if jsonOut {
				return memoryPrintJSON(memoryEntryToWire(entry))
			}
			fmt.Fprintf(os.Stdout, "Saved memory '%s' (%s) → %s\n", entry.id, entry.typ, entry.path)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "entry name (required)")
	f.StringVar(&typeFlag, "type", "", "entry type: user|feedback|project|reference (required)")
	f.StringVar(&body, "body", "", "entry body text (required)")
	f.StringVar(&description, "description", "", "one-line description")
	f.StringVar(&id, "id", "", "override the generated id slug")
	f.StringVar(&project, "project", "", "scope to a project id")
	f.StringVar(&agent, "agent", "", "scope to an agent id")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newMemoryGetCmd() *cobra.Command {
	var (
		project, agent string
		jsonOut        bool
	)
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Get one memory entry",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] == "" {
				return memoryFail(jsonOut, fmt.Errorf("ssg memory get: missing <id> argument"))
			}
			id := args[0]
			projectID := memoryOrDefault(project, memoryProjectIDFromCwd())
			agentID := memoryOrDefault(agent, memoryDefaultAgentID())
			entry := memoryGetEntry(id, projectID, agentID)
			if entry == nil {
				if jsonOut {
					_ = memoryPrintJSON(map[string]any{"error": "not_found", "id": id})
					osExit(1)
					return nil
				}
				fmt.Fprintf(os.Stderr, "Memory '%s' not found in project '%s' / agent '%s'\n", id, projectID, agentID)
				osExit(1)
				return nil
			}
			if jsonOut {
				return memoryPrintJSON(memoryEntryToWire(*entry))
			}
			memoryPrintEntryPretty(*entry)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "scope to a project id")
	f.StringVar(&agent, "agent", "", "scope to an agent id")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newMemorySearchCmd() *cobra.Command {
	var (
		project, agent, typeFlag string
		limit                    int
		jsonOut                  bool
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search memory entries",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] == "" {
				return memoryFail(jsonOut, fmt.Errorf("ssg memory search: missing <query> argument"))
			}
			query := args[0]
			filter, err := memoryEntryFilter(project, agent, typeFlag)
			if err != nil {
				return memoryFail(jsonOut, err)
			}
			lim := limit
			if lim <= 0 {
				lim = memorySearchDefaultLimit
			}
			entries := memorySearchEntries(query, filter, lim)
			if jsonOut {
				return memoryPrintJSON(map[string]any{
					"query":   query,
					"count":   len(entries),
					"entries": memoryEntriesToWire(entries),
				})
			}
			memoryPrintListPretty(entries)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "scope to a project id")
	f.StringVar(&agent, "agent", "", "scope to an agent id")
	f.StringVar(&typeFlag, "type", "", "filter by type: user|feedback|project|reference")
	f.IntVar(&limit, "limit", memorySearchDefaultLimit, "max results")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newMemoryDeleteCmd() *cobra.Command {
	var (
		project, agent string
		jsonOut        bool
	)
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a memory entry",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] == "" {
				return memoryFail(jsonOut, fmt.Errorf("ssg memory delete: missing <id> argument"))
			}
			id := args[0]
			projectID := memoryOrDefault(project, memoryProjectIDFromCwd())
			agentID := memoryOrDefault(agent, memoryDefaultAgentID())
			ok := memoryDeleteEntry(id, projectID, agentID)
			if jsonOut {
				_ = memoryPrintJSON(map[string]any{"deleted": ok, "id": id})
				if !ok {
					osExit(1)
				}
				return nil
			}
			if ok {
				fmt.Fprintf(os.Stdout, "Deleted memory '%s'\n", id)
				return nil
			}
			fmt.Fprintf(os.Stderr, "Memory '%s' not found\n", id)
			osExit(1)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "scope to a project id")
	f.StringVar(&agent, "agent", "", "scope to an agent id")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func memoryFail(jsonOut bool, err error) error {
	if jsonOut {
		_ = memoryPrintJSON(map[string]any{"error": err.Error()})
	} else {
		fmt.Fprintln(os.Stderr, err.Error())
	}
	osExit(1)
	return nil
}

func memoryPrintJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func memoryNullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func memoryOrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

type memoryType string

var memoryValidTypes = map[memoryType]bool{
	"user":      true,
	"feedback":  true,
	"project":   true,
	"reference": true,
}

func memoryIsType(s string) bool { return memoryValidTypes[memoryType(s)] }

func memoryParseType(raw string) (memoryType, error) {
	if raw == "" {
		return "", fmt.Errorf("memory put: invalid --type")
	}
	if !memoryIsType(raw) {
		return "", fmt.Errorf(
			"invalid --type '%s'. expected one of: user, feedback, project, reference", raw)
	}
	return memoryType(raw), nil
}

type memoryEntry struct {
	id          string
	name        string
	description string
	typ         memoryType
	body        string
	projectID   string
	agentID     string
	path        string
	updatedAt   int64
}

type memoryPutInput struct {
	name        string
	description string
	typ         memoryType
	body        string
	projectID   string
	agentID     string
	id          string
}

type memoryListFilter struct {
	projectID string
	agentID   string
	typ       memoryType
}

func memoryEntryFilter(project, agent, typeFlag string) (memoryListFilter, error) {
	f := memoryListFilter{projectID: project, agentID: agent}
	if typeFlag != "" {
		mt, err := memoryParseType(typeFlag)
		if err != nil {
			if !memoryIsType(typeFlag) {
				return f, fmt.Errorf(
					"invalid --type '%s'. expected one of: user, feedback, project, reference", typeFlag)
			}
			return f, err
		}
		f.typ = mt
	}
	return f, nil
}

var memorySlugifyRe = lazyRe(`[^a-z0-9]+`)

func memorySlugify(input string) string {
	s := strings.ToLower(input)
	s = memorySlugifyRe().ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		return "untitled"
	}
	return s
}

func memoryProjectIDFromCwd() string {
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		cwd = "."
	}
	base := filepath.Base(cwd)
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = "root"
	}
	return memorySlugify(base)
}

func memoryDefaultAgentID() string {
	client := os.Getenv(memorySSGClientEnv)
	if client != "" {
		return memorySlugify(client)
	}
	return memoryDefaultAgent
}

const memoryFMDelim = "---"

type memoryParsed struct {
	name        string
	description string
	typ         memoryType
	body        string
}

func memoryParseEntryContent(raw string) *memoryParsed {
	lines := strings.Split(raw, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != memoryFMDelim {
		return nil
	}
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == memoryFMDelim {
			endIdx = i
			break
		}
	}
	if endIdx == -1 {
		return nil
	}
	fm := map[string]string{}
	for i := 1; i < endIdx; i++ {
		line := lines[i]
		colon := strings.Index(line, ":")
		if colon == -1 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		value := strings.TrimSpace(line[colon+1:])
		if key != "" {
			fm[key] = value
		}
	}
	typ := fm["type"]
	if !memoryIsType(typ) {
		return nil
	}
	body := strings.Join(lines[endIdx+1:], "\n")
	body = memoryTrimLeadingNewlines(body)
	return &memoryParsed{
		name:        fm["name"],
		description: fm["description"],
		typ:         memoryType(typ),
		body:        body,
	}
}

func memoryTrimLeadingNewlines(s string) string {
	i := 0
	for i < len(s) && s[i] == '\n' {
		i++
	}
	return s[i:]
}

func memorySerializeEntry(p memoryParsed) string {
	return strings.Join([]string{
		memoryFMDelim,
		"name: " + p.name,
		"description: " + p.description,
		"type: " + string(p.typ),
		memoryFMDelim,
		"",
		p.body,
		"",
	}, "\n")
}

func memoryEntryDir(projectID, agentID string) string {
	return filepath.Join(memoryDir(), projectID, agentID)
}

func memoryEntryPath(projectID, agentID, id string) string {
	return filepath.Join(memoryEntryDir(projectID, agentID), id+".md")
}

func memoryPutEntry(input memoryPutInput) (memoryEntry, error) {
	if !memoryIsType(string(input.typ)) {
		return memoryEntry{}, fmt.Errorf("invalid memory type: %s", input.typ)
	}
	if len(input.body) > memoryMaxBodyBytes {
		return memoryEntry{}, fmt.Errorf(
			"memory body too large: %dB > %dB", len(input.body), memoryMaxBodyBytes)
	}
	projectID := memoryOrDefault(input.projectID, memoryProjectIDFromCwd())
	agentID := memoryOrDefault(input.agentID, memoryDefaultAgentID())
	id := ""
	if input.id != "" {
		id = memorySlugify(input.id)
	} else {
		id = memorySlugify(input.name)
	}
	description := input.description
	dir := memoryEntryDir(projectID, agentID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return memoryEntry{}, err
	}
	path := memoryEntryPath(projectID, agentID, id)
	content := memorySerializeEntry(memoryParsed{
		name:        input.name,
		description: description,
		typ:         input.typ,
		body:        input.body,
	})
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return memoryEntry{}, err
	}
	return memoryEntry{
		id:          id,
		name:        input.name,
		description: description,
		typ:         input.typ,
		body:        input.body,
		projectID:   projectID,
		agentID:     agentID,
		path:        path,
		updatedAt:   time.Now().Unix(),
	}, nil
}

func memoryGetEntry(id, projectID, agentID string) *memoryEntry {
	slug := memorySlugify(id)
	path := memoryEntryPath(projectID, agentID, slug)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	parsed := memoryParseEntryContent(string(raw))
	if parsed == nil {
		return nil
	}
	return &memoryEntry{
		id:          slug,
		name:        parsed.name,
		description: parsed.description,
		typ:         parsed.typ,
		body:        parsed.body,
		projectID:   projectID,
		agentID:     agentID,
		path:        path,
		updatedAt:   memoryFileMtimeSeconds(path),
	}
}

func memoryDeleteEntry(id, projectID, agentID string) bool {
	path := memoryEntryPath(projectID, agentID, memorySlugify(id))
	if _, err := os.Stat(path); err != nil {
		return false
	}
	if err := os.Remove(path); err != nil {
		return false
	}
	return true
}

func memoryListEntries(filter memoryListFilter) []memoryEntry {
	out := []memoryEntry{}
	root := memoryDir()
	if _, err := os.Stat(root); err != nil {
		return out
	}
	for _, pid := range memoryScopeIDs(filter.projectID, root) {
		projectDir := filepath.Join(root, pid)
		for _, aid := range memoryScopeIDs(filter.agentID, projectDir) {
			out = memoryAppendDirEntries(out, filepath.Join(projectDir, aid), pid, aid, filter)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].updatedAt > out[j].updatedAt
	})
	return out
}

func memoryScopeIDs(filterID, dir string) []string {
	if filterID != "" {
		return []string{filterID}
	}
	return memorySafeReaddir(dir)
}

func memoryAppendDirEntries(out []memoryEntry, dir, pid, aid string, filter memoryListFilter) []memoryEntry {
	for _, file := range memorySafeReaddir(dir) {
		if !strings.HasSuffix(file, ".md") {
			continue
		}
		id := strings.TrimSuffix(file, ".md")
		entry := memoryGetEntry(id, pid, aid)
		if entry == nil {
			continue
		}
		if filter.typ != "" && entry.typ != filter.typ {
			continue
		}
		out = append(out, *entry)
	}
	return out
}

func memorySearchEntries(query string, filter memoryListFilter, limit int) []memoryEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return []memoryEntry{}
	}
	all := memoryListEntries(filter)
	type scored struct {
		entry memoryEntry
		score int
	}
	var hits []scored
	for _, e := range all {
		score := memoryCountOccurrences(strings.ToLower(e.name), q)*5 +
			memoryCountOccurrences(strings.ToLower(e.description), q)*3 +
			memoryCountOccurrences(strings.ToLower(e.body), q)
		if score > 0 {
			hits = append(hits, scored{entry: e, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].entry.updatedAt > hits[j].entry.updatedAt
	})
	if limit < len(hits) {
		hits = hits[:limit]
	}
	out := make([]memoryEntry, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.entry)
	}
	return out
}

func memorySafeReaddir(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func memoryCountOccurrences(haystack, needle string) int {
	if needle == "" {
		return 0
	}
	return strings.Count(haystack, needle)
}

func memoryFileMtimeSeconds(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Now().Unix()
	}
	return fi.ModTime().Unix()
}

func memoryEntryToWire(e memoryEntry) map[string]any {
	return map[string]any{
		"id":          e.id,
		"name":        e.name,
		"description": e.description,
		"type":        string(e.typ),
		"project_id":  e.projectID,
		"agent_id":    e.agentID,
		"updated_at":  e.updatedAt,
		"body":        e.body,
	}
}

func memoryEntriesToWire(entries []memoryEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, memoryEntryToWire(e))
	}
	return out
}

var memoryWhitespaceRe = lazyRe(`\s+`)

func memoryShortBody(body string, max int) string {
	oneline := strings.TrimSpace(memoryWhitespaceRe().ReplaceAllString(body, " "))
	r := []rune(oneline)
	if len(r) <= max {
		return oneline
	}
	return string(r[:max-1]) + "…"
}

func memoryPrintEntryPretty(e memoryEntry) {
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "  %s  (id: %s, type: %s)\n", e.name, e.id, e.typ)
	fmt.Fprintf(os.Stdout, "  project: %s   agent: %s\n", e.projectID, e.agentID)
	if e.description != "" {
		fmt.Fprintf(os.Stdout, "  %s\n", e.description)
	}
	fmt.Fprintf(os.Stdout, "  %s\n", e.path)
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, e.body)
	fmt.Fprintln(os.Stdout)
}

func memoryPrintListPretty(entries []memoryEntry) {
	fmt.Fprintln(os.Stdout)
	if len(entries) == 0 {
		fmt.Fprintln(os.Stdout, "  (no memory entries yet — try: ssg memory put --help)")
		fmt.Fprintln(os.Stdout)
		return
	}
	idWidth := 2
	typeWidth := 4
	for _, e := range entries {
		if l := len([]rune(e.id)); l > idWidth {
			idWidth = l
		}
		if l := len([]rune(string(e.typ))); l > typeWidth {
			typeWidth = l
		}
	}
	fmt.Fprintf(os.Stdout, "  %s   %s   name\n", padRight("id", idWidth), padRight("type", typeWidth))
	fmt.Fprintf(os.Stdout, "  %s   %s   ----\n", strings.Repeat("-", idWidth), strings.Repeat("-", typeWidth))
	for _, e := range entries {
		namePart := e.name
		if e.description != "" {
			namePart = fmt.Sprintf("%s — %s", e.name, memoryShortBody(e.description, 60))
		}
		fmt.Fprintf(os.Stdout, "  %s   %s   %s\n", padRight(e.id, idWidth), padRight(string(e.typ), typeWidth), namePart)
	}
	fmt.Fprintln(os.Stdout)
}

func newInsightsCmd() *cobra.Command {
	var (
		jsonOut, verbose, write bool
		last, category, project string
	)
	cmd := &cobra.Command{
		Use:   "insights",
		Short: "Analyze Claude Code conversation history for governance patterns",
		Long: "ssg insights — analyze ~/.claude/projects/*/*.jsonl for governance patterns.\n\n" +
			"Local pattern detection: loops, error spirals, approval fatigue, security\n" +
			"signals, hotspots, time-sinks. No API key required.",
		RunE: func(_ *cobra.Command, _ []string) error {
			return insightsRun(jsonOut, verbose, write, last, category, project)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringVar(&last, "last", "", "only analyze last window: 7d, 24h, or ISO date")
	f.StringVar(&category, "category", "", "filter category: loop|error-spiral|approval-fatigue|security|hotspot|time-sink")
	f.StringVar(&project, "project", "", "target project directory (default cwd)")
	f.BoolVar(&verbose, "verbose", false, "show extraction stats before results")
	f.BoolVar(&write, "write", false, "save JSON report to .sigmashake/insights.json")
	return cmd
}

var insightsValidCategories = []string{
	"loop", "error-spiral", "approval-fatigue", "security", "hotspot", "time-sink",
}

func insightsRun(jsonMode, verbose, write bool, lastRaw, categoryRaw, projectArg string) error {
	categoryFilter, ok := insightsValidateCategory(categoryRaw)
	if !ok {
		osExit(1)
		return nil
	}

	since, ok := insightsParseLast(lastRaw)
	if !ok {
		osExit(1)
		return nil
	}

	projectDir := insightsResolveProjectDir(projectArg)
	if projectDir == "" {
		fmt.Fprintln(os.Stderr, "Could not resolve Claude Code project directory.")
		osExit(1)
		return nil
	}

	insightsPrintVerboseHeader(verbose, projectDir, since, categoryFilter)

	extraction := insightsExtractSessions(projectDir, since)

	if len(extraction.sessions) == 0 {
		insightsPrintNoData(jsonMode, projectDir)
		return nil
	}

	if verbose {
		fmt.Fprintf(os.Stdout, "Read %d lines from %d file(s)\n", extraction.linesRead, extraction.filesRead)
		fmt.Fprintf(os.Stdout, "Found %d session(s), %d tool calls\n",
			len(extraction.sessions), extraction.totalToolCalls)
	}

	result := insightsAnalyzeConversations(extraction.sessions, categoryFilter)

	report := insightsReport{
		Patterns:       result.patterns,
		SessionCount:   result.sessionCount,
		TotalToolCalls: result.totalToolCalls,
		AnalysisNote:   result.analysisNote,
		ProjectDir:     insightsTildePath(projectDir),
		FilesRead:      extraction.filesRead,
		TimeRange:      extraction.timeRange,
	}

	if jsonMode {
		b, _ := json.Marshal(report)
		fmt.Println(string(b))
		return nil
	}

	insightsPrintHuman(result, extraction.filesRead)
	return insightsFinishHuman(write, report, result)
}

func insightsValidateCategory(categoryRaw string) (string, bool) {
	if categoryRaw == "" {
		return "", true
	}
	for _, c := range insightsValidCategories {
		if c == categoryRaw {
			return categoryRaw, true
		}
	}
	fmt.Fprintf(os.Stderr, "Invalid --category \"%s\". Valid: %s\n",
		categoryRaw, strings.Join(insightsValidCategories, ", "))
	return "", false
}

func insightsParseLast(lastRaw string) (*time.Time, bool) {
	if lastRaw == "" {
		return nil, true
	}
	s, ok := insightsParseSince(lastRaw)
	if !ok {
		fmt.Fprintf(os.Stderr,
			"Invalid --last value \"%s\". Use formats like: 7d, 24h, or an ISO date.\n", lastRaw)
		return nil, false
	}
	return &s, true
}

func insightsPrintVerboseHeader(verbose bool, projectDir string, since *time.Time, categoryFilter string) {
	if !verbose {
		return
	}
	fmt.Fprintf(os.Stdout, "Project dir: %s\n", insightsTildePath(projectDir))
	if since != nil {
		fmt.Fprintf(os.Stdout, "Since: %s\n", since.UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	if categoryFilter != "" {
		fmt.Fprintf(os.Stdout, "Category filter: %s\n", categoryFilter)
	}
}

func insightsPrintNoData(jsonMode bool, projectDir string) {
	if jsonMode {
		_ = memoryPrintJSON(map[string]any{
			"patterns":       []any{},
			"sessionCount":   0,
			"totalToolCalls": 0,
			"analysisNote":   "No conversation data found.",
			"projectDir":     insightsTildePath(projectDir),
			"filesRead":      0,
			"timeRange":      nil,
		})
		return
	}
	fmt.Fprintln(os.Stdout, "No conversation data found.")
	fmt.Fprintf(os.Stdout, "  Looked in: %s\n", insightsTildePath(projectDir))
	fmt.Fprintln(os.Stdout, "  Make sure you have run Claude Code in this project.")
}

func insightsFinishHuman(write bool, report insightsReport, result insightsResult) error {
	if !write {
		if len(result.patterns) > 0 {
			fmt.Fprintln(os.Stdout, "\nTip: Run /insights in Claude Code to generate governance rules from these patterns.")
			fmt.Fprintln(os.Stdout, "     Or use --json for machine-readable output, --write to save the report.")
		}
		return nil
	}
	reportDir := ".sigmashake"
	if _, err := os.Stat(reportDir); err != nil {
		if mkErr := os.MkdirAll(reportDir, 0o755); mkErr != nil {
			return fmt.Errorf("insights: %w", mkErr)
		}
	}
	reportPath := insightsReportPath()
	b, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(reportPath, b, 0o644); err != nil {
		return fmt.Errorf("insights: %w", err)
	}
	fmt.Fprintf(os.Stdout, "\nReport saved to %s\n", reportPath)
	fmt.Fprintln(os.Stdout, "Run /insights in Claude Code to generate .rules from these patterns.")
	return nil
}

func insightsReportPath() string {
	return filepath.Join(".sigmashake", "rules", "..", "insights.json")
}

func insightsParseSince(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if m := regexp.MustCompile(`^(\d+)(d|h)$`).FindStringSubmatch(trimmed); m != nil {
		n, _ := strconv.Atoi(m[1])
		var d time.Duration
		if m[2] == "d" {
			d = time.Duration(n) * 24 * time.Hour
		} else {
			d = time.Duration(n) * time.Hour
		}
		return time.Now().Add(-d), true
	}
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"2006/01/02",
	} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

type insightsToolCall struct {
	id           string
	name         string
	inputSummary string
	capability   string
}

type insightsToolResult struct {
	toolUseID    string
	errorSnippet string
	isError      bool
	hasSnippet   bool
}

type insightsEntry struct {
	typ          string
	timestamp    string
	sessionID    string
	gitBranch    string
	toolCalls    []insightsToolCall
	toolResults  []insightsToolResult
	hasText      bool
	textLength   int
	inputTokens  int
	outputTokens int
}

type insightsSession struct {
	sessionID     string
	entries       []insightsEntry
	startTime     string
	endTime       string
	gitBranch     string
	toolCallCount int
	errorCount    int
	inputTokens   int
	outputTokens  int
}

type insightsTimeRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type insightsExtraction struct {
	sessions       []insightsSession
	projectPath    string
	totalEntries   int
	totalToolCalls int
	filesRead      int
	linesRead      int
	timeRange      *insightsTimeRange
}

func insightsResolveProjectDir(projectPath string) string {
	target := projectPath
	if target == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return ""
		}
		target = cwd
	}
	return filepath.Join(claudeProjectsDir(), config.ClaudeProjectSlug(target))
}

func insightsHome() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if h := os.Getenv("USERPROFILE"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func insightsSanitizePath(p string) string {
	norm := strings.ReplaceAll(p, "\\", "/")
	normHome := strings.ReplaceAll(insightsHome(), "\\", "/")
	fold := func(s string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(s)
		}
		return s
	}
	normHome = strings.TrimRight(normHome, "/")
	relative := norm
	if normHome != "" && strings.HasPrefix(fold(norm), fold(normHome)) {
		if rest := norm[len(normHome):]; rest == "" || rest[0] == '/' {
			relative = "~" + rest
		}
	}
	parts := strings.Split(relative, "/")
	if len(parts) > 3 {
		parts = parts[len(parts)-3:]
	}
	return strings.Join(parts, "/")
}

func insightsPathIdentByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	}
	return b == '_' || b == '-' || b == '.'
}

func insightsHomeBoundaryByte(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '=', '"', '\'', '`', '(', ')', ';', '&', '|', '<', '>', ',', '{', '}':
		return true
	}
	return false
}

func insightsHomeEndByte(b byte) bool {
	if insightsHomeBoundaryByte(b) {
		return true
	}
	if b < 0x20 || b == 0x7f {
		return true
	}
	switch b {
	case '/', '\\', ':', '$', '!', '*', '?', '[', ']', '#':
		return true
	}
	return false
}

func insightsHomeEndAt(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	b := s[end]
	if insightsHomeEndByte(b) {
		return true
	}
	if b == '.' {
		if end+1 >= len(s) {
			return true
		}
		switch s[end+1] {
		case ' ', '\t', '\n', '\r', '"', '\'', '`', ')', ']', '}':
			return true
		}
		return insightsNonWordRuneAt(s, end+1)
	}
	return insightsNonWordRuneAt(s, end)
}

func insightsNonWordRuneAt(s string, i int) bool {
	if i >= len(s) || s[i] < 0x80 {
		return false
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && size <= 1 {
		return false
	}
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
}

func insightsHomePathForFold(p string) string {
	home := strings.TrimRight(strings.ReplaceAll(insightsHome(), "\\", "/"), "/")
	if home == "" || p == "" {
		return p
	}
	cleaned := pathpkg.Clean(strings.ReplaceAll(p, "\\", "/"))
	cmp := func(s string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(s)
		}
		return s
	}
	c, h := cmp(cleaned), cmp(home)
	if c == h || strings.HasPrefix(c, h+"/") {
		return cleaned
	}
	return p
}

func insightsHomeDoubleSlashStart(s string, i int) int {
	j := i
	for j > 0 && s[j-1] == '/' {
		j--
	}
	if j == i {
		return -1
	}
	if j == 0 || insightsHomeBoundaryByte(s[j-1]) {
		return j
	}
	return -1
}

func insightsHomeStartOK(s string, i int) bool {
	if i == 0 {
		return true
	}
	prev := s[i-1]
	if !(insightsPathIdentByte(prev) || prev == '/' || prev == '\\') {
		return true
	}
	if strings.HasSuffix(s[:i], "://") {
		return true
	}
	return insightsHomeShortOptionStart(s, i, prev)
}

func insightsHomeShortOptionStart(s string, i int, prev byte) bool {
	isLetter := (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z')
	if !(isLetter && i >= 2 && s[i-2] == '-') {
		return false
	}
	return i == 2 || insightsHomeBoundaryByte(s[i-3])
}

func insightsFoldHomeInText(s string) string {
	home := strings.TrimRight(insightsHome(), "/\\")
	if home == "" || s == "" {
		return s
	}
	cands := insightsHomeFoldCandidates(home)
	fold := runtime.GOOS == "windows"
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		matched, extra := insightsHomeMatchAt(s, i, cands, fold)
		if matched > 0 {
			out = out[:len(out)-extra]
			out = append(out, '~')
			i += matched
			continue
		}
		out = append(out, s[i])
		i++
	}
	return string(out)
}

func insightsHomeFoldCandidates(home string) []string {
	cands := []string{home}
	for _, c := range []string{strings.ReplaceAll(home, "\\", "/"), strings.ReplaceAll(home, "/", "\\")} {
		dup := false
		for _, have := range cands {
			dup = dup || have == c
		}
		if !dup {
			cands = append(cands, c)
		}
	}
	return cands
}

func insightsHomeFoldStart(s string, i int) (bool, int) {
	if insightsHomeStartOK(s, i) {
		return true, 0
	}
	if i > 0 && s[i-1] == '/' {
		if j := insightsHomeDoubleSlashStart(s, i); j >= 0 {
			return true, i - j
		}
	}
	return false, 0
}

func insightsHomeMatchAt(s string, i int, cands []string, fold bool) (int, int) {
	ok, extra := insightsHomeFoldStart(s, i)
	if !ok {
		return 0, 0
	}
	for _, c := range cands {
		if extra > 0 && c[0] != '/' {
			continue
		}
		end := i + len(c)
		if end > len(s) || !insightsHomeEndAt(s, end) {
			continue
		}
		seg := s[i:end]
		if seg == c || (fold && strings.EqualFold(seg, c)) {
			return len(c), extra
		}
	}
	return 0, extra
}

var insightsEscapeRe = lazyRe(`(?s)(?:\x1b\[|\x{9b})[0-?]*[ -.]*[@-~]|\x1b\].*?(?:\x07|\x1b\\)|\x1b[ -.]+[0-~]|\x1b[0-~]`)

func insightsStripEscapes(s string) string {
	for {
		if !strings.Contains(s, "\x1b") && !strings.Contains(s, "\u009b") {
			return s
		}
		t := insightsEscapeRe().ReplaceAllString(s, "")
		if t == s {
			return s
		}
		s = t
	}
}

func insightsFoldFreeText(s string) string {
	return insightsFoldHomeInText(insightsStripEscapes(insightsFoldHomeInText(s)))
}

func insightsSliceRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func insightsStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func insightsSanitizeToolInput(toolName string, input map[string]any) string {
	name := strings.ToLower(toolName)
	switch name {
	case "bash", "shell", "terminal":
		return "command: " + insightsSliceRunes(insightsFoldFreeText(insightsStr(input, "command")), insightsInputSummaryMax)
	case "read", "write", "edit", "multiedit":
		return "file_path: " + insightsSanitizePath(insightsFoldHomeInText(insightsHomePathForFold(insightsStr(input, "file_path"))))
	case "grep", "glob":
		return insightsSanitizeSearchInput(input)
	case "agent":
		return "description: " + insightsSliceRunes(insightsFoldFreeText(insightsStr(input, "description")), 100)
	case "webfetch", "websearch":
		return insightsSanitizeWebInput(input)
	}
	return insightsSanitizeFallbackInput(input)
}

func insightsSanitizeSearchInput(input map[string]any) string {
	pattern := insightsSliceRunes(insightsFoldFreeText(insightsStr(input, "pattern")), 80)
	path := insightsStr(input, "path")
	if path != "" {
		return fmt.Sprintf("pattern: %s in %s", pattern, insightsSanitizePath(insightsFoldHomeInText(insightsHomePathForFold(path))))
	}
	return "pattern: " + pattern
}

func insightsSanitizeWebInput(input map[string]any) string {
	rawURL := insightsStr(input, "url")
	query := insightsStr(input, "query")
	if rawURL != "" {
		if u, err := url.Parse(rawURL); err == nil && u.Hostname() != "" {
			return "domain: " + u.Hostname()
		}
		return "url: (invalid)"
	}
	if query != "" {
		return "query: " + insightsSliceRunes(insightsFoldFreeText(query), 80)
	}
	return "(no extractable metadata)"
}

func insightsSanitizeFallbackInput(input map[string]any) string {
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		if len(pairs) >= 2 {
			break
		}
		if v, ok := input[k].(string); ok {
			pairs = append(pairs, fmt.Sprintf("%s: %s", k, insightsSliceRunes(insightsFoldFreeText(v), 60)))
		}
	}
	if len(pairs) == 0 {
		return "(no extractable metadata)"
	}
	return strings.Join(pairs, ", ")
}

var insightsCapabilityKeywords = []struct {
	capability string
	keywords   []string
}{
	{"execute", []string{"bash", "shell", "terminal", "run", "exec", "command"}},
	{"read", []string{"read", "cat", "head", "tail", "view", "open", "notebookread"}},
	{"write", []string{"write", "edit", "multiedit", "notebookedit", "create", "save", "patch", "insert", "delete"}},
	{"search", []string{"glob", "grep", "find", "search", "ripgrep", "rg", "ls"}},
	{"agent", []string{"agent", "spawn", "delegate", "subprocess", "task", "worker"}},
	{"network", []string{"webfetch", "websearch", "fetch", "curl", "http", "request", "api"}},
}

func insightsClassifyCapability(toolName string) string {
	lower := strings.ToLower(toolName)
	for _, group := range insightsCapabilityKeywords {
		for _, kw := range group.keywords {
			if lower == kw || strings.HasPrefix(lower, kw) {
				return group.capability
			}
		}
	}
	return "execute"
}

func insightsExtractErrorSnippet(content any) (string, bool) {
	switch c := content.(type) {
	case string:
		return insightsErrorSnippetOfText(c)
	case []any:
		return insightsErrorSnippetOfBlocks(c)
	}
	return "", false
}

func insightsErrorSnippetOfText(c string) (string, bool) {
	first := c
	if idx := strings.Index(c, "\n"); idx != -1 {
		first = c[:idx]
	}
	lf := strings.ToLower(first)
	for _, kw := range []string{"error", "failed", "exception", "not found"} {
		if strings.Contains(lf, kw) {
			return insightsSliceRunes(insightsFoldFreeText(first), 100), true
		}
	}
	return "", false
}

func insightsErrorSnippetOfBlocks(blocks []any) (string, bool) {
	for _, block := range blocks {
		if m, ok := block.(map[string]any); ok {
			if t, ok := m["text"].(string); ok {
				return insightsExtractErrorSnippet(t)
			}
		}
	}
	return "", false
}

func insightsParseLine(raw string) *insightsEntry {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	typ, _ := obj["type"].(string)
	if typ != "user" && typ != "assistant" {
		return nil
	}
	msg, ok := obj["message"].(map[string]any)
	if !ok {
		return nil
	}
	timestamp, _ := obj["timestamp"].(string)
	sessionID, _ := obj["sessionId"].(string)
	gitBranch, _ := obj["gitBranch"].(string)

	inputTokens, outputTokens := insightsParseUsage(msg)

	entry := &insightsEntry{
		typ:          typ,
		timestamp:    timestamp,
		sessionID:    sessionID,
		gitBranch:    gitBranch,
		inputTokens:  inputTokens,
		outputTokens: outputTokens,
	}

	content, _ := msg["content"].([]any)
	for _, blockAny := range content {
		b, ok := blockAny.(map[string]any)
		if !ok {
			continue
		}
		insightsApplyBlock(entry, b)
	}
	return entry
}

func insightsParseUsage(msg map[string]any) (inputTokens, outputTokens int) {
	usage, ok := msg["usage"].(map[string]any)
	if !ok {
		return 0, 0
	}
	if v, ok := usage["input_tokens"].(float64); ok {
		inputTokens = int(v)
	}
	if v, ok := usage["output_tokens"].(float64); ok {
		outputTokens = int(v)
	}
	return inputTokens, outputTokens
}

func insightsApplyBlock(entry *insightsEntry, b map[string]any) {
	btype, _ := b["type"].(string)
	switch btype {
	case "text":
		if text, ok := b["text"].(string); ok {
			entry.hasText = true
			entry.textLength += len([]rune(text))
		}
	case "tool_use":
		insightsApplyToolUse(entry, b)
	case "tool_result":
		insightsApplyToolResult(entry, b)
	}
}

func insightsApplyToolUse(entry *insightsEntry, b map[string]any) {
	id, idOK := b["id"].(string)
	nm, nmOK := b["name"].(string)
	if !idOK || !nmOK {
		return
	}
	input, _ := b["input"].(map[string]any)
	if input == nil {
		input = map[string]any{}
	}
	entry.toolCalls = append(entry.toolCalls, insightsToolCall{
		id:           id,
		name:         nm,
		inputSummary: insightsSanitizeToolInput(nm, input),
		capability:   insightsClassifyCapability(nm),
	})
}

func insightsApplyToolResult(entry *insightsEntry, b map[string]any) {
	toolUseID, ok := b["tool_use_id"].(string)
	if !ok {
		return
	}
	isError := b["is_error"] == true
	tr := insightsToolResult{toolUseID: toolUseID, isError: isError}
	if isError {
		if snippet, ok := insightsExtractErrorSnippet(b["content"]); ok {
			tr.errorSnippet = snippet
			tr.hasSnippet = true
		}
	}
	entry.toolResults = append(entry.toolResults, tr)
}

func insightsGroupIntoSessions(entries []insightsEntry) []insightsSession {
	bySession, order := insightsGroupEntriesBySession(entries)

	var sessions []insightsSession
	for _, sessionID := range order {
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		sessions = append(sessions, insightsBuildSession(sessionID, bySession[sessionID]))
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].startTime < sessions[j].startTime
	})
	return sessions
}

func insightsGroupEntriesBySession(entries []insightsEntry) (map[string][]insightsEntry, []string) {
	bySession := map[string][]insightsEntry{}
	var order []string
	for _, e := range entries {
		key := e.sessionID
		if key == "" {
			key = "unknown"
		}
		if _, seen := bySession[key]; !seen {
			order = append(order, key)
		}
		bySession[key] = append(bySession[key], e)
	}
	return bySession, order
}

func insightsBuildSession(sessionID string, sessionEntries []insightsEntry) insightsSession {
	sort.SliceStable(sessionEntries, func(i, j int) bool {
		return sessionEntries[i].timestamp < sessionEntries[j].timestamp
	})
	toolCallCount, errorCount, inputTokens, outputTokens := 0, 0, 0, 0
	for _, e := range sessionEntries {
		toolCallCount += len(e.toolCalls)
		errorCount += insightsCountErrorResults(e.toolResults)
		inputTokens += e.inputTokens
		outputTokens += e.outputTokens
	}
	start, end, branch := "", "", ""
	if len(sessionEntries) > 0 {
		start = sessionEntries[0].timestamp
		end = sessionEntries[len(sessionEntries)-1].timestamp
		branch = sessionEntries[0].gitBranch
	}
	return insightsSession{
		sessionID:     sessionID,
		entries:       sessionEntries,
		startTime:     start,
		endTime:       end,
		gitBranch:     branch,
		toolCallCount: toolCallCount,
		errorCount:    errorCount,
		inputTokens:   inputTokens,
		outputTokens:  outputTokens,
	}
}

func insightsCountErrorResults(results []insightsToolResult) int {
	n := 0
	for _, r := range results {
		if r.isError {
			n++
		}
	}
	return n
}

func insightsExtractSessions(projectDir string, since *time.Time) insightsExtraction {
	metas, err := insightsListSessionFiles(projectDir, insightsMaxFiles)
	if err != nil {
		return insightsExtraction{projectPath: projectDir}
	}

	var st insightsScanState
	for _, fm := range metas {
		if st.done {
			break
		}
		st.scanFile(fm.path, since)
	}

	sessions := insightsGroupIntoSessions(st.entries)
	totalToolCalls := 0
	for _, e := range st.entries {
		totalToolCalls += len(e.toolCalls)
	}

	return insightsExtraction{
		sessions:       sessions,
		projectPath:    projectDir,
		totalEntries:   len(st.entries),
		totalToolCalls: totalToolCalls,
		filesRead:      st.filesRead,
		linesRead:      st.linesRead,
		timeRange:      insightsSessionsTimeRange(sessions),
	}
}

type insightsFileMeta struct {
	path  string
	mtime int64
}

func insightsListSessionFiles(projectDir string, maxFiles int) ([]insightsFileMeta, error) {
	dirEntries, err := os.ReadDir(projectDir)
	if err != nil {
		return nil, err
	}
	var metas []insightsFileMeta
	for _, de := range dirEntries {
		if !strings.HasSuffix(de.Name(), ".jsonl") {
			continue
		}
		fp := filepath.Join(projectDir, de.Name())
		var m int64
		if fi, statErr := os.Stat(fp); statErr == nil {
			m = fi.ModTime().UnixMilli()
		}
		metas = append(metas, insightsFileMeta{path: fp, mtime: m})
	}
	sort.SliceStable(metas, func(i, j int) bool { return metas[i].mtime > metas[j].mtime })
	if len(metas) > maxFiles {
		metas = metas[:maxFiles]
	}
	return metas, nil
}

type insightsScanState struct {
	entries   []insightsEntry
	linesRead int
	filesRead int
	done      bool
}

func (st *insightsScanState) scanFile(path string, since *time.Time) {
	f, openErr := os.Open(path)
	if openErr != nil {
		return
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if st.linesRead >= insightsMaxLines {
			st.done = true
			break
		}
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" {
			continue
		}
		st.linesRead++
		entry := insightsParseLine(trimmed)
		if entry == nil || insightsEntryBefore(entry, since) {
			continue
		}
		st.entries = append(st.entries, *entry)
	}
	_ = f.Close()
	st.filesRead++
}

func insightsEntryBefore(entry *insightsEntry, since *time.Time) bool {
	if since == nil || entry.timestamp == "" {
		return false
	}
	ts, perr := insightsParseTimestamp(entry.timestamp)
	return perr == nil && ts.Before(*since)
}

func insightsSessionsTimeRange(sessions []insightsSession) *insightsTimeRange {
	if len(sessions) == 0 {
		return nil
	}
	start := sessions[0].startTime
	end := sessions[len(sessions)-1].endTime
	if start != "" && end != "" {
		return &insightsTimeRange{Start: start, End: end}
	}
	return nil
}

func insightsParseTimestamp(ts string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02T15:04:05.000Z",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable timestamp")
}

type insightsPattern struct {
	Category           string   `json:"category"`
	Severity           string   `json:"severity"`
	Description        string   `json:"description"`
	Evidence           []string `json:"evidence"`
	SuggestedAction    string   `json:"suggestedAction"`
	AffectedCapability string   `json:"affectedCapability"`
	Frequency          int      `json:"frequency"`
	SessionIDs         []string `json:"sessionIds"`
}

type insightsResult struct {
	patterns       []insightsPattern
	sessionCount   int
	totalToolCalls int
	analysisNote   string
}

type insightsReport struct {
	Patterns       []insightsPattern  `json:"patterns"`
	SessionCount   int                `json:"sessionCount"`
	TotalToolCalls int                `json:"totalToolCalls"`
	AnalysisNote   string             `json:"analysisNote"`
	ProjectDir     string             `json:"projectDir"`
	FilesRead      int                `json:"filesRead"`
	TimeRange      *insightsTimeRange `json:"timeRange"`
}

func insightsKeyForToolCall(tc insightsToolCall) string {
	return tc.name + "::" + insightsSliceRunes(tc.inputSummary, 80)
}

func insightsAllCalls(s insightsSession) []insightsToolCall {
	out := make([]insightsToolCall, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.toolCalls...)
	}
	return out
}

func insightsDetectLoops(sessions []insightsSession) []insightsPattern {
	loops := make([]insightsPattern, 0, len(sessions))
	for _, session := range sessions {
		allCalls := insightsAllCalls(session)
		found, foundOrder := insightsFindLoopRuns(allCalls)
		for _, key := range foundOrder {
			loops = append(loops, insightsLoopPattern(key, found[key], allCalls, session.sessionID))
		}
	}
	return insightsMergeByDescription(loops)
}

func insightsFindLoopRuns(allCalls []insightsToolCall) (map[string]int, []string) {
	runKey := ""
	runLen := 0
	found := map[string]int{}
	var foundOrder []string
	for _, call := range allCalls {
		key := insightsKeyForToolCall(call)
		if key != runKey {
			runKey = key
			runLen = 1
			continue
		}
		runLen++
		if runLen >= insightsLoopThreshold && runLen > found[key] {
			if _, seen := found[key]; !seen {
				foundOrder = append(foundOrder, key)
			}
			found[key] = runLen
		}
	}
	return found, foundOrder
}

func insightsLoopPattern(key string, count int, allCalls []insightsToolCall, sessionID string) insightsPattern {
	toolName, inputSummary := key, ""
	if idx := strings.Index(key, "::"); idx != -1 {
		toolName = key[:idx]
		inputSummary = key[idx+2:]
	}
	severity := "medium"
	if count >= 5 {
		severity = "high"
	}
	inputPattern := inputSummary
	if inputPattern == "" {
		inputPattern = "(unknown)"
	}
	capability := "execute"
	for _, c := range allCalls {
		if c.name == toolName {
			capability = c.capability
			break
		}
	}
	return insightsPattern{
		Category:    "loop",
		Severity:    severity,
		Description: fmt.Sprintf("%s called %d times consecutively with same input", toolName, count),
		Evidence: []string{
			"Tool: " + toolName,
			"Input pattern: " + inputPattern,
			fmt.Sprintf("Repetitions: %d", count),
		},
		SuggestedAction:    fmt.Sprintf("Add a LOG or DENY rule for repeated %s calls with this pattern to prevent loops", toolName),
		AffectedCapability: capability,
		Frequency:          count,
		SessionIDs:         []string{sessionID},
	}
}

func insightsDetectErrorSpirals(sessions []insightsSession) []insightsPattern {
	spirals := make([]insightsPattern, 0, len(sessions))
	for _, session := range sessions {
		spirals = append(spirals, insightsSessionSpirals(session)...)
	}
	return insightsMergeByDescription(spirals)
}

type insightsSpiralState struct {
	errorRun    int
	lastTool    string
	lastSnippet string
}

func (st *insightsSpiralState) record(toolName string, result insightsToolResult) {
	if toolName == st.lastTool {
		st.errorRun++
		return
	}
	st.errorRun = 1
	st.lastTool = toolName
	st.lastSnippet = ""
	if result.hasSnippet {
		st.lastSnippet = result.errorSnippet
	}
}

func insightsSessionSpirals(session insightsSession) []insightsPattern {
	callByID := map[string]insightsToolCall{}
	for _, entry := range session.entries {
		for _, call := range entry.toolCalls {
			callByID[call.id] = call
		}
	}
	results := make([]insightsToolResult, 0, len(session.entries))
	for _, e := range session.entries {
		results = append(results, e.toolResults...)
	}
	var spirals []insightsPattern
	var st insightsSpiralState
	for _, result := range results {
		if !result.isError {
			st.errorRun = 0
			st.lastTool = ""
			continue
		}
		toolName := "unknown"
		call, ok := callByID[result.toolUseID]
		if ok {
			toolName = call.name
		}
		st.record(toolName, result)
		if st.errorRun >= insightsErrorSpiralThresh {
			capability := "execute"
			if ok {
				capability = call.capability
			}
			spirals = append(spirals, insightsSpiralPattern(session.sessionID, toolName, capability, st))
			st.errorRun = 0
		}
	}
	return spirals
}

func insightsSpiralPattern(sessionID, toolName, capability string, st insightsSpiralState) insightsPattern {
	severity := "medium"
	if st.errorRun >= 5 {
		severity = "high"
	}
	errPattern := st.lastSnippet
	if errPattern == "" {
		errPattern = "(no snippet)"
	}
	return insightsPattern{
		Category:    "error-spiral",
		Severity:    severity,
		Description: fmt.Sprintf("%s produced %d consecutive errors", toolName, st.errorRun),
		Evidence: []string{
			"Tool: " + toolName,
			"Error pattern: " + errPattern,
			fmt.Sprintf("Error count: %d", st.errorRun),
		},
		SuggestedAction:    fmt.Sprintf("Add an ASK rule to prompt before repeated %s calls that produce errors", toolName),
		AffectedCapability: capability,
		Frequency:          st.errorRun,
		SessionIDs:         []string{sessionID},
	}
}

func insightsDetectApprovalFatigue(sessions []insightsSession) []insightsPattern {
	var results []insightsPattern
	for _, session := range sessions {
		if p, ok := insightsSessionApprovalFatigue(session); ok {
			results = append(results, p)
		}
	}
	return insightsMergeByDescription(results)
}

func insightsSessionApprovalFatigue(session insightsSession) (insightsPattern, bool) {
	userEntries := insightsUserTextEntries(session)
	if len(userEntries) < 3 {
		return insightsPattern{}, false
	}
	veryShortCount := 0
	for _, e := range userEntries {
		if e.textLength <= 15 {
			veryShortCount++
		}
	}
	ratio := float64(veryShortCount) / float64(len(userEntries))
	if ratio < insightsApprovalFatigueRatio {
		return insightsPattern{}, false
	}
	topCap, topCalls := insightsTopCapability(session)
	severity := "medium"
	if ratio >= 0.8 {
		severity = "high"
	}
	return insightsPattern{
		Category:    "approval-fatigue",
		Severity:    severity,
		Description: fmt.Sprintf("%d%% of user responses in session were very short (approval fatigue)", int(math.Round(ratio*100))),
		Evidence: []string{
			fmt.Sprintf("Short responses: %d of %d", veryShortCount, len(userEntries)),
			fmt.Sprintf("Most active capability: %s (%d calls)", topCap, topCalls),
			"Session: " + insightsSliceRunes(session.sessionID, 8),
		},
		SuggestedAction:    fmt.Sprintf("Review %s rules — excessive ASK prompts may be triggering fatigue. Tune rules to ALLOW low-risk %s calls automatically", topCap, topCap),
		AffectedCapability: topCap,
		Frequency:          veryShortCount,
		SessionIDs:         []string{session.sessionID},
	}, true
}

func insightsUserTextEntries(session insightsSession) []insightsEntry {
	var userEntries []insightsEntry
	for _, e := range session.entries {
		if e.typ == "user" && e.hasText {
			userEntries = append(userEntries, e)
		}
	}
	return userEntries
}

func insightsTopCapability(session insightsSession) (string, int) {
	capabilityFreq, capOrder := insightsCapabilityTally([]insightsSession{session})
	topCap := "unknown"
	topCount := -1
	for _, cap := range capOrder {
		if capabilityFreq[cap] > topCount {
			topCount = capabilityFreq[cap]
			topCap = cap
		}
	}
	return topCap, capabilityFreq[topCap]
}

func insightsCapabilityTally(sessions []insightsSession) (map[string]int, []string) {
	capFreq := map[string]int{}
	var capOrder []string
	for _, session := range sessions {
		for _, entry := range session.entries {
			for _, call := range entry.toolCalls {
				if _, seen := capFreq[call.capability]; !seen {
					capOrder = append(capOrder, call.capability)
				}
				capFreq[call.capability]++
			}
		}
	}
	return capFreq, capOrder
}

var (
	insightsEnvFileRe     = lazyRe(`(?i)\.env|secrets?/|\.aws/|\.ssh/|credentials`)
	insightsNetworkUnusRe = lazyRe(`(?i)\b(ngrok|webhook\.site|requestbin|burp)\b`)
)

func insightsDetectSecuritySignals(sessions []insightsSession) []insightsPattern {
	var signals []insightsPattern
	envAccesses, networkSignals := insightsCollectSecuritySignals(sessions)

	if len(envAccesses) > 0 {
		signals = append(signals, insightsSecurityPattern(envAccesses, "access: ",
			fmt.Sprintf("%d access(es) to secret/env files detected", len(envAccesses)),
			"Add a DENY rule for read/write access to .env, secrets/, .aws/, .ssh/ paths",
			"read"))
	}

	if len(networkSignals) > 0 {
		signals = append(signals, insightsSecurityPattern(networkSignals, "request: ",
			fmt.Sprintf("%d network call(s) to unusual domains detected", len(networkSignals)),
			"Add a DENY or ASK rule for network calls to tunneling/webhook inspection domains",
			"network"))
	}

	return signals
}

type insightsSigEntry struct{ summary, sessionID string }

func insightsCollectSecuritySignals(sessions []insightsSession) (envAccesses, networkSignals []insightsSigEntry) {
	for _, session := range sessions {
		for _, entry := range session.entries {
			for _, call := range entry.toolCalls {
				sig := insightsSigEntry{summary: call.inputSummary, sessionID: session.sessionID}
				if insightsIsSecretAccess(call) {
					envAccesses = append(envAccesses, sig)
				}
				if insightsIsUnusualNetwork(call) {
					networkSignals = append(networkSignals, sig)
				}
			}
		}
	}
	return envAccesses, networkSignals
}

func insightsIsSecretAccess(call insightsToolCall) bool {
	return (call.capability == "read" || call.capability == "write") &&
		insightsEnvFileRe().MatchString(call.inputSummary)
}

func insightsIsUnusualNetwork(call insightsToolCall) bool {
	return call.capability == "network" && insightsNetworkUnusRe().MatchString(call.inputSummary)
}

func insightsSecurityPattern(entries []insightsSigEntry, evidencePrefix, description, action, capability string) insightsPattern {
	evidence := make([]string, 0, 3)
	for i := 0; i < len(entries) && i < 3; i++ {
		evidence = append(evidence, evidencePrefix+entries[i].summary)
	}
	return insightsPattern{
		Category:           "security",
		Severity:           "high",
		Description:        description,
		Evidence:           evidence,
		SuggestedAction:    action,
		AffectedCapability: capability,
		Frequency:          len(entries),
		SessionIDs:         insightsUniqueSessionIDs(entries, func(s insightsSigEntry) string { return s.sessionID }),
	}
}

func insightsUniqueSessionIDs[T any](items []T, key func(T) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		k := key(it)
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func insightsDetectHotspots(sessions []insightsSession) []insightsPattern {
	capFreq, capOrder := insightsCapabilityTally(sessions)
	total := 0
	for _, v := range capFreq {
		total += v
	}
	if total == 0 {
		return nil
	}
	var hotspots []insightsPattern
	for _, cap := range capOrder {
		count := capFreq[cap]
		ratio := float64(count) / float64(total)
		if ratio >= 0.5 && count >= 20 {
			hotspots = append(hotspots, insightsHotspotPattern(cap, count, total, ratio, len(sessions)))
		}
	}
	return hotspots
}

func insightsHotspotPattern(cap string, count, total int, ratio float64, sessionCount int) insightsPattern {
	return insightsPattern{
		Category:    "hotspot",
		Severity:    "low",
		Description: fmt.Sprintf("%s accounts for %d%% of all tool calls (%d total)", cap, int(math.Round(ratio*100)), count),
		Evidence: []string{
			"Capability: " + cap,
			fmt.Sprintf("Calls: %d of %d total", count, total),
			fmt.Sprintf("Sessions analyzed: %d", sessionCount),
		},
		SuggestedAction:    fmt.Sprintf("Review existing %s rules — high frequency may indicate missing allow-list rules causing unnecessary evaluations", cap),
		AffectedCapability: cap,
		Frequency:          count,
		SessionIDs:         []string{},
	}
}

func insightsDetectTimeSinks(sessions []insightsSession) []insightsPattern {
	var sinks []insightsPattern
	for _, session := range sessions {
		totalTokens := session.inputTokens + session.outputTokens
		calls := session.toolCallCount
		if calls < 5 || totalTokens < 10_000 {
			continue
		}
		tokensPerCall := float64(totalTokens) / float64(calls)
		if tokensPerCall > 5_000 {
			sinks = append(sinks, insightsPattern{
				Category:    "time-sink",
				Severity:    "low",
				Description: fmt.Sprintf("Session used %d tokens per tool call (high spinner ratio)", int(math.Round(tokensPerCall))),
				Evidence: []string{
					fmt.Sprintf("Total tokens: %d", totalTokens),
					fmt.Sprintf("Tool calls: %d", calls),
					fmt.Sprintf("Tokens/call: %d", int(math.Round(tokensPerCall))),
				},
				SuggestedAction:    "Consider ALLOW rules for common safe operations to reduce evaluation overhead in high-token sessions",
				AffectedCapability: "execute",
				Frequency:          1,
				SessionIDs:         []string{session.sessionID},
			})
		}
	}
	return insightsMergeByDescription(sinks)
}

func insightsMergeByDescription(patterns []insightsPattern) []insightsPattern {
	merged := map[string]int{}
	var out []insightsPattern
	for _, p := range patterns {
		key := p.Description
		if idx, ok := merged[key]; ok {
			out[idx].Frequency += p.Frequency
			out[idx].SessionIDs = append(out[idx].SessionIDs, p.SessionIDs...)
		} else {
			cp := p
			ids := make([]string, len(p.SessionIDs))
			copy(ids, p.SessionIDs)
			cp.SessionIDs = ids
			merged[key] = len(out)
			out = append(out, cp)
		}
	}
	return out
}

func insightsAnalyzeConversations(sessions []insightsSession, categoryFilter string) insightsResult {
	var allPatterns []insightsPattern
	allPatterns = append(allPatterns, insightsDetectLoops(sessions)...)
	allPatterns = append(allPatterns, insightsDetectErrorSpirals(sessions)...)
	allPatterns = append(allPatterns, insightsDetectApprovalFatigue(sessions)...)
	allPatterns = append(allPatterns, insightsDetectSecuritySignals(sessions)...)
	allPatterns = append(allPatterns, insightsDetectHotspots(sessions)...)
	allPatterns = append(allPatterns, insightsDetectTimeSinks(sessions)...)

	filtered := allPatterns
	if categoryFilter != "" {
		filtered = nil
		for _, p := range allPatterns {
			if p.Category == categoryFilter {
				filtered = append(filtered, p)
			}
		}
	}

	sevRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(filtered, func(i, j int) bool {
		sd := sevRank[filtered[i].Severity] - sevRank[filtered[j].Severity]
		if sd != 0 {
			return sd < 0
		}
		return filtered[i].Frequency > filtered[j].Frequency
	})

	totalToolCalls := 0
	for _, s := range sessions {
		totalToolCalls += s.toolCallCount
	}

	note := fmt.Sprintf("%d pattern(s) detected across %d session(s).", len(filtered), len(sessions))
	if len(filtered) == 0 {
		note = "No significant behavioral patterns detected."
	}

	if filtered == nil {
		filtered = []insightsPattern{}
	}

	return insightsResult{
		patterns:       filtered,
		sessionCount:   len(sessions),
		totalToolCalls: totalToolCalls,
		analysisNote:   note,
	}
}

func insightsPrintHuman(result insightsResult, filesRead int) {
	severityIcon := map[string]string{
		"high":   "[HIGH]",
		"medium": "[MED] ",
		"low":    "[LOW] ",
	}
	fmt.Fprintf(os.Stdout, "Analyzed %d conversation file(s) across %d session(s)\n", filesRead, result.sessionCount)
	fmt.Fprintf(os.Stdout, "Total tool calls: %d\n\n", result.totalToolCalls)
	fmt.Fprintln(os.Stdout, result.analysisNote)

	if len(result.patterns) > 0 {
		fmt.Fprintln(os.Stdout)
		for _, p := range result.patterns {
			icon, ok := severityIcon[p.Severity]
			if !ok {
				icon = "[???]"
			}
			fmt.Fprintf(os.Stdout, "%s [%s] %s\n", icon, p.Category, p.Description)
			for _, ev := range p.Evidence {
				fmt.Fprintf(os.Stdout, "         %s\n", ev)
			}
			fmt.Fprintf(os.Stdout, "         → %s\n", p.SuggestedAction)
			fmt.Fprintln(os.Stdout)
		}
	}
}

func newProductivityCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "productivity",
		Short: "Composite agent productivity score (0-100) from audit telemetry",
		Long: "ssg productivity — agent productivity score\n\n" +
			"Usage:\n" +
			"  ssg productivity show  [--json] [--date=YYYY-MM-DD]\n" +
			"  ssg productivity trend [--json] [--days=N]",
	}
	cmd.AddCommand(newProductivityShowCmd(), newProductivityTrendCmd())
	return cmd
}

func newProductivityShowCmd() *cobra.Command {
	var (
		jsonOut bool
		date    string
	)
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show today's productivity score (or any past day)",
		RunE: func(_ *cobra.Command, _ []string) error {
			d, err := productivityParseDate(date)
			if err != nil {
				if jsonOut {
					_ = memoryPrintJSON(map[string]any{"error": err.Error()})
				} else {
					fmt.Fprintln(os.Stderr, err.Error())
				}
				osExit(1)
				return nil
			}
			result := productivityWithDB(func(sqldb *sql.DB) (*productivityScore, error) {
				return productivityScoreForDate(sqldb, d, productivityGlobalProject, productivityGlobalAgent)
			})
			if result == nil {
				if jsonOut {
					_ = memoryPrintJSON(map[string]any{"error": "database unavailable"})
				}
				osExit(1)
				return nil
			}
			if jsonOut {
				return memoryPrintJSON(productivityScoreToWire(*result))
			}
			productivityPrintShowPretty(*result)
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringVar(&date, "date", "", "score for a past day (YYYY-MM-DD, default today UTC)")
	return cmd
}

func newProductivityTrendCmd() *cobra.Command {
	var (
		jsonOut bool
		days    int
	)
	cmd := &cobra.Command{
		Use:   "trend",
		Short: "Show trailing N daily productivity scores",
		RunE: func(_ *cobra.Command, _ []string) error {
			return productivityRunTrend(jsonOut, days)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.IntVar(&days, "days", productivityTrendDefaultDays, "trailing window in days (max 365)")
	return cmd
}

func productivityRunTrend(jsonOut bool, days int) error {
	d, err := productivityClampDays(days)
	if err != nil {
		if jsonOut {
			_ = memoryPrintJSON(map[string]any{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err.Error())
		}
		osExit(1)
		return nil
	}
	result := productivityWithDB(func(sqldb *sql.DB) ([]productivityScore, error) {
		return productivityTrendScores(sqldb, productivityGlobalProject, productivityGlobalAgent, d), nil
	})
	if result == nil {
		if jsonOut {
			_ = memoryPrintJSON(map[string]any{"error": "database unavailable"})
		}
		osExit(1)
		return nil
	}
	if jsonOut {
		wire := make([]map[string]any, 0, len(result))
		for _, s := range result {
			wire = append(wire, productivityScoreToWire(s))
		}
		return memoryPrintJSON(map[string]any{"days": d, "scores": wire})
	}
	productivityPrintTrendPretty(result)
	return nil
}

var productivityDateRe = lazyRe(`^\d{4}-\d{2}-\d{2}$`)

func productivityParseDate(raw string) (string, error) {
	if raw == "" {
		return productivityTodayUTC(), nil
	}
	if !productivityDateRe().MatchString(raw) {
		return "", fmt.Errorf("invalid --date '%s'. expected YYYY-MM-DD", raw)
	}
	return raw, nil
}

func productivityClampDays(n int) (int, error) {
	if n <= 0 {
		return 0, fmt.Errorf("invalid --days '%d'. expected positive integer", n)
	}
	if n > productivityTrendMaxDays {
		n = productivityTrendMaxDays
	}
	return n, nil
}

func productivityWithDB[T any](fn func(*sql.DB) (T, error)) T {
	var zero T
	dbPath := config.DBPath()
	database, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Database unavailable: %s\n", err.Error())
		fmt.Fprintln(os.Stderr, "Run \"ssg init\" to initialize SigmaShake.")
		return zero
	}
	defer database.Close()
	if err := database.EnsureProductivity(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Database unavailable: %s\n", err.Error())
		return zero
	}
	out, err := fn(database.SQLDB())
	if err != nil {
		fmt.Fprintf(os.Stderr, "Database error: %s\n", err.Error())
		return zero
	}
	return out
}

type productivityInputs struct {
	TotalDecisions       int     `json:"totalDecisions"`
	DecisionsPerMin      float64 `json:"decisionsPerMin"`
	RetryRate            float64 `json:"retryRate"`
	ForceRate            float64 `json:"forceRate"`
	BlockedRatio         float64 `json:"blockedRatio"`
	ApprovalLatencyP50Ms float64 `json:"approvalLatencyP50Ms"`
	WindowStartTs        int64   `json:"windowStartTs"`
	WindowEndTs          int64   `json:"windowEndTs"`
}

type productivityScore struct {
	Score      float64
	Date       string
	Project    string
	Agent      string
	Inputs     productivityInputs
	ComputedAt int64
}

func productivityUTCDateString(epochSeconds int64) string {
	return time.Unix(epochSeconds, 0).UTC().Format("2006-01-02")
}

func productivityTodayUTC() string {
	return productivityUTCDateString(time.Now().Unix())
}

func productivityDayBoundsUTC(date string) (start, end int64) {
	t, err := time.Parse("2006-01-02", date)
	if err == nil {
		start = t.UTC().Unix()
	}
	return start, start + 86_400
}

func productivityComputeInputs(sqldb *sql.DB, windowStartTs, windowEndTs int64) (productivityInputs, error) {
	ctx := context.Background()

	var total, blocked, forced sql.NullInt64
	err := sqldb.QueryRowContext(ctx,
		`SELECT
		   COUNT(*) AS total,
		   SUM(CASE WHEN decision IN ('block','ask','deny') THEN 1 ELSE 0 END) AS blocked,
		   SUM(CASE WHEN decision = 'force' THEN 1 ELSE 0 END) AS forced
		 FROM audit_log
		 WHERE timestamp >= ? AND timestamp < ?`,
		windowStartTs, windowEndTs).Scan(&total, &blocked, &forced)
	if err != nil {
		return productivityInputs{}, err
	}
	totalN := int(total.Int64)
	blockedN := int(blocked.Int64)
	forcedN := int(forced.Int64)

	retries := productivityCountRetriesScan(sqldb, windowStartTs, windowEndTs)

	rows, err := sqldb.QueryContext(ctx,
		`SELECT (resolved_at - created_at) AS lat
		 FROM pending_approvals
		 WHERE resolved_at IS NOT NULL
		   AND created_at >= ? AND created_at < ?
		   AND resolved_at >= created_at
		 ORDER BY lat ASC`,
		windowStartTs, windowEndTs)
	var latencies []float64
	if err == nil {
		for rows.Next() {
			var lat float64
			if scanErr := rows.Scan(&lat); scanErr == nil {
				latencies = append(latencies, lat)
			}
		}
		_ = rows.Close()
	}

	var approvalLatencyP50Ms float64
	if len(latencies) > 0 {
		approvalLatencyP50Ms = latencies[len(latencies)/2] * 1000
	}

	windowSeconds := windowEndTs - windowStartTs
	if windowSeconds < 1 {
		windowSeconds = 1
	}
	var decisionsPerMin float64
	if totalN != 0 {
		decisionsPerMin = (float64(totalN) / float64(windowSeconds)) * 60
	}

	in := productivityInputs{
		TotalDecisions:       totalN,
		DecisionsPerMin:      decisionsPerMin,
		ApprovalLatencyP50Ms: approvalLatencyP50Ms,
		WindowStartTs:        windowStartTs,
		WindowEndTs:          windowEndTs,
	}
	if totalN != 0 {
		in.RetryRate = float64(retries) / float64(totalN)
		in.ForceRate = float64(forcedN) / float64(totalN)
		in.BlockedRatio = float64(blockedN) / float64(totalN)
	}
	return in, nil
}

func productivityRetryKey(tool, input sql.NullString) string {
	sum := sha256.Sum256([]byte(input.String))
	var nulls byte
	if !tool.Valid {
		nulls |= 1
	}
	if !input.Valid {
		nulls |= 2
	}
	return tool.String + "\x00" + string(sum[:]) + string([]byte{nulls})
}

func productivityCountRetriesScan(sqldb *sql.DB, windowStartTs, windowEndTs int64) int {
	rows, err := sqldb.QueryContext(context.Background(),
		`SELECT tool, input, timestamp
		 FROM audit_log
		 WHERE timestamp >= ? AND timestamp < ?
		 ORDER BY timestamp ASC`,
		windowStartTs, windowEndTs)
	if err != nil {
		return 0
	}
	defer rows.Close()
	retries := 0
	last := map[string]int64{}
	for rows.Next() {
		var tool, input sql.NullString
		var ts sql.NullInt64
		if scanErr := rows.Scan(&tool, &input, &ts); scanErr != nil || !ts.Valid {
			continue
		}
		key := productivityRetryKey(tool, input)
		if prev, ok := last[key]; ok && ts.Int64-prev <= productivityRetryWindowSecs {
			retries++
		}
		last[key] = ts.Int64
	}
	return retries
}

func productivityComputeScore(in productivityInputs) float64 {
	if in.TotalDecisions == 0 {
		return 100
	}
	blockedPenalty := in.BlockedRatio * 40
	forcePenalty := in.ForceRate * 30
	retryPenalty := in.RetryRate * 20
	latencyPenalty := math.Min(in.ApprovalLatencyP50Ms/60_000, 1) * 10
	raw := 100 - blockedPenalty - forcePenalty - retryPenalty - latencyPenalty
	clamped := math.Max(0, math.Min(100, raw))
	return math.Round(clamped*10) / 10
}

func productivityScoreForDate(sqldb *sql.DB, date, project, agent string) (*productivityScore, error) {
	today := productivityTodayUTC()
	isToday := date == today

	if !isToday {
		if cached, ok := productivityReadCached(sqldb, date, project, agent); ok {
			return cached, nil
		}
	}

	start, end := productivityDayBoundsUTC(date)
	inputs, err := productivityComputeInputs(sqldb, start, end)
	if err != nil {
		return nil, err
	}
	score := productivityComputeScore(inputs)
	computedAt := time.Now().Unix()

	_, err = sqldb.ExecContext(context.Background(),
		`INSERT INTO `+productivityDailyTable+`
		   (date, project, agent, score, total_decisions, decisions_per_min, retry_rate,
		    force_rate, blocked_ratio, approval_latency_p50_ms, window_start_ts,
		    window_end_ts, computed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(date, project, agent) DO UPDATE SET
		   score = excluded.score,
		   total_decisions = excluded.total_decisions,
		   decisions_per_min = excluded.decisions_per_min,
		   retry_rate = excluded.retry_rate,
		   force_rate = excluded.force_rate,
		   blocked_ratio = excluded.blocked_ratio,
		   approval_latency_p50_ms = excluded.approval_latency_p50_ms,
		   window_start_ts = excluded.window_start_ts,
		   window_end_ts = excluded.window_end_ts,
		   computed_at = excluded.computed_at`,
		date, project, agent, score, inputs.TotalDecisions, inputs.DecisionsPerMin,
		inputs.RetryRate, inputs.ForceRate, inputs.BlockedRatio, inputs.ApprovalLatencyP50Ms,
		inputs.WindowStartTs, inputs.WindowEndTs, computedAt)
	if err != nil {
		return nil, err
	}

	return &productivityScore{
		Score:      score,
		Date:       date,
		Project:    project,
		Agent:      agent,
		Inputs:     inputs,
		ComputedAt: computedAt,
	}, nil
}

func productivityReadCached(sqldb *sql.DB, date, project, agent string) (*productivityScore, bool) {
	var (
		score, decPerMin, retryRate, forceRate, blockedRatio, p50 float64
		totalDecisions                                            int
		windowStart, windowEnd, computedAt                        int64
	)
	err := sqldb.QueryRowContext(context.Background(),
		`SELECT score, total_decisions, decisions_per_min, retry_rate, force_rate,
		        blocked_ratio, approval_latency_p50_ms, window_start_ts, window_end_ts, computed_at
		 FROM `+productivityDailyTable+`
		 WHERE date = ? AND project = ? AND agent = ?`,
		date, project, agent).Scan(&score, &totalDecisions, &decPerMin, &retryRate,
		&forceRate, &blockedRatio, &p50, &windowStart, &windowEnd, &computedAt)
	if err != nil {
		return nil, false
	}
	return &productivityScore{
		Score:   score,
		Date:    date,
		Project: project,
		Agent:   agent,
		Inputs: productivityInputs{
			TotalDecisions:       totalDecisions,
			DecisionsPerMin:      decPerMin,
			RetryRate:            retryRate,
			ForceRate:            forceRate,
			BlockedRatio:         blockedRatio,
			ApprovalLatencyP50Ms: p50,
			WindowStartTs:        windowStart,
			WindowEndTs:          windowEnd,
		},
		ComputedAt: computedAt,
	}, true
}

func productivityTrendScores(sqldb *sql.DB, project, agent string, days int) []productivityScore {
	n := days
	if n < 1 {
		n = 1
	}
	if n > productivityTrendMaxDays {
		n = productivityTrendMaxDays
	}
	today := time.Now().Unix()
	out := make([]productivityScore, 0, n)
	for i := n - 1; i >= 0; i-- {
		date := productivityUTCDateString(today - int64(i)*86_400)
		s, err := productivityScoreForDate(sqldb, date, project, agent)
		if err != nil || s == nil {
			continue
		}
		out = append(out, *s)
	}
	return out
}

func productivityScoreToWire(s productivityScore) map[string]any {
	return map[string]any{
		"score":      s.Score,
		"date":       s.Date,
		"project":    s.Project,
		"agent":      s.Agent,
		"inputs":     s.Inputs,
		"computedAt": s.ComputedAt,
	}
}

func productivityBar(score float64) string {
	filled := int(math.Round((score / 100) * 20))
	if filled < 0 {
		filled = 0
	}
	if filled > 20 {
		filled = 20
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", 20-filled)
}

func productivityFmtPct(n float64) string {
	return fmt.Sprintf("%.1f%%", n*100)
}

func productivityCommas(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func productivityPrintShowPretty(s productivityScore) {
	i := s.Inputs
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "ssg Productivity  —  %s  (UTC)\n", s.Date)
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "  score:   %s  %.1f / 100\n", productivityBar(s.Score), s.Score)
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, "  inputs:")
	fmt.Fprintf(os.Stdout, "    decisions:           %s\n", productivityCommas(i.TotalDecisions))
	fmt.Fprintf(os.Stdout, "    decisions / min:     %.2f\n", i.DecisionsPerMin)
	fmt.Fprintf(os.Stdout, "    blocked ratio:       %s\n", productivityFmtPct(i.BlockedRatio))
	fmt.Fprintf(os.Stdout, "    force rate:          %s\n", productivityFmtPct(i.ForceRate))
	fmt.Fprintf(os.Stdout, "    retry rate:          %s\n", productivityFmtPct(i.RetryRate))
	fmt.Fprintf(os.Stdout, "    approval p50:        %.2fs\n", i.ApprovalLatencyP50Ms/1000)
	fmt.Fprintln(os.Stdout)
}

func productivityPrintTrendPretty(scores []productivityScore) {
	fmt.Fprintln(os.Stdout)
	fmt.Fprintf(os.Stdout, "ssg Productivity  —  trend (%dd, UTC)\n", len(scores))
	fmt.Fprintln(os.Stdout)
	if len(scores) == 0 {
		fmt.Fprintln(os.Stdout, "  (no data)")
		fmt.Fprintln(os.Stdout)
		return
	}
	for _, s := range scores {
		evals := s.Inputs.TotalDecisions
		scoreStr := fmt.Sprintf("%.1f", s.Score)
		fmt.Fprintf(os.Stdout, "  %s   %s  %s   %s evals\n",
			s.Date, productivityBar(s.Score),
			productivityPadStart(scoreStr, 5),
			productivityPadStart(productivityCommas(evals), 6))
	}
	fmt.Fprintln(os.Stdout)
}

func productivityPadStart(s string, width int) string {
	if len([]rune(s)) >= width {
		return s
	}
	return strings.Repeat(" ", width-len([]rune(s))) + s
}

func insightsTildePath(p string) string {
	homes := []string{config.Home(), insightsHome()}
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, home := range homes {
		h := strings.TrimRight(strings.ReplaceAll(home, "\\", "/"), "/")
		if h == "" || len(norm) < len(h) {
			continue
		}
		head, rest := norm[:len(h)], norm[len(h):]
		same := head == h
		if runtime.GOOS == "windows" {
			same = strings.EqualFold(head, h)
		}
		if same && (rest == "" || rest[0] == '/') {
			return insightsFoldEncodedHome("~"+p[len(h):], homes)
		}
	}
	return insightsFoldEncodedHome(p, homes)
}

func insightsFoldEncodedHome(p string, homes []string) string {
	cut := strings.LastIndexAny(p, "/\\")
	head, seg := p[:cut+1], p[cut+1:]
	for _, home := range homes {
		h := strings.TrimRight(strings.ReplaceAll(home, "\\", "/"), "/")
		if h == "" {
			continue
		}
		enc := config.ClaudeProjectSlug(h)
		if len(seg) < len(enc) {
			continue
		}
		lead := seg[:len(enc)]
		same := lead == enc
		if runtime.GOOS == "windows" {
			same = strings.EqualFold(lead, enc)
		}
		if same && (len(seg) == len(enc) || seg[len(enc)] == '-') {
			return head + "~" + seg[len(enc):]
		}
	}
	return p
}
