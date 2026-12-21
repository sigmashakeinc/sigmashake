package db

import "github.com/sigmashakeinc/ssg-go/internal/wire"

const (
	AuditRulesStatsHitsSQL = `SELECT rule_id, COUNT(*) AS hits, MAX(timestamp) AS last_seen,
		        AVG(COALESCE(duration_ns, duration_ms * 1000000)) AS avg_duration_ns
		 FROM audit_log
		 WHERE rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + ` AND timestamp >= ?
		 GROUP BY rule_id`

	AuditRulesStatsBlockAskSQL = `SELECT rule_id, MAX(timestamp) AS last_block_ask
		 FROM audit_log
		 WHERE rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + `
		   AND decision IN ('block', 'ask')
		   AND timestamp >= ?
		 GROUP BY rule_id`

	AuditTopRulesSQL = `SELECT rule_id, decision, COUNT(*) AS count, MAX(timestamp) AS last_seen
			 FROM audit_log
			 WHERE rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + ` AND timestamp >= ?
			 GROUP BY rule_id, decision
			 ORDER BY count DESC, last_seen DESC
			 LIMIT ?`

	AuditTokenomicsLiveHitsSQL = `SELECT rule_id, COUNT(*) AS count, MAX(timestamp) AS last_seen
		 FROM audit_log
		 WHERE rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + ` AND timestamp >= ?
		 GROUP BY rule_id`

	AuditMCPRecentCountSQL = `SELECT COUNT(*) FROM audit_log WHERE source = 'mcp' AND timestamp > ?`
	AuditMCPTotalCountSQL  = `SELECT COUNT(*) FROM audit_log WHERE source = 'mcp'`

	AuditNoisyRuleSQL = `SELECT rule_id, COUNT(*) AS cnt FROM audit_log
		 WHERE rule_id IS NOT NULL AND rule_id != '' AND ` + wire.SQLNotBuiltinRuleID + ` AND timestamp >= ?
		 GROUP BY rule_id ORDER BY cnt DESC, rule_id LIMIT 1`

	AuditRulesPerfAvgSQL = `SELECT AVG(COALESCE(duration_ns, duration_ms * 1000000)) AS avg_ns,
		        COUNT(*) AS cnt
		 FROM audit_log WHERE timestamp >= ?`
	AuditRulesPerfP95SQL = `SELECT COALESCE(duration_ns, duration_ms * 1000000) AS d
		 FROM audit_log
		 WHERE timestamp >= ?
		 ORDER BY timestamp DESC LIMIT 1000`
	AuditRulesPerfTotalSQL = `SELECT COUNT(*) AS cnt FROM audit_log`

	auditSessionRulesHead = `SELECT g.rule_id,
		        (SELECT r.message FROM rules r WHERE r.id = g.rule_id LIMIT 1) AS rule_message,
		        g.hits
		 FROM (
		   SELECT a.rule_id AS rule_id, COUNT(*) AS hits FROM audit_log a
		   WHERE `
	auditSessionRulesTail = ` AND a.tool != '__session' AND a.rule_id IS NOT NULL AND a.rule_id != '' AND ` + wire.SQLNotBuiltinRuleIDAlias + `
		   GROUP BY a.rule_id
		 ) g ORDER BY g.hits DESC LIMIT ?`
)

func AuditSessionRulesSQL(where string) string {
	return auditSessionRulesHead + where + auditSessionRulesTail
}

const (
	auditSessionWhereHead  = "a.client = ?"
	auditSessionWhereSolo  = " AND (a.session_id IS NULL OR a.session_id = '')"
	auditSessionWhereAgent = " AND substr(replace(a.session_id, ?, ?), 1, ?) = ?"
)

func AuditSessionWhereSQL(solo bool) string {
	if solo {
		return auditSessionWhereHead + auditSessionWhereSolo
	}
	return auditSessionWhereHead + auditSessionWhereAgent
}
