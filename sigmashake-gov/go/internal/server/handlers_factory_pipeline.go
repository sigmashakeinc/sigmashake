package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/pathx"
)

var factoryPipelineStageOrder = []string{
	"prompt", "skills-agents", "code",
	"typecheck", "lint",
	"compile", "build", "power-gate", "coverage", "package",
	"deploy", "cdn", "package-managers", "app-stores", "microsoft-store",
	"smoke-tests", "framework-parity", "verify", "health-debt",
}

var factoryPipelineLabels = map[string]string{
	"prompt":           "Prompt",
	"skills-agents":    "Skills & Agents",
	"code":             "Code",
	"typecheck":        "Typecheck",
	"lint":             "Lint",
	"compile":          "Compile",
	"build":            "Build",
	"power-gate":       "Power Gate",
	"coverage":         "Coverage",
	"package":          "Package",
	"deploy":           "Deploy",
	"cdn":              "Cloudflare / CDN",
	"package-managers": "npm",
	"app-stores":       "Apple Store",
	"microsoft-store":  "Microsoft Store",
	"smoke-tests":      "Test",
	"framework-parity": "Framework Parity",
	"verify":           "Verify",
	"health-debt":      "Health & Debt",
}

var factoryPipelinePhases = map[string]string{
	"typecheck":  "verify",
	"lint":       "verify",
	"coverage":   "verify",
	"power-gate": "verify",
	"package":    "package",
	"verify":     "operate",

	"framework-parity": "verify",
}

var factoryPipelineSweepTimeout = 2500 * time.Millisecond

var factoryMarkerNow = time.Now

type factoryPipelineStage struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Status    string `json:"status"`
	Detail    string `json:"detail,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
	Guidance  string `json:"guidance,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
	Phase     string `json:"phase,omitempty"`
}

func (r *Router) registerFactoryPipeline() {
	r.mux.HandleFunc("GET /api/json/factory/pipeline", r.handleFactoryPipeline)
}

var factoryPipelineCoalescers sync.Map

func (r *Router) factoryPipelineCoalescer() *factoryChecksCoalescer {
	v, _ := factoryPipelineCoalescers.LoadOrStore(r, &factoryChecksCoalescer{})
	return v.(*factoryChecksCoalescer)
}

func (r *Router) handleFactoryPipeline(w http.ResponseWriter, req *http.Request) {
	result := r.factoryPipelineCoalescer().do(r.computeFactoryPipeline)
	writeJSON(w, http.StatusOK, result)
}

var factoryStageRunner = factoryRunPipelineStage

func (r *Router) computeFactoryPipeline() map[string]any {
	projectDir, err := factoryLayoutRoot()
	if err != nil || projectDir == "" {
		if cwd, cwdErr := os.Getwd(); cwdErr == nil {
			projectDir = cwd
		}
	}

	audit := factoryDBAuditSource{db: r.db}

	type stageResult struct {
		i  int
		st factoryPipelineStage
	}
	results := make(chan stageResult, len(factoryPipelineStageOrder))
	for i, key := range factoryPipelineStageOrder {
		i, key := i, key
		go func() {
			results <- stageResult{i, factoryStageRunner(r, key, projectDir, audit)}
		}()
	}
	stages := make([]factoryPipelineStage, len(factoryPipelineStageOrder))
	cutoff := time.NewTimer(factoryPipelineSweepTimeout)
	defer cutoff.Stop()
collect:
	for range factoryPipelineStageOrder {
		select {
		case res := <-results:
			stages[res.i] = res.st
		case <-cutoff.C:
			break collect
		}
	}
	stages = factoryFillTimedOutStages(stages)

	return map[string]any{
		"ok":         true,
		"fetchedAt":  time.Now().UnixMilli(),
		"projectDir": projectDir,
		"stages":     stages,
	}
}

func factoryFillTimedOutStages(stages []factoryPipelineStage) []factoryPipelineStage {
	for i, key := range factoryPipelineStageOrder {
		if i < len(stages) && stages[i].Key == "" {
			stages[i] = factoryPipelineStage{
				Key: key, Label: factoryPipelineLabels[key],
				Status: factoryStageDetected, Detail: "sweep_timeout",
			}
		}
	}
	return stages
}

func factoryRunPipelineStage(r *Router, key, projectDir string, audit factoryAuditEvidence) (out factoryPipelineStage) {
	start := time.Now()
	defer func() {
		if rec := recover(); rec != nil {
			out = factoryPipelineStage{Status: "not-detected", Detail: fmt.Sprintf("panic: %v", rec)}
		}
		out.Key = key
		out.Label = factoryPipelineLabels[key]
		out.Phase = factoryPipelinePhases[key]
		out.LatencyMs = time.Since(start).Milliseconds()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), factoryPipelineSweepTimeout)
	defer cancel()

	run, ok := factoryStageRunners[key]
	if !ok {
		return factoryPipelineStage{Status: "not-detected", Detail: "unknown_stage"}
	}
	return run(factoryStageEnv{ctx: ctx, r: r, dir: projectDir, audit: audit})
}

type factoryStageEnv struct {
	ctx   context.Context
	r     *Router
	dir   string
	audit factoryAuditEvidence
}

var factoryStageRunners = factoryBuildStageRunners()

var factoryOwnerStageKeys = []string{
	"code", "typecheck", "lint", "compile", "build", "power-gate", "coverage",
	"package", "deploy", "cdn", "package-managers", "app-stores",
	"microsoft-store", "smoke-tests", "framework-parity", "verify", "health-debt",
}

func factoryBuildStageRunners() map[string]func(factoryStageEnv) factoryPipelineStage {
	runners := map[string]func(factoryStageEnv) factoryPipelineStage{
		"prompt": func(e factoryStageEnv) factoryPipelineStage { return factoryRunPromptStage(e.ctx, e.audit) },
		"skills-agents": func(e factoryStageEnv) factoryPipelineStage {
			return factoryRunSkillsAgentsStage(e.ctx, e.dir, e.audit)
		},
	}
	for _, key := range factoryOwnerStageKeys {
		runners[key] = func(factoryStageEnv) factoryPipelineStage { return factoryNotInBuildStage() }
	}
	factoryAddOwnerStageRunners(runners)
	return runners
}

const factoryNotInBuildDetail = "not in this build"

func factoryNotInBuildStage() factoryPipelineStage {
	return factoryPipelineStage{Status: factoryStageNotDetected, Detail: factoryNotInBuildDetail}
}

func factoryNotInBuildRow(id string) factoryServiceStatus {
	return factoryServiceStatus{ID: id, Status: factoryCheckUnknown, Detail: factoryNotInBuildDetail}
}

type factoryAuditEvidence interface {
	Counts(ctx context.Context, sinceSec int64) (sessions int64, toolCalls int64, err error)
	AllowedToolCounts(ctx context.Context, sinceSec int64) (map[string]int64, error)
}

type factoryDBAuditSource struct{ db *db.DB }

const factoryAllowedToolsCap = 1000

func (s factoryDBAuditSource) AllowedToolCounts(ctx context.Context, sinceSec int64) (map[string]int64, error) {
	if s.db == nil || s.db.SQLDB() == nil {
		return nil, errors.New("db_unavailable")
	}
	rows, err := s.db.SQLDB().QueryContext(ctx,
		"SELECT tool, COUNT(*) FROM audit_log WHERE timestamp >= ? AND decision = 'allow' AND tool != '__session' GROUP BY tool LIMIT ?",
		sinceSec, factoryAllowedToolsCap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var tool string
		var n int64
		if rows.Scan(&tool, &n) == nil {
			out[tool] = n
		}
	}
	return out, rows.Err()
}

func (s factoryDBAuditSource) Counts(ctx context.Context, sinceSec int64) (int64, int64, error) {
	if s.db == nil || s.db.SQLDB() == nil {
		return 0, 0, errors.New("db_unavailable")
	}
	var toolCalls int64
	if err := s.db.SQLDB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM audit_log WHERE timestamp >= ? AND tool != '__session'", sinceSec,
	).Scan(&toolCalls); err != nil {
		return 0, 0, err
	}
	var sessions int64
	_ = s.db.SQLDB().QueryRowContext(ctx,
		"SELECT COUNT(DISTINCT session_id) FROM audit_log WHERE timestamp >= ? AND session_id IS NOT NULL AND session_id != ''", sinceSec,
	).Scan(&sessions)
	return sessions, toolCalls, nil
}

func factoryPipelinePathSafe(root, p string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absP, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absP)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	realRoot, err := pathx.ResolveExistingPrefix(absRoot)
	if err != nil {
		return false
	}
	realP, err := pathx.ResolveExistingPrefix(absP)
	if err != nil {
		return false
	}
	return realP == realRoot || strings.HasPrefix(realP, realRoot+string(os.PathSeparator))
}

func factoryPipelineDirExists(root, rel string) bool {
	p := filepath.Join(root, rel)
	if !factoryPipelinePathSafe(root, p) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

const factoryPipelineDetailCap = 240

func factoryPipelineBoundedDetail(prefix string, items []string) string {
	if len(items) == 0 {
		return prefix
	}
	const head = 3
	shown := items
	extra := 0
	if len(shown) > head {
		extra = len(shown) - head
		shown = shown[:head]
	}
	var detail string
	if extra > 0 {
		detail = fmt.Sprintf("%s=%d %s (+%d more)", prefix, len(items), strings.Join(shown, ","), extra)
	} else {
		detail = fmt.Sprintf("%s=%d %s", prefix, len(items), strings.Join(shown, ","))
	}
	if len(detail) <= factoryPipelineDetailCap {
		return detail
	}
	if factoryPipelineDetailCap <= 3 {
		return factoryRuneSafePrefix(detail, factoryPipelineDetailCap)
	}
	return factoryRuneSafePrefix(detail, factoryPipelineDetailCap-3) + "..."
}

func factoryRuneSafePrefix(s string, n int) string {
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

var factoryAgentsSkillsDirs = []string{".claude/agents", ".claude/skills", ".agents"}

const (
	factoryActivityWindow    = 7 * 24 * time.Hour
	factoryPromptGreen       = 5
	factoryAuditEvidencePath = "/api/state/activity"
	factoryTTLWaitSlack      = 250 * time.Millisecond
)

func factoryRunPromptStage(ctx context.Context, audit factoryAuditEvidence) factoryPipelineStage {
	ctx, cancel := context.WithTimeout(ctx, factoryProbeTimeout)
	defer cancel()
	now := factoryMarkerNow()
	sessions, week, err := audit.Counts(ctx, now.Add(-factoryActivityWindow).Unix())
	if err != nil {
		return factoryPipelineStage{
			Status: factoryStageFail, Detail: "unavailable: audit db error", Evidence: factoryAuditEvidencePath,
			Guidance: "Run ssg with the daemon active so tool calls are recorded.",
		}
	}
	if week == 0 {
		return factoryPipelineStage{
			Status: factoryStageNotDetected, Detail: "no tool calls recorded in the last 7 days",
			Guidance: "Use an AI client with ssg governance active.",
		}
	}
	day := ""
	if _, calls, derr := audit.Counts(ctx, now.Add(-24*time.Hour).Unix()); derr == nil {
		day = fmt.Sprintf(" (%d in 24 h)", calls)
	}
	status := factoryStageHealthy
	if week < factoryPromptGreen {
		status = factoryStageDegraded
	}
	return factoryPipelineStage{
		Status:   status,
		Detail:   fmt.Sprintf("tool calls %d in 7 d%s; sessions %d", week, day, sessions),
		Evidence: factoryAuditEvidencePath,
	}
}

func factoryRunSkillsAgentsStage(ctx context.Context, root string, audit factoryAuditEvidence) factoryPipelineStage {
	ctx, cancel := context.WithTimeout(ctx, factoryProbeTimeout)
	defer cancel()
	var dirs []string
	for _, d := range factoryAgentsSkillsDirs {
		if factoryPipelineDirExists(root, d) {
			dirs = append(dirs, d)
		}
	}
	evidence := ""
	if len(dirs) > 0 {
		evidence = dirs[0]
	}
	counts, err := audit.AllowedToolCounts(ctx, factoryMarkerNow().Add(-factoryActivityWindow).Unix())
	if err != nil {
		return factoryPipelineStage{
			Status: factoryStageFail, Detail: "unavailable: audit db error", Evidence: evidence,
			Guidance: "Run ssg with the daemon active so tool calls are recorded.",
		}
	}
	var names []string
	var calls int64
	for tool, n := range counts {
		if goengine.ClassifyCapability(tool) == goengine.CapAgent {
			names = append(names, factorySafeToken(tool))
			calls += n
		}
	}
	slices.Sort(names)
	skill := ""
	if n := counts["Skill"]; n > 0 {
		skill = fmt.Sprintf("Skill calls %d (not agent calls)", n)
	}
	switch {
	case calls > 0:
		return factoryPipelineStage{
			Status: factoryStageHealthy, Evidence: evidence,
			Detail: factoryJoinDetail(fmt.Sprintf("allowed agent calls %d in 7 d", calls),
				factorySlugPart("tools", names), skill),
		}
	case len(dirs) > 0:
		return factoryPipelineStage{
			Status: factoryStageDetected, Evidence: evidence,
			Detail: factoryJoinDetail("no allowed agent call in 7 d", factorySlugPart("dirs", dirs), skill),
		}
	}
	return factoryPipelineStage{
		Status: factoryStageNotDetected, Detail: factoryJoinDetail("no agents/skills directories and no allowed agent call", skill),
		Guidance: "Add .claude/agents or .claude/skills.",
	}
}

var factorySafeTokenRE = lazyRe(`^[A-Za-z0-9_.-]{1,64}$`)

func factorySafeToken(s string) string {
	if factorySafeTokenRE().MatchString(s) {
		return s
	}
	return "?"
}

func factoryStageFromTTL(res factoryTTLResult[factoryPipelineStage]) factoryPipelineStage {
	if res.Source == factorySourceNone {
		if errors.Is(res.Err, errFactoryPending) {
			return factoryPipelineStage{Status: factoryStageDetected, Detail: "probe pending"}
		}
		return factoryPipelineStage{Status: factoryStageFail, Detail: "unavailable: " + fmt.Sprint(res.Err)}
	}
	st := res.Value
	if res.Source == factorySourceStale {
		if res.Capped && st.Status == factoryStageHealthy {
			st.Status = factoryStageDegraded
		}
		st.Detail = factoryJoinDetail(st.Detail, res.Note)
	}
	return st
}
