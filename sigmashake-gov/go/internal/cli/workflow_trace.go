package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

func newWorkflowTraceCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "trace <run-id>",
		Short: "Render one line per gate for a run, in execution order, plus a summary",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return wfRunTrace(args[0], jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type wfTraceLine struct {
	Index      int    `json:"index"`
	GateID     string `json:"gate_id"`
	Kind       string `json:"kind"`
	Decision   string `json:"decision"`
	DurationMs int64  `json:"duration_ms"`
	Memo       bool   `json:"memo,omitempty"`
	Approx     bool   `json:"approx_duration,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Error      string `json:"error,omitempty"`
}

type wfTraceSummary struct {
	TotalWallMs int64  `json:"total_wall_ms"`
	MemoHits    int    `json:"memo_hits"`
	Blocked     int    `json:"blocked"`
	Deferred    int    `json:"deferred"`
	Status      string `json:"status"`
}

func wfRunTrace(runID string, jsonOut bool) error {
	ctx := context.Background()
	database, err := db.Open(config.DBPath())
	if err != nil {
		msg := fmt.Sprintf("Database unavailable: %s", err)
		if jsonOut {
			wfPrintJSON(map[string]any{"error": msg})
		} else {
			wfLogErr(msg)
		}
		osExit(1)
		return nil
	}
	defer database.Close()

	if err := database.EnsureWorkflow(ctx); err != nil {
		msg := fmt.Sprintf("Database unavailable: %s", err)
		if jsonOut {
			wfPrintJSON(map[string]any{"error": msg})
		} else {
			wfLogErr(msg)
		}
		osExit(1)
		return nil
	}

	rec, err := wfGetRun(ctx, database.SQLDB(), runID)
	if err != nil || rec == nil {
		msg := fmt.Sprintf("run '%s' not found", runID)
		if jsonOut {
			wfPrintJSON(map[string]any{"error": msg})
		} else {
			wfLogErr(msg)
		}
		osExit(1)
		return nil
	}

	lines, summary := wfBuildTrace(rec)

	if jsonOut {
		wfPrintJSON(map[string]any{"run_id": rec.id, "gates": lines, "summary": summary})
		return nil
	}
	wfPrintTracePretty(rec, lines, summary)
	return nil
}

func wfBuildTrace(rec *wfRunRecord) ([]wfTraceLine, wfTraceSummary) {
	byID := map[string]wfGate{}
	if wf := wfLoadWorkflow(rec.workflowName, true); wf != nil {
		for _, g := range wf.gates {
			byID[g.id] = g
		}
	}

	lines := make([]wfTraceLine, 0, len(rec.gates))
	var totals wfTraceTotals
	for i, g := range rec.gates {
		decision := g.decision
		memo := strings.HasPrefix(g.stdoutTail, wfMemoHitMarker)
		if memo && decision == "pass" {
			decision = "pass(memo)"
		}
		totals.countDecision(g.decision, memo)
		dur, durationMs, approx := wfBuildTraceDuration(g)
		line := wfTraceLine{
			Index:      i + 1,
			GateID:     g.gateID,
			Kind:       wfBuildTraceKind(byID[g.gateID]),
			Decision:   decision,
			DurationMs: durationMs,
			Memo:       memo,
			Approx:     approx,
			Error:      wfBuildTraceErrSnippet(g),
		}
		if g.exitCode != nil {
			ec := *g.exitCode
			line.ExitCode = &ec
		}
		lines = append(lines, line)
		totals.addSpan(g.startedAt, g.finishedAt, dur)
	}
	return lines, totals.summary(rec.status)
}

type wfTraceTotals struct {
	totalWall, firstStart, lastEnd int64
	memoHits, blocked, deferred    int
}

func (t *wfTraceTotals) countDecision(raw string, memo bool) {
	switch {
	case memo && raw == "pass":
		t.memoHits++
	case raw == "blocked":
		t.blocked++
	case raw == "deferred":
		t.deferred++
	}
}

func (t *wfTraceTotals) addSpan(startedAt, finishedAt, dur int64) {
	t.totalWall += dur
	if t.firstStart == 0 || startedAt < t.firstStart {
		t.firstStart = startedAt
	}
	if finishedAt > t.lastEnd {
		t.lastEnd = finishedAt
	}
}

func (t *wfTraceTotals) summary(status string) wfTraceSummary {
	wall := t.lastEnd - t.firstStart
	if wall < 0 {
		wall = t.totalWall
	}
	return wfTraceSummary{
		TotalWallMs: wall * 1000,
		MemoHits:    t.memoHits,
		Blocked:     t.blocked,
		Deferred:    t.deferred,
		Status:      status,
	}
}

func wfBuildTraceKind(gate wfGate) string {
	switch {
	case gate.mustPassGoverned != "":
		return "governed"
	case gate.mustPassEval != "":
		return "eval"
	case gate.runOn != "" && gate.runOn != "linux":
		return "remote:" + gate.runOn
	}
	return "shell"
}

func wfBuildTraceErrSnippet(g wfGateRunRecord) string {
	switch g.decision {
	case "fail", "timeout", "blocked", "denied", "deferred":
	default:
		return ""
	}
	if s := wfTraceFirst120(g.stderrTail); s != "" {
		return s
	}
	return wfTraceFirst120(g.stdoutTail)
}

func wfBuildTraceDuration(g wfGateRunRecord) (dur, durationMs int64, approx bool) {
	dur = g.finishedAt - g.startedAt
	if dur < 0 {
		dur = 0
	}
	if g.durationMsValid {
		return dur, g.durationMs, false
	}
	return dur, dur * 1000, true
}

func wfTraceFirst120(s string) string {
	r := []rune(s)
	if len(r) <= 120 {
		return s
	}
	return string(r[:120])
}

func wfFormatTraceDuration(l wfTraceLine) string {
	switch {
	case l.Memo:
		return "0ms (memo)"
	case l.Approx:
		return fmt.Sprintf("~%ds", l.DurationMs/1000)
	default:
		return fmt.Sprintf("%dms", l.DurationMs)
	}
}

func wfPrintTracePretty(rec *wfRunRecord, lines []wfTraceLine, summary wfTraceSummary) {
	fmt.Printf("Trace for run %s (%s, status=%s)\n", rec.id, rec.workflowName, rec.status)
	for _, l := range lines {
		ec := "-"
		if l.ExitCode != nil {
			ec = fmt.Sprintf("%d", *l.ExitCode)
		}
		errPart := ""
		if l.Error != "" {
			errPart = "  err=" + l.Error
		}
		fmt.Printf("  %d. %-20s kind=%-10s decision=%-12s dur=%s exit=%s%s\n",
			l.Index, l.GateID, l.Kind, l.Decision, wfFormatTraceDuration(l), ec, errPart)
	}
	fmt.Printf("Summary: wall=%dms memo_hits=%d blocked=%d deferred=%d status=%s\n",
		summary.TotalWallMs, summary.MemoHits, summary.Blocked, summary.Deferred, summary.Status)
}
