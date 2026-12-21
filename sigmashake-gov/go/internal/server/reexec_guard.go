package server

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/buildinfo"
)

var reexecProbeTimeout = 3 * time.Second

func (r *Router) reexecDowngradeAllowed(w http.ResponseWriter, body reexecRequest) bool {
	if body.BinaryPath == "" {
		return true
	}
	live := buildinfo.Info{Version: r.version, Commit: r.commit, CommitUnix: r.commitUnix}
	target := buildinfo.Probe(body.BinaryPath, reexecProbeTimeout)
	allow, reason := buildinfo.Decide(live.CommitUnix, target.CommitUnix)
	fmt.Fprintf(os.Stderr, "[serve] reexec guard: live=%s/%d target=%s/%d allow=%t override=%t reason=%q\n",
		live.Version, live.CommitUnix, target.Version, target.CommitUnix, allow, body.AllowDowngrade, reason)
	if allow || body.AllowDowngrade {
		return true
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":  "downgrade_refused",
		"live":   map[string]any{"version": live.Version, "commitUnix": live.CommitUnix},
		"target": map[string]any{"version": target.Version, "commitUnix": target.CommitUnix},
		"hint":   "pass allow_downgrade:true to force",
	})
	return false
}
