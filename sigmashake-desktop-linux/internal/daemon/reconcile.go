package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	reconcileMinActionInterval = 30 * time.Second
	reconcileWaitTimeout       = 10 * time.Second

	reconcileWaitPoll = 150 * time.Millisecond

	reconcileReexecWait = 30 * time.Second

	reconcileRefuseLogInterval = 10 * time.Minute
)

const allowDowngradeEnv = "SSG_ALLOW_DOWNGRADE"

const (
	ReconcileNone          = "none"
	ReconcileNoProbe       = "no-probe"
	ReconcileRateLimited   = "rate-limited"
	ReconcileReexecOK      = "reexec-ok"
	ReconcileRecycled      = "recycled"
	ReconcileReportForeign = "report-foreign"
	ReconcileConflict      = "conflict"
	ReconcileAuthDenied    = "auth-denied"
	ReconcileTransportFail = "transport-fail"
	ReconcileForeignPort   = "foreign-port"

	ReconcileDowngradeRefused = "downgrade-refused"
)

func Decide(live, target int64) (allow, bothUnknown bool) {
	switch {
	case live > 0 && target > 0:
		return target >= live, false
	case live > 0:
		return false, false
	default:
		return true, target == 0
	}
}

type BuildInfo struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	CommitUnix int64  `json:"commitUnix"`
}

func BundledBuildInfo(ssgPath string) BuildInfo {
	cmd := execCommandSeam(ssgPath, "--build-info")
	if cmd.Env == nil {
		cmd.Env = SsgEnv()
	} else {
		cmd.Env = append(cmd.Env, "SSG_DESKTOP=1", "SSG_DESKTOP_VARIANT=wails")
	}
	raw, err := cmd.Output()
	if err != nil {
		return BuildInfo{}
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var bi BuildInfo
		if json.Unmarshal([]byte(line), &bi) == nil && bi.CommitUnix > 0 {
			return bi
		}
	}
	return BuildInfo{}
}

type ReconcileOutcome struct {
	Action string
	Detail string
}

type Reconciler struct {
	mu sync.Mutex

	lastActionAt time.Time

	cachedPath       string
	cachedMtime      time.Time
	cachedSize       int64
	cachedVersion    string
	cachedCommitUnix int64

	lastRefuseLogAt time.Time

	recycleOwnChildFn func(h *Handles, ssgPath string, env []string, targetVersion string) ReconcileOutcome
}

func NewReconciler() *Reconciler {
	rc := &Reconciler{}
	rc.recycleOwnChildFn = rc.recycleOwnChild
	return rc
}

func (rc *Reconciler) bundledInfo(ssgPath string) (version string, commitUnix int64) {
	fi, statErr := os.Stat(ssgPath)
	if statErr != nil {
		return BundledSsgVersion(ssgPath), BundledBuildInfo(ssgPath).CommitUnix
	}
	mtime, size := fi.ModTime(), fi.Size()
	rc.mu.Lock()
	if rc.cachedPath == ssgPath && rc.cachedMtime.Equal(mtime) && rc.cachedSize == size && rc.cachedVersion != "" {
		v, cu := rc.cachedVersion, rc.cachedCommitUnix
		rc.mu.Unlock()
		return v, cu
	}
	rc.mu.Unlock()

	v := BundledSsgVersion(ssgPath)
	cu := BundledBuildInfo(ssgPath).CommitUnix
	if v != "" {
		rc.mu.Lock()
		rc.cachedPath, rc.cachedMtime, rc.cachedSize = ssgPath, mtime, size
		rc.cachedVersion, rc.cachedCommitUnix = v, cu
		rc.mu.Unlock()
	}
	return v, cu
}

func downgradeGuardOff() bool { return os.Getenv(allowDowngradeEnv) == "1" }

type serveIdentity struct {
	version    string
	pid        int
	supervisor string
	commitUnix int64
	ok         bool
}

func probeServeIdentity(port int, timeout time.Duration) serveIdentity {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return serveIdentity{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return serveIdentity{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return serveIdentity{}
	}
	var body struct {
		Version    string `json:"version"`
		Pid        int    `json:"pid"`
		Supervisor string `json:"supervisor"`
		CommitUnix int64  `json:"commitUnix"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return serveIdentity{}
	}
	return serveIdentity{version: body.Version, pid: body.Pid, supervisor: body.Supervisor, commitUnix: body.CommitUnix, ok: true}
}

func postReexec(port int, operationID, binaryPath string) (statusCode int, errCode string, err error) {
	payload, _ := json.Marshal(map[string]string{
		"operation_id": operationID,
		"binary_path":  binaryPath,
	})
	req, reqErr := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/api/internal/reexec", port),
		bytes.NewReader(payload))
	if reqErr != nil {
		return 0, "", reqErr
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := ReadDashboardToken(); tok != "" {
		req.Header.Set("X-SigmaShake-Token", tok)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, doErr := client.Do(req)
	if doErr != nil {
		return 0, "", doErr
	}
	defer resp.Body.Close()
	var eb struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&eb)
	return resp.StatusCode, eb.Error, nil
}

func waitForVersionMatch(port int, expected string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		id := probeServeIdentity(port, 1*time.Second)
		if id.ok && id.version == expected {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(reconcileWaitPoll)
	}
}

func waitForPidExit(pid int, timeout time.Duration) bool {
	if pid <= 0 {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		if !procDirExists(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return !procDirExists(pid)
		}
		time.Sleep(reconcileWaitPoll)
	}
}

func waitForPortRelease(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if isPortBindable(port) {
			return true
		}
		if time.Now().After(deadline) {
			return isPortBindable(port)
		}
		time.Sleep(reconcileWaitPoll)
	}
}

func spawnServe(ssgPath string, port int, env []string) (*exec.Cmd, error) {
	cmd := spawnCommandSeam(ssgPath, "serve", "--port", strconv.Itoa(port))
	kept, release := prepareSpawn(cmd, "serve")
	defer release()
	env = serveEnv(env)
	if kept {
		env = scrubKeptEnv(env)
	}
	applySpawnEnv(cmd, env)
	applySpawnDir(cmd)
	cmd.Stdin = nil
	if err := startOnOwnerThread(func() error { return cmd.Start() }); err != nil {
		return nil, spawnFailure("ssg serve", cmd, err)
	}
	afterSpawn(cmd, "serve", kept)
	superviseChild(cmd.Process.Pid)
	go func() {
		_ = cmd.Wait()
		flushChildLogs(cmd)
		forgetKept(cmd)
		logLine("serve exited")
	}()
	return cmd, nil
}

func (rc *Reconciler) guardDowngrade(port int, live serveIdentity, bundled string, bundledCommit int64) (ReconcileOutcome, bool) {
	if downgradeGuardOff() {
		return ReconcileOutcome{}, false
	}
	allow, bothUnknown := Decide(live.commitUnix, bundledCommit)
	if !allow {
		detail := fmt.Sprintf("downgrade refused on :%d: live v%s (commit %d) is newer than bundled v%s (commit %d, 0 = unknown); set %s=1 to override",
			port, live.version, live.commitUnix, bundled, bundledCommit, allowDowngradeEnv)
		rc.logRefusal(detail)
		return ReconcileOutcome{Action: ReconcileDowngradeRefused, Detail: detail}, true
	}
	if bothUnknown {
		rc.logRefusal(fmt.Sprintf("warning: no commit time for live v%s or bundled v%s on :%d — downgrade guard cannot compare", live.version, bundled, port))
	}
	return ReconcileOutcome{}, false
}

func (rc *Reconciler) conflictOutcome(port int, errCode string) ReconcileOutcome {
	if errCode == "downgrade_refused" {
		detail := fmt.Sprintf("reexec on :%d returned 409 downgrade_refused — no respawn fallback", port)
		rc.logRefusal(detail)
		return ReconcileOutcome{Action: ReconcileDowngradeRefused, Detail: detail}
	}
	detail := fmt.Sprintf("reexec on :%d returned 409 (operation in flight) — retrying next tick", port)
	logLine("reconcile: " + detail)
	return ReconcileOutcome{Action: ReconcileConflict, Detail: detail}
}

func reportForeign(port int, live serveIdentity) ReconcileOutcome {
	supervisorLabel := live.supervisor
	if supervisorLabel == "" {
		supervisorLabel = "not the Desktop"
	}
	detail := fmt.Sprintf("stale dashboard on %d (pid %d, version %s) owned by %s", port, live.pid, live.version, supervisorLabel)
	logLine("reconcile: " + detail)
	return ReconcileOutcome{Action: ReconcileReportForeign, Detail: detail}
}

func (rc *Reconciler) Reconcile(h *Handles, ssgPath string, env []string) ReconcileOutcome {
	p, early := rc.probeForReconcile(h, ssgPath)
	if early != nil {
		return *early
	}
	port, live, bundled := p.port, p.live, p.bundled

	if out, refused := rc.guardDowngrade(port, live, bundled, p.bundledCommit); refused {
		return out
	}

	if rc.actionRateLimited() {
		return ReconcileOutcome{Action: ReconcileRateLimited, Detail: "reconcile action rate-limited"}
	}

	isOwnChild := h.Server != nil && h.Server.Process != nil && h.Server.Process.Pid == live.pid

	if !isOwnChild {
		return reportForeign(port, live)
	}

	if refuseServe("no reexec request, no token sent", live.pid, port) {
		return ReconcileOutcome{
			Action: ReconcileReportForeign,
			Detail: fmt.Sprintf("the listener on :%d (pid %d) failed the identity proof — no request sent", port, live.pid),
		}
	}

	rc.mu.Lock()
	rc.lastActionAt = time.Now()
	rc.mu.Unlock()

	return rc.reexecOrRecycle(h, ssgPath, env, p)
}

type reconcileProbe struct {
	port          int
	live          serveIdentity
	bundled       string
	bundledCommit int64
}

func (rc *Reconciler) probeForReconcile(h *Handles, ssgPath string) (reconcileProbe, *ReconcileOutcome) {
	port := h.Port()
	if port == 0 {
		return reconcileProbe{}, &ReconcileOutcome{Action: ReconcileNoProbe, Detail: "no handles/port to reconcile"}
	}

	bundled, bundledCommit := rc.bundledInfo(ssgPath)
	if bundled == "" {
		return reconcileProbe{}, &ReconcileOutcome{Action: ReconcileNoProbe, Detail: "could not read the bundled ssg --version"}
	}

	live := probeServeIdentity(port, 2*time.Second)
	if !live.ok || live.pid <= 0 || live.version == "" {
		return reconcileProbe{}, &ReconcileOutcome{Action: ReconcileNoProbe, Detail: fmt.Sprintf("no live ssg health shape on :%d", port)}
	}

	if live.version == bundled {
		return reconcileProbe{}, &ReconcileOutcome{Action: ReconcileNone, Detail: fmt.Sprintf("ssg on :%d already v%s", port, bundled)}
	}
	return reconcileProbe{port: port, live: live, bundled: bundled, bundledCommit: bundledCommit}, nil
}

func (rc *Reconciler) actionRateLimited() bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return !rc.lastActionAt.IsZero() && time.Since(rc.lastActionAt) < reconcileMinActionInterval
}

func (rc *Reconciler) reexecOrRecycle(h *Handles, ssgPath string, env []string, p reconcileProbe) ReconcileOutcome {
	port, live, bundled := p.port, p.live, p.bundled
	opID := fmt.Sprintf("desktop-linux-reconcile-%d", time.Now().UnixNano())
	status, errCode, postErr := postReexec(port, opID, ssgPath)
	switch {
	case postErr != nil:
		detail := fmt.Sprintf("reexec POST to :%d failed: %v — leaving cohort alone this tick", port, postErr)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileTransportFail, Detail: detail}

	case status == http.StatusAccepted:
		if waitForVersionMatch(port, bundled, reconcileReexecWait) {
			detail := fmt.Sprintf("reexec accepted — ssg on :%d now v%s", port, bundled)
			logLine("reconcile: " + detail)
			return ReconcileOutcome{Action: ReconcileReexecOK, Detail: detail}
		}
		logLine(fmt.Sprintf("reconcile: reexec accepted (pid=%d) but version did not change within %s — recycling own child", live.pid, reconcileReexecWait))
		return rc.recycleOwnChildFn(h, ssgPath, env, bundled)

	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		logLine(fmt.Sprintf("reconcile: reexec on :%d returned %d (binary predates reexec) — recycling own child", port, status))
		return rc.recycleOwnChildFn(h, ssgPath, env, bundled)

	case status == http.StatusConflict:
		return rc.conflictOutcome(port, errCode)

	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		detail := fmt.Sprintf("reexec on :%d returned %d (auth) — leaving cohort alone", port, status)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileAuthDenied, Detail: detail}

	default:
		detail := fmt.Sprintf("reexec on :%d returned unexpected HTTP %d — leaving cohort alone", port, status)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileTransportFail, Detail: detail}
	}
}

func (rc *Reconciler) logRefusal(line string) {
	rc.mu.Lock()
	if !rc.lastRefuseLogAt.IsZero() && time.Since(rc.lastRefuseLogAt) < reconcileRefuseLogInterval {
		rc.mu.Unlock()
		return
	}
	rc.lastRefuseLogAt = time.Now()
	rc.mu.Unlock()
	logLine("reconcile: " + line)
}

func stopOwnChildForRecycle(h *Handles, port int) {
	pid := 0
	if h.Server != nil && h.Server.Process != nil {
		pid = h.Server.Process.Pid
	}
	if !refuseServe("no shutdown request, no token sent", pid, port) {
		shutdownOpID := fmt.Sprintf("desktop-linux-recycle-%d", time.Now().UnixNano())
		body, _ := json.Marshal(map[string]string{"operation_id": shutdownOpID})
		_ = PostDaemon(port, ReadDashboardToken(), "/api/internal/shutdown", bytes.NewReader(body))
	}
	if !waitForPidExit(pid, reconcileWaitTimeout) {
		if h.Server != nil && h.Server.Process != nil {
			_ = sendSigterm(h.Server.Process)
		}
		waitForPidExit(pid, reconcileWaitTimeout)
	}
	waitForPortRelease(port, reconcileWaitTimeout)
}

func (rc *Reconciler) recycleOwnChild(h *Handles, ssgPath string, env []string, targetVersion string) ReconcileOutcome {
	port := h.Port()
	stopOwnChildForRecycle(h, port)

	newCmd, err := spawnServeSeam(ssgPath, port, env)
	if err != nil {
		detail := fmt.Sprintf("recycle: respawn ssg serve on :%d failed: %v", port, err)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileTransportFail, Detail: detail}
	}
	if !waitForPort(port) {
		_ = newCmd.Process.Kill()
		detail := fmt.Sprintf("recycle: respawned ssg serve on :%d did not become ready in time", port)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileTransportFail, Detail: detail}
	}
	if why := serveOwnsPortSeam(newCmd.Process.Pid, port); why != "" {
		_ = newCmd.Process.Kill()
		h.InvalidatePort()
		detail := fmt.Sprintf("recycle: :%d answers, but the respawned ssg serve PID=%d does not own it (%s) — a foreign process holds the port; the dashboard port is cleared", port, newCmd.Process.Pid, why)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileForeignPort, Detail: detail}
	}
	h.Server = newCmd

	if waitForVersionMatch(port, targetVersion, reconcileWaitTimeout) {
		detail := fmt.Sprintf("recycled ssg serve on :%d — now v%s (pid %d)", port, targetVersion, newCmd.Process.Pid)
		logLine("reconcile: " + detail)
		return ReconcileOutcome{Action: ReconcileRecycled, Detail: detail}
	}
	detail := fmt.Sprintf("recycled ssg serve on :%d but its version still isn't v%s after waiting", port, targetVersion)
	logLine("reconcile: " + detail)
	return ReconcileOutcome{Action: ReconcileRecycled, Detail: detail}
}
