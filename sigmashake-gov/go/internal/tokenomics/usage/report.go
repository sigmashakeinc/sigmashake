package usage

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	recOpusOverTargetPoints = 5.0
	recMinPricedCostUSD     = 1.0
	recSubagentOpusMinUSD   = 1.0
	recPeakContextTokens    = 300_000
	recLowCacheReadRatio    = 0.6
	recMinPromptTokens      = 1_000_000
	recHaiku4Days           = 7
	recUnpricedShare        = 0.2
	topSessionLimit         = 20
)

type Window struct {
	Days  int    `json:"days"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type ModelRow struct {
	Model    string `json:"model"`
	Family   string `json:"family"`
	Priced   bool   `json:"priced"`
	Verified bool   `json:"verified"`
	Sum
}

type HarnessRow struct {
	Harness string `json:"harness"`
	Sum
}

type RoleRow struct {
	Role string `json:"role"`
	Sum
}

type DayRow struct {
	Day string `json:"day"`
	Sum
}

type SessionRow struct {
	SessionID   string   `json:"sessionId"`
	Harness     string   `json:"harness"`
	Project     string   `json:"project"`
	FirstAt     int64    `json:"firstAt"`
	LastAt      int64    `json:"lastAt"`
	Models      []string `json:"models"`
	PeakContext int64    `json:"peakContext"`
	Sum
}

type Shares struct {
	Opus   float64 `json:"opus"`
	Sonnet float64 `json:"sonnet"`
	Haiku  float64 `json:"haiku"`
	Other  float64 `json:"other"`
}

type Routing struct {
	Shares Shares `json:"shares"`
	Target Target `json:"target"`
}

type Recommendation struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

type PricingInfo struct {
	AsOf      string `json:"asOf"`
	SourceURL string `json:"sourceURL"`
}

type Report struct {
	Window          Window           `json:"window"`
	Index           Progress         `json:"index"`
	Totals          Sum              `json:"totals"`
	ByModel         []ModelRow       `json:"byModel"`
	ByHarness       []HarnessRow     `json:"byHarness"`
	ByRole          []RoleRow        `json:"byRole"`
	ByDay           []DayRow         `json:"byDay"`
	TopSessions     []SessionRow     `json:"topSessions"`
	Routing         Routing          `json:"routing"`
	Recommendations []Recommendation `json:"recommendations"`
	Pricing         PricingInfo      `json:"pricing"`
}

func round(v float64, places int) float64 {
	p := math.Pow10(places)
	return math.Round(v*p) / p
}

func roundSum(s Sum) Sum {
	s.CostUSD = round(s.CostUSD, 6)
	return s
}

func byCost(a, b Sum) (less, decided bool) {
	if a.CostUSD != b.CostUSD {
		return a.CostUSD > b.CostUSD, true
	}
	if a.Total != b.Total {
		return a.Total > b.Total, true
	}
	return false, false
}

func (ix *Index) report(now time.Time, days int, target Target) Report {
	now = now.UTC()
	start := now.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	end := now.Format("2006-01-02")
	haikuFrom := now.AddDate(0, 0, -(recHaiku4Days - 1)).Format("2006-01-02")

	agg := newReportAgg()

	ix.mu.RLock()
	for _, r := range ix.rollups {
		agg.addRollup(r, start, end, haikuFrom)
	}
	startT, _ := time.Parse("2006-01-02", start)
	var sessions []SessionRow
	peakCount, peakMax := 0, int64(0)
	for _, s := range ix.sessions {
		if s.LastAt < startT.Unix() {
			continue
		}
		sessions = append(sessions, sessionRowOf(s))
		if s.PeakContext > recPeakContextTokens {
			peakCount++
			peakMax = max(peakMax, s.PeakContext)
		}
	}
	ix.mu.RUnlock()

	rep := Report{
		Window:  Window{Days: days, Start: start, End: end},
		Totals:  roundSum(agg.totals),
		Pricing: PricingInfo{AsOf: PricingAsOf, SourceURL: PricingSourceURL},
	}

	rep.ByModel = modelRows(agg.models)
	rep.ByHarness = harnessRows(agg.harnesses)
	rep.ByRole = roleRows(agg.roles)
	rep.ByDay = dayRows(agg.daily, now, days)
	rep.TopSessions = topSessions(sessions)
	rep.Routing = routingOf(target, agg.famCost, agg.pricedCost)

	rep.Recommendations = recommend(recInput{
		target: target, shares: rep.Routing.Shares, pricedCost: agg.pricedCost,
		subagentOpus: agg.subagentOpus, peakCount: peakCount, peakMax: peakMax,
		claudePrompt: agg.claudePrompt, claudeCache: agg.claudeCache,
		haiku4: agg.haiku4, totals: agg.totals,
	})
	return rep
}

type reportAgg struct {
	totals                    Sum
	models                    map[string]*ModelRow
	harnesses                 map[string]*HarnessRow
	roles                     map[string]*RoleRow
	daily                     map[string]*DayRow
	famCost                   map[string]float64
	pricedCost                float64
	subagentOpus              float64
	claudePrompt, claudeCache int64
	haiku4                    Sum
}

func newReportAgg() *reportAgg {
	return &reportAgg{
		models:    map[string]*ModelRow{},
		harnesses: map[string]*HarnessRow{},
		roles:     map[string]*RoleRow{},
		daily:     map[string]*DayRow{},
		famCost:   map[string]float64{},
	}
}

func (a *reportAgg) addRollup(r *Rollup, start, end, haikuFrom string) {
	if r.Day >= haikuFrom && r.Day <= end && strings.HasPrefix(r.Model, "claude-haiku-4") {
		a.haiku4.merge(r.Sum)
	}
	if r.Day < start || r.Day > end {
		return
	}
	a.totals.merge(r.Sum)
	m := a.modelRow(r.Model)
	m.merge(r.Sum)
	a.harnessRow(r.Harness).merge(r.Sum)
	a.roleRow(r.Role).merge(r.Sum)
	a.dayRow(r.Day).merge(r.Sum)

	if m.Priced {
		a.famCost[m.Family] += r.CostUSD
		a.pricedCost += r.CostUSD
		if r.Role == RoleSubagent && m.Family == "opus" {
			a.subagentOpus += r.CostUSD
		}
	}
	if r.Harness == HarnessClaude {
		a.claudePrompt += r.Input + r.CacheRead + r.CacheWrite5m + r.CacheWrite1h
		a.claudeCache += r.CacheRead
	}
}

func (a *reportAgg) modelRow(model string) *ModelRow {
	m := a.models[model]
	if m == nil {
		p, priced := lookupPrice(model)
		m = &ModelRow{Model: model, Family: modelFamily(model), Priced: priced, Verified: priced && p.Verified}
		a.models[model] = m
	}
	return m
}

func (a *reportAgg) harnessRow(harness string) *HarnessRow {
	h := a.harnesses[harness]
	if h == nil {
		h = &HarnessRow{Harness: harness}
		a.harnesses[harness] = h
	}
	return h
}

func (a *reportAgg) roleRow(role string) *RoleRow {
	ro := a.roles[role]
	if ro == nil {
		ro = &RoleRow{Role: role}
		a.roles[role] = ro
	}
	return ro
}

func (a *reportAgg) dayRow(day string) *DayRow {
	d := a.daily[day]
	if d == nil {
		d = &DayRow{Day: day}
		a.daily[day] = d
	}
	return d
}

func sessionRowOf(s *Session) SessionRow {
	return SessionRow{
		SessionID: s.ID, Harness: s.Harness, Project: s.Project,
		FirstAt: s.FirstAt, LastAt: s.LastAt,
		Models:      append([]string{}, s.Models...),
		PeakContext: s.PeakContext, Sum: roundSum(s.Sum),
	}
}

func modelRows(models map[string]*ModelRow) []ModelRow {
	rows := make([]ModelRow, 0, len(models))
	for _, m := range models {
		m.Sum = roundSum(m.Sum)
		rows = append(rows, *m)
	}
	sort.Slice(rows, func(i, j int) bool {
		if l, ok := byCost(rows[i].Sum, rows[j].Sum); ok {
			return l
		}
		return rows[i].Model < rows[j].Model
	})
	return rows
}

func harnessRows(harnesses map[string]*HarnessRow) []HarnessRow {
	rows := make([]HarnessRow, 0, len(harnesses))
	for _, h := range harnesses {
		h.Sum = roundSum(h.Sum)
		rows = append(rows, *h)
	}
	sort.Slice(rows, func(i, j int) bool {
		if l, ok := byCost(rows[i].Sum, rows[j].Sum); ok {
			return l
		}
		return rows[i].Harness < rows[j].Harness
	})
	return rows
}

func roleRows(roles map[string]*RoleRow) []RoleRow {
	rows := make([]RoleRow, 0, len(roles))
	for _, ro := range roles {
		ro.Sum = roundSum(ro.Sum)
		rows = append(rows, *ro)
	}
	sort.Slice(rows, func(i, j int) bool {
		if l, ok := byCost(rows[i].Sum, rows[j].Sum); ok {
			return l
		}
		return rows[i].Role < rows[j].Role
	})
	return rows
}

func dayRows(daily map[string]*DayRow, now time.Time, days int) []DayRow {
	rows := make([]DayRow, 0, days)
	for i := days - 1; i >= 0; i-- {
		day := now.AddDate(0, 0, -i).Format("2006-01-02")
		row := DayRow{Day: day}
		if d := daily[day]; d != nil {
			row.Sum = roundSum(d.Sum)
		}
		rows = append(rows, row)
	}
	return rows
}

func topSessions(sessions []SessionRow) []SessionRow {
	sort.Slice(sessions, func(i, j int) bool {
		if l, ok := byCost(sessions[i].Sum, sessions[j].Sum); ok {
			return l
		}
		if sessions[i].LastAt != sessions[j].LastAt {
			return sessions[i].LastAt > sessions[j].LastAt
		}
		return sessions[i].SessionID < sessions[j].SessionID
	})
	if len(sessions) > topSessionLimit {
		sessions = sessions[:topSessionLimit]
	}
	if sessions == nil {
		sessions = []SessionRow{}
	}
	return sessions
}

func routingOf(target Target, famCost map[string]float64, pricedCost float64) Routing {
	routing := Routing{Target: target}
	if pricedCost > 0 {
		share := func(f string) float64 { return round(famCost[f]/pricedCost*100, 2) }
		routing.Shares = Shares{Opus: share("opus"), Sonnet: share("sonnet"), Haiku: share("haiku"), Other: share("other")}
	}
	return routing
}

type recInput struct {
	target                    Target
	shares                    Shares
	pricedCost                float64
	subagentOpus              float64
	peakCount                 int
	peakMax                   int64
	claudePrompt, claudeCache int64
	haiku4                    Sum
	totals                    Sum
}

func recommend(in recInput) []Recommendation {
	recs := []Recommendation{}
	if in.pricedCost >= recMinPricedCostUSD && in.shares.Opus > float64(in.target.Opus)+recOpusOverTargetPoints {
		recs = append(recs, Recommendation{
			ID: "opus-share-over-target", Severity: "warn",
			Title: "Opus cost share is above the target",
			Detail: fmt.Sprintf("Opus is %.1f%% of priced Claude cost. The target is %d%%. Route routine work to Sonnet or Haiku.",
				in.shares.Opus, in.target.Opus),
		})
	}
	if in.subagentOpus >= recSubagentOpusMinUSD {
		recs = append(recs, Recommendation{
			ID: "subagents-on-opus", Severity: "warn",
			Title: "Subagents run on Opus",
			Detail: fmt.Sprintf("Subagents spent $%.2f on Opus. A subagent did not get a cheaper model. Pin subagents to Sonnet or Haiku.",
				in.subagentOpus),
		})
	}
	if in.peakCount > 0 {
		recs = append(recs, Recommendation{
			ID: "context-over-300k", Severity: "warn",
			Title: "Sessions grew past 300k tokens of context",
			Detail: fmt.Sprintf("%d session(s) reached a prompt above %dk tokens. The largest was %dk. Run /clear between tasks. Keep the main loop under 300k.",
				in.peakCount, recPeakContextTokens/1000, in.peakMax/1000),
		})
	}
	if in.claudePrompt >= recMinPromptTokens {
		if ratio := float64(in.claudeCache) / float64(in.claudePrompt); ratio < recLowCacheReadRatio {
			recs = append(recs, Recommendation{
				ID: "low-cache-read-ratio", Severity: "info",
				Title: "Cache reads are a low share of prompt tokens",
				Detail: fmt.Sprintf("Cache reads are %.0f%% of Claude prompt tokens. Keep the prompt prefix stable so more tokens hit the cache.",
					ratio*100),
			})
		}
	}
	if in.haiku4.Requests > 0 {
		recs = append(recs, Recommendation{
			ID: "haiku-4-5-in-use", Severity: "warn",
			Title: "Haiku 4.5 ran in the last 7 days",
			Detail: fmt.Sprintf("%d request(s) used Haiku 4.5. Set ANTHROPIC_DEFAULT_HAIKU_MODEL=claude-haiku-5-5 to use the cheaper model.",
				in.haiku4.Requests),
		})
	}
	if in.totals.Total > 0 {
		if share := float64(in.totals.Unpriced) / float64(in.totals.Total); share > recUnpricedShare {
			recs = append(recs, Recommendation{
				ID: "high-unpriced-share", Severity: "info",
				Title: "Many tokens have no price",
				Detail: fmt.Sprintf("%.0f%% of tokens belong to models without a price. The cost total leaves them out.",
					share*100),
			})
		}
	}
	return recs
}
