package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/scanstore"
	"github.com/sigmashakeinc/ssg-go/internal/transcriptscan"
)

const (
	scanAuditTool     = "ssg.scan"
	scanAuditClient   = "ssg-scan"
	scanRedactTimeout = 5 * time.Minute
	scanRunWorkers    = 4
	scanStopWait      = 3 * time.Second
	scanUpdatedEvent  = "scan-updated"
)

type scanState struct {
	mu      sync.Mutex
	running bool
	stopped bool
	next    time.Time
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func (s *scanState) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running || s.stopped {
		return false
	}
	s.running = true
	s.wg.Add(1)
	return true
}

func (s *scanState) end() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	s.wg.Done()
}

func (s *scanState) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *scanState) context() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil {
		s.ctx, s.cancel = context.WithCancel(context.Background())
	}
	return s.ctx
}

func (s *scanState) setNext(t time.Time) {
	s.mu.Lock()
	s.next = t
	s.mu.Unlock()
}

func (s *scanState) nextAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}

func (s *scanState) stop() {
	s.context()
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(scanStopWait):
	}
}

func (r *Router) scanRootList() []transcriptscan.Root {
	if r.scanRoots != nil {
		return r.scanRoots()
	}
	return scanstore.DefaultRoots()
}

func (r *Router) registerScan() {
	r.mux.HandleFunc("GET /api/scan/report", r.handleScanReport)
	r.mux.HandleFunc("POST /api/scan/run", r.handleScanRun)
	r.mux.HandleFunc("POST /api/scan/redact", r.handleScanRedact)
}

func scanError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "error": msg})
}

type scanAutoStatus struct {
	Enabled       bool    `json:"enabled"`
	IntervalHours int     `json:"intervalHours"`
	NextAt        *string `json:"nextAt"`
}

type scanReportReply struct {
	Running  bool              `json:"running"`
	Report   *scanstore.Report `json:"report"`
	AutoScan scanAutoStatus    `json:"autoScan"`
}

func (r *Router) handleScanReport(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, scanReportReply{
		Running:  r.scan.isRunning(),
		Report:   scanstore.Load(),
		AutoScan: r.scanAutoStatus(),
	})
}

func (r *Router) scanAutoStatus() scanAutoStatus {
	st := scanAutoStatus{Enabled: config.ScanAutoEnabled(), IntervalHours: config.ScanIntervalHours()}
	if next := r.scan.nextAt(); st.Enabled && !next.IsZero() {
		s := next.UTC().Format(time.RFC3339)
		st.NextAt = &s
	}
	return st
}

func (r *Router) handleScanRun(w http.ResponseWriter, _ *http.Request) {
	if !r.scan.begin() {
		scanError(w, http.StatusConflict, "scan_running", "a scan is already running")
		return
	}
	go func() {
		defer r.scan.end()
		defer scanRecover("manual scan")
		r.runScanJob(r.scan.context(), scanstore.SourceServe, scanRunWorkers)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

func scanRecover(what string) {
	if v := recover(); v != nil {
		log.Printf("[scan] %s stopped by a panic (%T)", what, v)
	}
}

func (r *Router) runScanJob(ctx context.Context, source string, workers int) {
	start := time.Now()
	res, err := transcriptscan.Scan(ctx, transcriptscan.Options{Roots: r.scanRootList(), Workers: workers})
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[scan] %s scan failed: %v", source, err)
		}
		return
	}
	rep := scanstore.New(res, source, start, time.Since(start))
	if old := scanstore.Load(); old != nil {
		rep.LastRedact = old.LastRedact
	}
	r.scanSave(rep)
}

func (r *Router) scanSave(rep *scanstore.Report) {
	if err := scanstore.Save(rep); err != nil {
		log.Printf("[scan] cannot store the report: %v", err)
	}
	if r.hub != nil {
		s := rep.Result.Summary
		r.hub.Broadcast(scanUpdatedEvent, map[string]any{
			"findings": s.Findings, "sessions": s.Sessions,
			"sentToProvider": s.SentToProvider, "scannedAt": rep.ScannedAt,
		})
	}
}

type scanRedactBody struct {
	Confirm bool `json:"confirm"`
	DryRun  bool `json:"dryRun"`
}

type scanRedactReply struct {
	Redact    *transcriptscan.RedactResult `json:"redact"`
	Remaining transcriptscan.Summary       `json:"remaining"`
	DryRun    bool                         `json:"dryRun"`
}

func (r *Router) handleScanRedact(w http.ResponseWriter, req *http.Request) {
	if ok, why := ruleInboxHumanOK(req); !ok {
		r.scanAudit(req, "deny", scanRedactAudit{Action: "refused", Reason: why})
		scanError(w, http.StatusForbidden, "human_required", "DENY: "+why+". A human must click in the dashboard.")
		return
	}
	var body scanRedactBody
	if !acceptReadBody(w, req, &body) {
		return
	}
	if !body.Confirm && !body.DryRun {
		scanError(w, http.StatusBadRequest, "confirm_required", `the body must hold "confirm":true`)
		return
	}
	if !r.scan.begin() {
		scanError(w, http.StatusConflict, "scan_running", "a scan is already running")
		return
	}
	defer r.scan.end()
	rep := scanstore.Load()
	if rep == nil {
		scanError(w, http.StatusConflict, "no_report", "no scan report yet: run a scan first")
		return
	}
	r.scanRedactStored(w, req, rep, body.DryRun)
}

func (r *Router) scanRedactStored(w http.ResponseWriter, req *http.Request, rep *scanstore.Report, dry bool) {
	ctx, cancel := context.WithTimeout(r.scan.context(), scanRedactTimeout)
	defer cancel()
	stop := context.AfterFunc(req.Context(), cancel)
	defer stop()

	files := scanstore.FilesOf(rep.Result)
	if len(files) == 0 {
		rr := &transcriptscan.RedactResult{Skipped: []transcriptscan.Skip{}}
		r.scanAudit(req, "log", scanRedactAuditInput(rr, 0, dry))
		writeJSON(w, http.StatusOK, scanRedactReply{Redact: rr, Remaining: rep.Result.Summary, DryRun: dry})
		return
	}
	rr, err := transcriptscan.Redact(ctx, transcriptscan.RedactOptions{Roots: r.scanRootList(), Files: files, DryRun: dry})
	r.scanAudit(req, "log", scanRedactAuditInput(rr, len(files), dry))
	if err != nil {
		scanError(w, http.StatusInternalServerError, "redact_failed", "the redaction stopped: "+err.Error())
		return
	}
	rem := rep.Result.Summary
	if !dry {
		var rerr error
		if rem, rerr = r.scanRescan(ctx, rep, rr, files); rerr != nil {
			scanError(w, http.StatusInternalServerError, "scan_failed", "the scan after the redaction failed: "+rerr.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, scanRedactReply{Redact: rr, Remaining: rem, DryRun: dry})
}

func (r *Router) scanRescan(ctx context.Context, rep *scanstore.Report, rr *transcriptscan.RedactResult, files []string) (transcriptscan.Summary, error) {
	again, err := transcriptscan.Scan(ctx, transcriptscan.Options{Roots: r.scanRootList(), Files: files, Workers: scanRunWorkers})
	if err != nil {
		return transcriptscan.Summary{}, err
	}
	cur := scanstore.Load()
	if cur == nil {
		cur = rep
	}
	next := *cur
	next.Result = scanstore.Merge(cur.Result, again, files)
	next.LastRedact = scanstore.NewLastRedact(rr, time.Now())
	r.scanSave(&next)
	return next.Result.Summary, nil
}

type scanRedactAudit struct {
	Action       string `json:"action"`
	Reason       string `json:"reason,omitempty"`
	DryRun       bool   `json:"dryRun"`
	Files        int    `json:"files"`
	Redacted     int    `json:"redacted"`
	FilesChanged int    `json:"filesChanged"`
	Unlocated    int    `json:"unlocated"`
	Skipped      int    `json:"skipped"`
	RemoteAddr   string `json:"remote_addr"`
	UserAgent    string `json:"user_agent,omitempty"`
}

func scanRedactAuditInput(rr *transcriptscan.RedactResult, files int, dry bool) scanRedactAudit {
	a := scanRedactAudit{Action: "redact", DryRun: dry, Files: files}
	if rr != nil {
		a.Redacted, a.FilesChanged, a.Unlocated, a.Skipped = rr.Redacted, rr.FilesChanged, rr.Unlocated, len(rr.Skipped)
	}
	return a
}

func (r *Router) scanAudit(req *http.Request, decision string, in scanRedactAudit) {
	if r.db == nil {
		return
	}
	in.RemoteAddr = req.RemoteAddr
	in.UserAgent = req.UserAgent()
	if len(in.UserAgent) > maxSwitchUserAgent {
		in.UserAgent = in.UserAgent[:maxSwitchUserAgent]
	}
	input, _ := json.Marshal(in)
	zero := int64(0)
	source, client := "daemon", scanAuditClient
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           scanAuditTool,
		Input:          string(input),
		Decision:       decision,
		Timestamp:      time.Now().Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[scan] audit: decision=%s: write failed: %v", decision, err)
	}
}
