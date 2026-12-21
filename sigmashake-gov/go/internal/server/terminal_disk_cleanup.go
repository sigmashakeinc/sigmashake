package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/diskauto"
)

const diskCleanupLowMemo = 5 * time.Second

var diskCleanupLowSpace = diskCleanupLowSpaceNow

var diskCleanupWorktrees = diskCleanupWorktreesNow

func diskCleanupWorktreesNow(repos []string) *int {
	if len(repos) > diskauto.MaxRepos {
		repos = repos[:diskauto.MaxRepos]
	}
	n, ok := diskauto.LinkedWorktrees(repos, diskauto.WorktreeBudget)
	if !ok {
		return nil
	}
	return &n
}

var diskCleanupMu sync.Mutex

var diskCleanupLowState struct {
	mu   sync.Mutex
	at   time.Time
	last bool
}

func diskCleanupLowSpaceNow() bool {
	diskCleanupLowState.mu.Lock()
	defer diskCleanupLowState.mu.Unlock()
	if now := hostStatusNow(); !diskCleanupLowState.at.IsZero() && now.Sub(diskCleanupLowState.at) < diskCleanupLowMemo {
		return diskCleanupLowState.last
	}
	d, code := hostDiskRead()
	low := false
	if d != nil && code == "" {
		paths := make([]string, 0, len(d.Volumes))
		for _, v := range d.Volumes {
			paths = append(paths, v.Path)
		}
		l, err := diskauto.LowSpace(paths)
		low = err == nil && l
	}
	diskCleanupLowState.at, diskCleanupLowState.last = hostStatusNow(), low
	return low
}

func (r *Router) registerTerminalDiskCleanup() {
	r.mux.HandleFunc("GET /api/terminal/disk-cleanup", r.handleTerminalDiskCleanupGet)
	r.mux.HandleFunc("PUT /api/terminal/disk-cleanup", r.handleTerminalDiskCleanupPut)
	r.mux.HandleFunc("POST /api/terminal/disk-cleanup/clean-now", r.handleTerminalDiskCleanupNow)
}

func (r *Router) diskCleanupStatus() diskauto.Status {
	st := diskauto.BuildStatus(diskauto.StatusInput{
		Home:     config.Home(),
		Running:  r.diskCleanup != nil && r.diskCleanup.Running(),
		LowSpace: diskCleanupLowSpace(),
	})
	if st.Supported {
		st.Worktrees = diskCleanupWorktrees(r.diskCleanupRepos())
	}
	return st
}

func (r *Router) handleTerminalDiskCleanupGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.diskCleanupStatus())
}

func (r *Router) handleTerminalDiskCleanupPut(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !acceptReadBody(w, req, &body) {
		return
	}
	if body.Enabled == nil {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermInvalidBody, "enabled is required")
		return
	}
	if !diskauto.Supported() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "disk cleanup does not run on this system", "code": "unsupported"})
		return
	}
	if err := r.diskCleanupSet(req, *body.Enabled); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save the switch: " + err.Error()})
		return
	}
	st := r.diskCleanupStatus()
	if *body.Enabled && st.LowSpace && r.diskCleanup != nil {
		r.diskCleanup.Trigger()
	}
	writeJSON(w, http.StatusOK, st)
}

func (r *Router) diskCleanupSet(req *http.Request, v bool) error {
	diskCleanupMu.Lock()
	defer diskCleanupMu.Unlock()
	home := config.Home()
	old, readErr := diskauto.ReadSwitch(home)
	if readErr == nil && old.Enabled == v {
		return nil
	}
	now := time.Now().UTC()
	if err := diskauto.WriteSwitch(home, diskauto.Switch{Enabled: v, UpdatedAt: now}); err != nil {
		return err
	}
	if old.Enabled != v {
		r.diskCleanupAudit(req, old.Enabled, v, now)
	}
	return nil
}

func (r *Router) handleTerminalDiskCleanupNow(w http.ResponseWriter, req *http.Request) {
	if !diskauto.Supported() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "disk cleanup does not run on this system", "code": "unsupported"})
		return
	}
	if r.diskCleanup == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "the cleanup scheduler is not running", "code": "not_running"})
		return
	}
	switch res := r.diskCleanup.CleanNow(); res {
	case diskauto.CleanNowStarted:
		r.diskCleanupNowAudit(req, time.Now().UTC())
		writeJSON(w, http.StatusAccepted, map[string]any{"result": string(res)})
	case diskauto.CleanNowOff:
		writeJSON(w, http.StatusConflict, map[string]any{"error": "auto cleanup is off: turn it on first", "code": string(res)})
	default:
		writeJSON(w, http.StatusConflict, map[string]any{"error": "a cleanup pass is already running or queued", "code": string(diskauto.CleanNowBusy)})
	}
}
