package assetsec

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

const MetaCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; object-src 'none'"

const ReportPath = "/csp-report"

const HeaderCSP = MetaCSP + "; frame-ancestors 'none'; report-uri " + ReportPath

const (
	maxReportBytes = 8 << 10
	maxFieldRunes  = 200
	reportsPerWin  = 20
	reportWindow   = 60
)

type Audit func(event, severity string, fields map[string]string)

func Middleware(audit Audit) func(http.Handler) http.Handler {
	l := &limiter{max: reportsPerWin, windowSec: reportWindow, now: func() int64 { return time.Now().Unix() }}
	return newMiddleware(audit, l.allow)
}

func newMiddleware(audit Audit, allow func() bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", HeaderCSP)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			if r.URL.Path == ReportPath {
				handleReport(w, r, audit, allow)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type cspReport struct {
	Report struct {
		Violated  string `json:"violated-directive"`
		Effective string `json:"effective-directive"`
		Blocked   string `json:"blocked-uri"`
		Document  string `json:"document-uri"`
	} `json:"csp-report"`
}

func handleReport(w http.ResponseWriter, r *http.Request, audit Audit, allow func() bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !allow() {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxReportBytes+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) > maxReportBytes {
		audit("csp_report_rejected", "warn", map[string]string{"reason": "too_large"})
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var rep cspReport
	if err := json.Unmarshal(body, &rep); err != nil {
		audit("csp_report_rejected", "warn", map[string]string{"reason": "malformed"})
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	directive := rep.Report.Violated
	if directive == "" {
		directive = rep.Report.Effective
	}
	audit("csp_violation", "warn", map[string]string{
		"violated_directive": clean(directive),
		"blocked_uri":        clean(rep.Report.Blocked),
		"document_uri":       clean(rep.Report.Document),
	})
	w.WriteHeader(http.StatusNoContent)
}

func clean(s string) string {
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		out = append(out, r)
		if len(out) == maxFieldRunes {
			break
		}
	}
	return string(out)
}

type limiter struct {
	mu        sync.Mutex
	max       int
	windowSec int64
	now       func() int64
	start     int64
	count     int
}

func (l *limiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t := l.now(); t-l.start >= l.windowSec {
		l.start, l.count = t, 0
	}
	if l.count >= l.max {
		return false
	}
	l.count++
	return true
}
