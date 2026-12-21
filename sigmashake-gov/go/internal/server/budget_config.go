package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type budgetCaps struct {
	SessionUsd   *float64 `json:"sessionUsd"`
	HourlyUsd    *float64 `json:"hourlyUsd"`
	DailyUsd     *float64 `json:"dailyUsd"`
	WeeklyUsd    *float64 `json:"weeklyUsd"`
	MonthlyUsd   *float64 `json:"monthlyUsd"`
	SessionCalls *int64   `json:"sessionCalls"`
	HourlyCalls  *int64   `json:"hourlyCalls"`
	DailyCalls   *int64   `json:"dailyCalls"`
	WeeklyCalls  *int64   `json:"weeklyCalls"`
	MonthlyCalls *int64   `json:"monthlyCalls"`
}

type budgetConfig struct {
	Mode      string                `json:"mode"`
	WarnAtPct float64               `json:"warnAtPct"`
	Global    budgetCaps            `json:"global"`
	PerClient map[string]budgetCaps `json:"perClient"`
	UpdatedAt int64                 `json:"updatedAt"`
}

type budgetSpend struct {
	SessionUsd   float64 `json:"sessionUsd"`
	HourlyUsd    float64 `json:"hourlyUsd"`
	DailyUsd     float64 `json:"dailyUsd"`
	WeeklyUsd    float64 `json:"weeklyUsd"`
	MonthlyUsd   float64 `json:"monthlyUsd"`
	SessionCalls int64   `json:"sessionCalls"`
	HourlyCalls  int64   `json:"hourlyCalls"`
	DailyCalls   int64   `json:"dailyCalls"`
	WeeklyCalls  int64   `json:"weeklyCalls"`
	MonthlyCalls int64   `json:"monthlyCalls"`
}

type budgetScopeSnapshot struct {
	Scope  string      `json:"scope"`
	Client *string     `json:"client"`
	Caps   budgetCaps  `json:"caps"`
	Spend  budgetSpend `json:"spend"`
}

type budgetSnapshot struct {
	Mode        string                `json:"mode"`
	WarnAtPct   float64               `json:"warnAtPct"`
	GeneratedAt int64                 `json:"generatedAt"`
	Global      budgetScopeSnapshot   `json:"global"`
	Clients     []budgetScopeSnapshot `json:"clients"`
}

const (
	budgetDefaultMode      = "off"
	budgetDefaultWarnAtPct = 0.8
	budgetCapCeiling       = 1_000_000_000.0
)

func budgetDefaults() budgetConfig {
	return budgetConfig{
		Mode:      budgetDefaultMode,
		WarnAtPct: budgetDefaultWarnAtPct,
		Global:    budgetCaps{},
		PerClient: map[string]budgetCaps{},
		UpdatedAt: 0,
	}
}

func budgetIsMode(s string) bool {
	switch s {
	case "off", "monitor", "warn", "enforce":
		return true
	}
	return false
}

func budgetCoerceCap(v any) *float64 {
	n, ok := budgetToNumber(v)
	if !ok {
		return nil
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return nil
	}
	if n > budgetCapCeiling {
		n = budgetCapCeiling
	}
	out := n
	return &out
}

func budgetCoerceCount(v any) *int64 {
	n, ok := budgetToNumber(v)
	if !ok {
		return nil
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return nil
	}
	f := math.Floor(n)
	if f > budgetCapCeiling {
		f = budgetCapCeiling
	}
	out := int64(f)
	return &out
}

func budgetToNumber(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		return budgetJSONNumberFloat(t)
	case string:
		return budgetStringFloat(t)
	case bool:
		return budgetBoolFloat(t)
	default:
		return 0, false
	}
}

func budgetJSONNumberFloat(t json.Number) (float64, bool) {
	f, err := t.Float64()
	if err != nil {
		return 0, false
	}
	return f, true
}

func budgetStringFloat(t string) (float64, bool) {
	if t == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func budgetBoolFloat(t bool) (float64, bool) {
	if t {
		return 1, true
	}
	return 0, true
}

func budgetCoerceCaps(raw any) budgetCaps {
	o, _ := raw.(map[string]any)
	if o == nil {
		o = map[string]any{}
	}
	return budgetCaps{
		SessionUsd:   budgetCoerceCap(o["sessionUsd"]),
		HourlyUsd:    budgetCoerceCap(o["hourlyUsd"]),
		DailyUsd:     budgetCoerceCap(o["dailyUsd"]),
		WeeklyUsd:    budgetCoerceCap(o["weeklyUsd"]),
		MonthlyUsd:   budgetCoerceCap(o["monthlyUsd"]),
		SessionCalls: budgetCoerceCount(o["sessionCalls"]),
		HourlyCalls:  budgetCoerceCount(o["hourlyCalls"]),
		DailyCalls:   budgetCoerceCount(o["dailyCalls"]),
		WeeklyCalls:  budgetCoerceCount(o["weeklyCalls"]),
		MonthlyCalls: budgetCoerceCount(o["monthlyCalls"]),
	}
}

func budgetCapsAreEmpty(c budgetCaps) bool {
	return c.SessionUsd == nil && c.HourlyUsd == nil && c.DailyUsd == nil &&
		c.WeeklyUsd == nil && c.MonthlyUsd == nil &&
		c.SessionCalls == nil && c.HourlyCalls == nil && c.DailyCalls == nil &&
		c.WeeklyCalls == nil && c.MonthlyCalls == nil
}

func budgetClientIDValid(key string) bool {
	if len(key) < 1 || len(key) > 64 {
		return false
	}
	for _, ch := range key {
		if !budgetClientIDChar(ch) {
			return false
		}
	}
	return true
}

func budgetClientIDChar(ch rune) bool {
	if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' {
		return true
	}
	return strings.ContainsRune("._:-", ch)
}

func budgetSanitizeConfig(raw any) budgetConfig {
	o, _ := raw.(map[string]any)
	if o == nil {
		o = map[string]any{}
	}

	mode := budgetDefaultMode
	if m, ok := o["mode"].(string); ok && budgetIsMode(m) {
		mode = m
	}

	global := budgetCoerceCaps(o["global"])

	return budgetConfig{
		Mode:      mode,
		WarnAtPct: budgetSanitizeWarnAtPct(o["warnAtPct"]),
		Global:    global,
		PerClient: budgetSanitizePerClient(o["perClient"]),
		UpdatedAt: budgetSanitizeUpdatedAt(o["updatedAt"]),
	}
}

func budgetSanitizeWarnAtPct(v any) float64 {
	if w, ok := budgetToNumber(v); ok &&
		!math.IsNaN(w) && !math.IsInf(w, 0) && w > 0 && w <= 1 {
		return w
	}
	return budgetDefaultWarnAtPct
}

func budgetSanitizePerClient(v any) map[string]budgetCaps {
	perClient := map[string]budgetCaps{}
	if rawPer, ok := v.(map[string]any); ok {
		for key, val := range rawPer {
			if !budgetClientIDValid(key) {
				continue
			}
			caps := budgetCoerceCaps(val)
			if !budgetCapsAreEmpty(caps) {
				perClient[key] = caps
			}
		}
	}
	return perClient
}

func budgetSanitizeUpdatedAt(v any) int64 {
	if u, ok := budgetToNumber(v); ok && !math.IsNaN(u) && !math.IsInf(u, 0) {
		return int64(u)
	}
	return 0
}

func budgetConfigPath() string { return config.Path("budget.json") }

func budgetReadConfig() budgetConfig {
	data, err := os.ReadFile(budgetConfigPath())
	if err != nil {
		return budgetDefaults()
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return budgetDefaults()
	}
	return budgetSanitizeConfig(raw)
}

func budgetWriteConfig(c budgetConfig) error {
	p := budgetConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := p + ".tmp-" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		if werr := os.WriteFile(p, b, 0o644); werr != nil {
			return werr
		}
		_ = os.Remove(tmp)
	}
	return nil
}

const budgetDaySeconds = 86_400

func budgetStartOfDaySec(nowMs int64) int64 {
	t := time.UnixMilli(nowMs)
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	return d.Unix()
}

func budgetStartOfMonthSec(nowMs int64) int64 {
	t := time.UnixMilli(nowMs)
	d := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	return d.Unix()
}

func budgetWindowStartSec(window string, nowMs int64) int64 {
	switch window {
	case "hourly":
		return nowMs/1000 - 3600
	case "daily":
		return budgetStartOfDaySec(nowMs)
	case "weekly":
		return nowMs/1000 - 7*budgetDaySeconds
	case "monthly":
		return budgetStartOfMonthSec(nowMs)
	default:
		return 0
	}
}

func budgetUsdSince(sqlDB *sql.DB, sinceTs int64, client string) float64 {
	var usd float64
	if client != "" {
		row := sqlDB.QueryRowContext(context.Background(),
			`SELECT COALESCE(SUM(usd), 0) FROM cost_ledger WHERE ts >= ? AND client = ?`, sinceTs, client)
		_ = row.Scan(&usd)
		return usd
	}
	row := sqlDB.QueryRowContext(context.Background(),
		`SELECT COALESCE(SUM(usd), 0) FROM cost_ledger WHERE ts >= ?`, sinceTs)
	_ = row.Scan(&usd)
	return usd
}

func budgetCountSince(sqlDB *sql.DB, sinceTs int64, client string) int64 {
	var cnt int64
	if client != "" {
		row := sqlDB.QueryRowContext(context.Background(),
			`SELECT COUNT(*) FROM cost_ledger WHERE ts >= ? AND client = ?`, sinceTs, client)
		_ = row.Scan(&cnt)
		return cnt
	}
	row := sqlDB.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM cost_ledger WHERE ts >= ?`, sinceTs)
	_ = row.Scan(&cnt)
	return cnt
}

func budgetClientsSince(sqlDB *sql.DB, sinceTs int64) []string {
	rows, err := sqlDB.QueryContext(context.Background(),
		`SELECT DISTINCT COALESCE(client, '(unknown)') as client FROM cost_ledger WHERE ts >= ? ORDER BY client`, sinceTs)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return out
		}
		out = append(out, c)
	}
	return out
}

func budgetComputeScopeSpend(sqlDB *sql.DB, client string, nowMs int64) budgetSpend {
	return budgetSpend{
		SessionUsd:   0,
		HourlyUsd:    budgetUsdSince(sqlDB, budgetWindowStartSec("hourly", nowMs), client),
		DailyUsd:     budgetUsdSince(sqlDB, budgetWindowStartSec("daily", nowMs), client),
		WeeklyUsd:    budgetUsdSince(sqlDB, budgetWindowStartSec("weekly", nowMs), client),
		MonthlyUsd:   budgetUsdSince(sqlDB, budgetWindowStartSec("monthly", nowMs), client),
		SessionCalls: 0,
		HourlyCalls:  budgetCountSince(sqlDB, budgetWindowStartSec("hourly", nowMs), client),
		DailyCalls:   budgetCountSince(sqlDB, budgetWindowStartSec("daily", nowMs), client),
		WeeklyCalls:  budgetCountSince(sqlDB, budgetWindowStartSec("weekly", nowMs), client),
		MonthlyCalls: budgetCountSince(sqlDB, budgetWindowStartSec("monthly", nowMs), client),
	}
}

func budgetComputeSnapshot(sqlDB *sql.DB, cfg budgetConfig, nowMs int64, clientList []string) budgetSnapshot {
	global := budgetScopeSnapshot{
		Scope:  "global",
		Client: nil,
		Caps:   cfg.Global,
		Spend:  budgetComputeScopeSpend(sqlDB, "", nowMs),
	}

	seen := map[string]bool{}
	var order []string
	for _, c := range budgetSortedKeys(cfg.PerClient) {
		if !seen[c] {
			seen[c] = true
			order = append(order, c)
		}
	}
	for _, c := range clientList {
		if c != "" && c != "(unknown)" && !seen[c] {
			seen[c] = true
			order = append(order, c)
		}
	}

	clients := make([]budgetScopeSnapshot, 0, len(order))
	for _, client := range order {
		caps, ok := cfg.PerClient[client]
		if !ok {
			caps = budgetCaps{}
		}
		cl := client
		clients = append(clients, budgetScopeSnapshot{
			Scope:  "client",
			Client: &cl,
			Caps:   caps,
			Spend:  budgetComputeScopeSpend(sqlDB, client, nowMs),
		})
	}

	return budgetSnapshot{
		Mode:        cfg.Mode,
		WarnAtPct:   cfg.WarnAtPct,
		GeneratedAt: nowMs,
		Global:      global,
		Clients:     clients,
	}
}

func budgetSortedKeys(m map[string]budgetCaps) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	return keys
}

func budgetEnsureLedger(database *db.DB) {
	if database == nil {
		return
	}
	_ = database.EnsureCostLedger(context.Background())
}
