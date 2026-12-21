package server

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditexport"
)

const auditExportPath = "/api/audit/export"

const auditExportMaxLimit = 10_000_000

func MaskAuditSecrets(s string) string { return statsMaskSecrets(s) }

type trackedWriter struct {
	w       io.Writer
	started bool
}

func (t *trackedWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		t.started = true
	}
	return t.w.Write(p)
}

func (r *Router) handleAuditExport(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	opts, err := auditexport.BuildOptions(q.Get("since"), q.Get("until"), q.Get("format"),
		auditExportSession(q), q.Get("decision"), time.Now(), MaskAuditSecrets)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !auditExportApplyLimit(w, q.Get("limit"), &opts) {
		return
	}
	h := w.Header()
	auditExportSetHeaders(h, opts.Format)

	tw := &trackedWriter{w: w}
	bw := bufio.NewWriterSize(tw, 32<<10)
	stop := context.AfterFunc(req.Context(), func() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now())
	})
	defer stop()

	if _, err := auditexport.Export(req.Context(), r.auditExportQuerier(), bw, opts); err != nil {
		if !tw.started {
			h.Del("Content-Disposition")
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "audit export failed"})
			return
		}
		panic(http.ErrAbortHandler)
	}
	if err := bw.Flush(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func auditExportSession(q url.Values) string {
	session := q.Get("session")
	if session == "" {
		session = q.Get("session_id")
	}
	return session
}

func auditExportApplyLimit(w http.ResponseWriter, v string, opts *auditexport.Options) bool {
	if v == "" {
		return true
	}
	n, perr := strconv.ParseInt(v, 10, 64)
	if perr != nil || n < 1 || n > auditExportMaxLimit {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid limit: use a positive integer"})
		return false
	}
	opts.Limit = n
	return true
}

func auditExportSetHeaders(h http.Header, format string) {
	ctype, ext := "application/x-ndjson; charset=utf-8", "jsonl"
	if format == auditexport.FormatCSV {
		ctype, ext = "text/csv; charset=utf-8", "csv"
	}
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", `attachment; filename="ssg-audit-export-`+time.Now().UTC().Format("20060102T150405Z")+"."+ext+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
}

func (r *Router) auditExportQuerier() auditexport.Querier {
	if r.db != nil && r.db.SQLDB() != nil {
		return r.db.SQLDB()
	}
	return nil
}
