package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/spf13/cobra"
)

func newUsageCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show eval usage and storage",
		Long: "Show a snapshot of resource consumption: today's evals + per-tool\n" +
			"breakdown, this-session stats, all-time totals, DB storage size, and\n" +
			"the plan label (Free, open source, no eval limit).",
		RunE: func(_ *cobra.Command, _ []string) error {
			return usageRun(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type usageSessionStats struct {
	Evals   int64 `json:"evals"`
	Allowed int64 `json:"allowed"`
	Blocked int64 `json:"blocked"`
	Forced  int64 `json:"forced"`
	Asked   int64 `json:"asked"`
	AvgNs   int64 `json:"avg_ns"`
}

func usageGetSessionStats(database *db.DB, since int64) usageSessionStats {
	var s usageSessionStats
	row := database.SQLDB().QueryRowContext(context.Background(), `
		SELECT COUNT(*) as evals,
		  COALESCE(SUM(CASE WHEN decision IN ('allow','log','shadow') THEN 1 ELSE 0 END), 0) as allowed,
		  COALESCE(SUM(CASE WHEN decision='block' THEN 1 ELSE 0 END), 0) as blocked,
		  COALESCE(SUM(CASE WHEN decision='force' THEN 1 ELSE 0 END), 0) as forced,
		  COALESCE(SUM(CASE WHEN decision='ask' THEN 1 ELSE 0 END), 0) as asked,
		  COALESCE(CAST(AVG(COALESCE(duration_ns, duration_ms * 1000000)) AS INTEGER), 0) as avg_ns
		FROM audit_log WHERE timestamp >= ? AND source = 'daemon'`, since)
	if err := row.Scan(&s.Evals, &s.Allowed, &s.Blocked, &s.Forced, &s.Asked, &s.AvgNs); err != nil {
		return usageSessionStats{}
	}
	return s
}

func usageGetAuditStats(database *db.DB) map[string]int64 {
	stats := map[string]int64{
		"block": 0, "allow": 0, "ask": 0, "log": 0, "shadow": 0, "force": 0,
	}
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT decision, COUNT(*) as count FROM audit_log GROUP BY decision`)
	if err != nil {
		return stats
	}
	defer rows.Close()
	for rows.Next() {
		var decision string
		var count int64
		if rows.Scan(&decision, &count) == nil {
			stats[decision] = count
		}
	}
	return stats
}

func usageCountRows(database *db.DB, since int64) int64 {
	var n int64
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) as cnt FROM audit_log WHERE timestamp >= ?`, since)
	if row.Scan(&n) != nil {
		return 0
	}
	return n
}

func usageTotalRows(database *db.DB) int64 {
	var n int64
	row := database.SQLDB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) as cnt FROM audit_log`)
	if row.Scan(&n) != nil {
		return 0
	}
	return n
}

type usageToolRow struct {
	Tool string
	Cnt  int64
}

func usageToolBreakdown(database *db.DB, since int64) []usageToolRow {
	rows, err := database.SQLDB().QueryContext(context.Background(), `
		SELECT tool, COUNT(*) as cnt FROM audit_log
		WHERE timestamp >= ? GROUP BY tool ORDER BY cnt DESC LIMIT 10`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []usageToolRow
	for rows.Next() {
		var r usageToolRow
		if rows.Scan(&r.Tool, &r.Cnt) == nil {
			out = append(out, r)
		}
	}
	return out
}

func usageDBFileSize() int64 {
	fi, err := os.Stat(config.DBPath())
	if err != nil {
		return 0
	}
	return fi.Size()
}

func usageFormatBytes(n int64) string {
	if n == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	decimals := 1
	if i == 0 {
		decimals = 0
	}
	return strconv.FormatFloat(v, 'f', decimals, 64) + " " + units[i]
}

func usageSessionStart() int64 {
	if v := os.Getenv("SSG_SESSION_START"); v != "" {
		if ts, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && ts > 0 {
			return ts
		}
	}
	if data, err := os.ReadFile(config.Path("session-start")); err == nil {
		if ts, perr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); perr == nil && ts > 0 {
			return ts
		}
	}
	return 0
}

func usageStartOfToday() int64 {
	return evalStartOfTodayEpoch()
}

func usageCommaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func usageRun(jsonOut bool) error {
	dbPath := config.DBPath()
	database, err := db.Open(dbPath)
	if err != nil {
		if jsonOut {
			b, _ := json.Marshal(map[string]string{"error": fmt.Sprintf("Database unavailable: %v", err)})
			fmt.Println(string(b))
		} else {
			fmt.Fprintf(os.Stderr, "[ssg] Database unavailable: %v\n", err)
			fmt.Println(`Run "ssg init" to initialize SigmaShake.`)
		}
		return nil
	}
	defer database.Close()

	rep := usageCollect(database)

	if jsonOut {
		b, _ := json.Marshal(usageJSONPayload(rep))
		fmt.Println(string(b))
		return nil
	}

	usagePrintPretty(rep)
	return nil
}

type usageReport struct {
	evalsToday    int64
	total         int64
	sessionStats  usageSessionStats
	auditStats    map[string]int64
	fileSizeBytes int64
	toolBreakdown []usageToolRow
}

func usageCollect(database *db.DB) usageReport {
	var rep usageReport
	todayStart := usageStartOfToday()
	sessionStart := usageSessionStart()

	rep.evalsToday = usageCountRows(database, todayStart)
	rep.total = usageTotalRows(database)
	rep.sessionStats = usageGetSessionStats(database, sessionStart)
	rep.auditStats = usageGetAuditStats(database)
	rep.fileSizeBytes = usageDBFileSize()
	rep.toolBreakdown = usageToolBreakdown(database, todayStart)
	return rep
}

func usageJSONPayload(rep usageReport) map[string]any {
	byTool := map[string]int64{}
	for _, r := range rep.toolBreakdown {
		byTool[r.Tool] = r.Cnt
	}
	byDecision := map[string]int64{}
	for k, v := range rep.auditStats {
		byDecision[k] = v
	}
	return map[string]any{
		"today": map[string]any{
			"evals":   rep.evalsToday,
			"by_tool": byTool,
		},
		"session": map[string]any{
			"evals":   rep.sessionStats.Evals,
			"allowed": rep.sessionStats.Allowed,
			"blocked": rep.sessionStats.Blocked,
			"forced":  rep.sessionStats.Forced,
			"asked":   rep.sessionStats.Asked,
			"avg_ns":  rep.sessionStats.AvgNs,
		},
		"all_time": map[string]any{
			"total_evals": rep.total,
			"by_decision": byDecision,
		},
		"storage": map[string]any{
			"db_bytes":   rep.fileSizeBytes,
			"db_human":   usageFormatBytes(rep.fileSizeBytes),
			"audit_rows": rep.total,
		},
	}
}

func usagePrintPretty(rep usageReport) {
	fmt.Print("\nssg Usage\n\n")

	fmt.Println("  Today")
	fmt.Printf("    Evals:      %d\n", rep.evalsToday)
	if len(rep.toolBreakdown) > 0 {
		n := len(rep.toolBreakdown)
		if n > 5 {
			n = 5
		}
		parts := make([]string, 0, n)
		for _, r := range rep.toolBreakdown[:n] {
			parts = append(parts, fmt.Sprintf("%s(%d)", r.Tool, r.Cnt))
		}
		fmt.Printf("    By tool:    %s\n", strings.Join(parts, ", "))
	}

	fmt.Println()
	fmt.Println("  Session")
	fmt.Printf("    Evals:      %d  (%d allowed, %d blocked, %d forced)\n",
		rep.sessionStats.Evals, rep.sessionStats.Allowed, rep.sessionStats.Blocked, rep.sessionStats.Forced)
	if rep.sessionStats.AvgNs > 0 {
		fmt.Printf("    Avg eval:   %.2fms\n", float64(rep.sessionStats.AvgNs)/1_000_000)
	}

	fmt.Println()
	fmt.Println("  Storage")
	fmt.Printf("    DB size:    %s\n", usageFormatBytes(rep.fileSizeBytes))
	fmt.Printf("    Audit rows: %s\n", usageCommaInt(rep.total))
}
