package server

import (
	"context"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

var chatbridgeUsageBoard = chatbridge.RunUsageBoard

func usageBoardSource(_ context.Context) ([]chatbridge.UsageRow, error) {
	rows, err := claudeUsageRowsWithLoad(time.Now(), nil)
	if err != nil {
		return nil, err
	}
	return usageBoardRows(rows), nil
}

func derefMs(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func foldWeeklyWindow(u *chatbridge.UsageRow, w claudeWeeklyLimitJSON) {
	if w.Label != "All models" {
		u.Extra = append(u.Extra, chatbridge.UsageWindow{Label: w.Label, Pct: w.Pct})
		return
	}
	if u.WeeklyPct == nil {
		u.WeeklyPct = w.Pct
	}
	if u.WeeklyResetsAt == 0 {
		u.WeeklyResetsAt = derefMs(w.ResetsAt)
	}
}

func usageBoardRow(r claudeUsageJSON) chatbridge.UsageRow {
	u := chatbridge.UsageRow{
		ID: r.ID, Plan: r.Plan, Status: r.Status,
		Known: r.UsageKnown, Stale: r.UsageStale,
		SessionPct: r.SessionPct, WeeklyPct: r.WeeklyPct,
		SessionResetsAt: derefMs(r.SessionResetsAt), WeeklyResetsAt: derefMs(r.WeeklyResetsAt),
		LimitedUntil: r.limitedUntil,
	}
	if r.UsageError != nil {
		u.Err = *r.UsageError
	}
	for _, w := range r.WeeklyLimits {
		foldWeeklyWindow(&u, w)
	}
	return u
}

func usageBoardRows(rows []claudeUsageJSON) []chatbridge.UsageRow {
	out := make([]chatbridge.UsageRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, usageBoardRow(r))
	}
	return out
}

func (m *chatbridgeManager) usageBoardOptions() chatbridge.UsageBoardOptions {
	host, _ := os.Hostname()
	return chatbridge.UsageBoardOptions{
		Channels:  append([]string(nil), m.cfg.Discord.ChannelIDs...),
		Host:      host,
		Source:    usageBoardSource,
		StatePath: chatbridge.UsageBoardStatePath(),
		Bus:       m.bus,
	}
}
