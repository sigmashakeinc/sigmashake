package db

const AuditRulesPerfIndexSQL = `CREATE INDEX IF NOT EXISTS idx_audit_ts_dur
	   ON audit_log(timestamp, duration_ns, duration_ms)`

const auditRulesPerfIndexName = "idx_audit_ts_dur"
