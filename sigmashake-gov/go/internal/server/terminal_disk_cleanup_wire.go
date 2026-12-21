package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/diskauto"
)

const (
	diskCleanupAuditTool    = "terminal.disk-cleanup"
	diskCleanupNowAuditTool = "terminal.disk-cleanup.clean-now"
	diskCleanupAuditClient  = "ssg-disk-cleanup"
)

type diskCleanupAuditRow struct {
	Old        bool      `json:"old"`
	New        bool      `json:"new"`
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent"`
	At         time.Time `json:"at"`
}

func (r *Router) diskCleanupAudit(req *http.Request, oldV, newV bool, at time.Time) {
	r.terminalWriteAudit(req, diskCleanupAuditClient, diskCleanupAuditTool, diskCleanupAuditRow{
		Old: oldV, New: newV, RemoteAddr: req.RemoteAddr, UserAgent: cutUserAgent(req.UserAgent()), At: at,
	}, at)
}

type diskCleanupNowAuditRow struct {
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent"`
	At         time.Time `json:"at"`
}

func (r *Router) diskCleanupNowAudit(req *http.Request, at time.Time) {
	r.terminalWriteAudit(req, diskCleanupAuditClient, diskCleanupNowAuditTool, diskCleanupNowAuditRow{
		RemoteAddr: req.RemoteAddr, UserAgent: cutUserAgent(req.UserAgent()), At: at,
	}, at)
}

func (r *Router) terminalWriteAudit(req *http.Request, client, tool string, row any, at time.Time) {
	if r.db == nil {
		return
	}
	input, _ := json.Marshal(row)
	zero := int64(0)
	source := "daemon"
	entry := db.AuditEntry{
		ID:             randomUUID(),
		Tool:           tool,
		Input:          string(input),
		Decision:       "log",
		Timestamp:      at.Unix(),
		DurationNS:     &zero,
		RulesEvaluated: &zero,
		Source:         &source,
		Client:         &client,
	}
	if host := acceptPeerHost(req.RemoteAddr); host != "" {
		entry.ClientIP = &host
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[terminal/%s] audit %s from=%s: write failed: %v", strings.TrimPrefix(client, "ssg-"), tool, req.RemoteAddr, err)
	}
}

func (r *Router) diskCleanupRepos() []string {
	if r.termHub == nil {
		return nil
	}
	sessions := r.termHub.List()
	cwds := make([]string, 0, len(sessions))
	for _, s := range sessions {
		cwds = append(cwds, s.Cwd())
	}
	return diskauto.GitTopLevels(cwds, config.Home())
}

func (r *Router) startDiskCleanup() func() {
	if testing.Testing() {
		return nil
	}
	return r.startDiskCleanupWith(diskauto.Config{})
}

func (r *Router) startDiskCleanupWith(cfg diskauto.Config) func() {
	cfg.Home = config.Home()
	cfg.Repos = r.diskCleanupRepos
	cfg.Holds = func() []diskauto.Hold { return worktreesHolds(worktreesSessions(r)) }
	cfg.Logf = acceptLogf
	r.diskCleanup = diskauto.New(cfg)
	return r.diskCleanup.Start(context.Background())
}
