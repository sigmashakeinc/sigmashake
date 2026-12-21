package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

func auditForwardRemoveSinkAndCursors(id string) error {
	existed := auditFindSink(auditLoadLogSinks(), id) != nil
	if err := auditForwardRemoveSink(id); err != nil {
		return err
	}
	if !existed {
		return nil
	}
	remaining := auditLoadLogSinks().Sinks
	ids := make([]string, len(remaining))
	for i, s := range remaining {
		ids[i] = s.ID
	}
	database, err := db.Open(config.DBPath())
	if err != nil {
		return fmt.Errorf("removed %q, but the cursor reset failed: %w", id, err)
	}
	defer database.Close()
	if err := database.ResetCursorsOfRemovedSink(context.Background(), id, ids); err != nil {
		return fmt.Errorf("removed %q, but the cursor reset failed: %w", id, err)
	}
	return nil
}

const (
	auditOperatorAccessKind         = "ssg.operator_access"
	auditOperatorAccessCursorSuffix = "#operator_access"
)

func auditOperatorAccessFields(a db.OperatorAccess) map[string]any {
	return map[string]any{
		"kind":         auditOperatorAccessKind,
		"id":           a.ID,
		"ts":           a.TS,
		"principal_id": a.PrincipalID,
		"role":         a.Role,
		"method":       a.Method,
		"pattern":      a.Pattern,
		"class":        a.Class,
		"decision":     a.Decision,
		"remote":       a.Remote,
	}
}

func auditOperatorAccessRender(sink auditLogSink, row auditRowForSink) any {
	fields := auditOperatorAccessFields(*row.oa)
	host, _ := os.Hostname()
	var out map[string]any
	switch sink.Type {
	case "splunk-hec":
		out = map[string]any{
			"time": strconv.FormatInt(row.timestamp, 10), "host": host, "source": "ssg",
			"sourcetype": "_json", "event": fields,
		}
	case "datadog":
		out = map[string]any{
			"ddsource": "ssg", "ddtags": "env:dev,service:ssg", "hostname": host,
			"service": "ssg", "ssg_event": fields,
			"message": fmt.Sprintf("%s %s → %s", auditOperatorAccessKind, row.oa.Class, row.oa.Decision),
		}
	default:
		out = map[string]any{
			"ts": auditISOTime(row.timestamp), "host": host, "source": "ssg", "event": fields,
		}
	}
	for k, v := range sink.Payload.Extra {
		if _, taken := out[k]; !taken {
			out[k] = v
		}
	}
	return out
}

func auditOperatorAccessRows(rows []db.OperatorAccess) []auditRowForSink {
	out := make([]auditRowForSink, len(rows))
	for i := range rows {
		a := rows[i]
		out[i] = auditRowForSink{
			rowid:     a.ID,
			id:        "oa-" + strconv.FormatInt(a.ID, 10),
			tool:      auditOperatorAccessKind,
			decision:  a.Decision,
			timestamp: a.TS / 1000,
			oa:        &a,
		}
	}
	return out
}

func auditForwardTickOperatorAccess(database *db.DB, sink auditLogSink) auditTickResult {
	if !sink.Enabled {
		return auditTickResult{status: "idle"}
	}
	cursor := auditGetSinkCursor(database, sink.ID+auditOperatorAccessCursorSuffix)
	limit := sink.Batch.MaxEvents
	if limit <= 0 {
		limit = auditDefaultBatch.MaxEvents
	}
	rows, err := database.OperatorAccessAfter(context.Background(), cursor.lastRowid, limit)
	if err != nil {
		return auditTickResult{status: "error", err: err.Error(), lastRowid: cursor.lastRowid}
	}
	if len(rows) == 0 {
		return auditTickResult{status: "idle", lastRowid: cursor.lastRowid}
	}
	return auditForwardDeliver(database, sink, cursor, auditOperatorAccessRows(rows),
		func(r auditRowForSink) any { return auditOperatorAccessRender(sink, r) })
}

func auditRoleStreamBlocked(sinks []auditLogSink, sink auditLogSink) string {
	if strings.Contains(sink.ID, "#") {
		return "the sink id holds '#'; rename the sink"
	}
	key := sink.ID + auditOperatorAccessCursorSuffix
	for _, other := range sinks {
		if other.ID == key {
			return "its cursor key is the id of the sink " + strconv.Quote(other.ID) + "; rename that sink"
		}
	}
	return ""
}

func auditRoleStreamListLines(sinks []auditLogSink, sink auditLogSink, c auditSinkCursor) []string {
	if reason := auditRoleStreamBlocked(sinks, sink); reason != "" {
		return []string{"  role     : off (" + reason + ")"}
	}
	if c.lastStatus == "" && c.lastRowid == 0 && c.droppedCount == 0 {
		return nil
	}
	line := fmt.Sprintf("  role     : %s rowid=%d", auditFmtOrDash(c.lastStatus), c.lastRowid)
	if c.droppedCount != 0 {
		line += fmt.Sprintf(" dropped=%d", c.droppedCount)
	}
	lines := []string{line}
	if c.lastError != "" {
		lines = append(lines, "  role err : "+c.lastError)
	}
	return lines
}

var auditRoleBlockLogged sync.Map

func auditRoleStreamWarnOnce(sinkID, reason string) {
	if _, seen := auditRoleBlockLogged.LoadOrStore(sinkID+"|"+reason, true); seen {
		return
	}
	fmt.Fprintf(os.Stderr, "audit-forward: the role audit of sink %q is not forwarded: %s\n", sinkID, reason)
}

func auditForwardAppendOperatorAccess(out []auditTickSummary, database *db.DB, sink auditLogSink, sinks []auditLogSink) []auditTickSummary {
	if reason := auditRoleStreamBlocked(sinks, sink); reason != "" {
		auditRoleStreamWarnOnce(sink.ID, reason)
		return out
	}
	r := auditForwardTickOperatorAccess(database, sink)
	if r.status == "idle" {
		return out
	}
	return append(out, auditTickSummary{
		id:           sink.ID + auditOperatorAccessCursorSuffix,
		forwarded:    r.forwarded,
		deadLettered: r.deadLettered,
		status:       r.status,
		err:          r.err,
	})
}
