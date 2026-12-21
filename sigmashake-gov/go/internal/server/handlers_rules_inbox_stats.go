package server

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ruleinbox"
)

const (
	ruleInboxStatsDays    = 30
	ruleInboxStatsMaxIDs  = 500
	ruleInboxStatsTimeout = 2 * time.Second
)

var ruleInboxNow = time.Now

func ruleInboxStatsTag(tag, scope string) string {
	out := tag + "|" + strconv.FormatInt(ruleInboxNow().Unix()/60, 10)
	if auto := ruleinbox.AutoTag(ruleInboxAutoDir(), scope); auto != "" {
		out += "|" + auto
	}
	return out
}

func (r *Router) ruleInboxWithStats(ctx context.Context, in []ruleinbox.Proposal) []ruleinbox.Proposal {
	out := make([]ruleinbox.Proposal, len(in))
	copy(out, in)
	sqlDB, ok := r.sqlDB()
	if !ok {
		return out
	}
	applyRuleInboxStats(ctx, sqlDB, out, ruleInboxNow())
	return out
}

type ruleInboxCounts struct {
	asked, blocked, askedAll, blockedAll int
}

func applyRuleInboxStats(ctx context.Context, sqlDB *sql.DB, props []ruleinbox.Proposal, now time.Time) {
	ids := ruleInboxStatIDs(props)
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ruleInboxStatsTimeout)
	defer cancel()
	since := now.AddDate(0, 0, -ruleInboxStatsDays).Unix()
	counts, err := ruleInboxLoadCounts(ctx, sqlDB, ids, since)
	if err != nil {
		return
	}
	inList := make(map[string]bool, len(ids))
	for _, id := range ids {
		inList[id] = true
	}
	for i := range props {
		props[i].Stats = ruleInboxStatsOf(props[i], inList, counts)
	}
}

func ruleInboxStatIDs(props []ruleinbox.Proposal) []string {
	set := map[string]bool{}
	for _, p := range props {
		for _, b := range p.Blocks {
			if b.RuleID != "" {
				set[b.RuleID] = true
			}
		}
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > ruleInboxStatsMaxIDs {
		ids = ids[:ruleInboxStatsMaxIDs]
	}
	return ids
}

func ruleInboxStatsOf(p ruleinbox.Proposal, inList map[string]bool, counts map[string]ruleInboxCounts) *ruleinbox.Stats {
	if len(p.Blocks) == 0 {
		return nil
	}
	st := &ruleinbox.Stats{Days: ruleInboxStatsDays}
	for _, b := range p.Blocks {
		if !inList[b.RuleID] {
			return nil
		}
		c := counts[b.RuleID]
		st.Asked += c.asked
		st.Blocked += c.blocked
		st.AskedAll += c.askedAll
		st.BlockedAll += c.blockedAll
	}
	return st
}

func ruleInboxLoadCounts(ctx context.Context, sqlDB *sql.DB, ids []string, since int64) (map[string]ruleInboxCounts, error) {
	args := make([]any, 0, len(ids)+1)
	args = append(args, since)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := sqlDB.QueryContext(ctx,
		`SELECT rule_id, decision, COUNT(*) AS total,
		        COALESCE(SUM(CASE WHEN timestamp >= ? THEN 1 ELSE 0 END), 0) AS recent
		 FROM audit_log
		 WHERE decision IN ('ask', 'block')
		   AND rule_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)
		 GROUP BY rule_id, decision`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	counts := map[string]ruleInboxCounts{}
	for rows.Next() {
		var id, decision string
		var total, recent int
		if err := rows.Scan(&id, &decision, &total, &recent); err != nil {
			return nil, err
		}
		c := counts[id]
		if decision == "ask" {
			c.asked, c.askedAll = recent, total
		} else {
			c.blocked, c.blockedAll = recent, total
		}
		counts[id] = c
	}
	return counts, rows.Err()
}
