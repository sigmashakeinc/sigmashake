package fleetmanage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	updateKind            = "update"
	UpdatePendingFileName = "fleet-update-pending.json"
	updateStatusPath      = "/api/v1/agents/update-status"
	maxBoots              = 3
)

var (
	updateRunTimeout  = 10 * time.Minute
	updateDeadline    = 15 * time.Minute
	selfTestWindow    = 90 * time.Second
	selfTestStep      = 2 * time.Second
	updateRestartWait = 120 * time.Second
)

type HostInfo struct {
	Version   string
	ExecPath  string
	StartedAt time.Time
}

var hostInfo atomic.Pointer[HostInfo]

func SetHost(h HostInfo) { hostInfo.Store(&h) }

func currentHost() HostInfo {
	var h HostInfo
	if p := hostInfo.Load(); p != nil {
		h = *p
	}
	if h.ExecPath == "" {
		h.ExecPath, _ = os.Executable()
	}
	return h
}

var signingKeyCheck atomic.Pointer[func() bool]

func SetSigningKeyCheck(f func() bool) {
	if f == nil {
		signingKeyCheck.Store(nil)
		return
	}
	signingKeyCheck.Store(&f)
}

func signingKeyPresent() bool {
	if p := signingKeyCheck.Load(); p != nil {
		return (*p)()
	}
	return false
}

type RestartFunc func(ctx context.Context) error

var (
	restartMu   sync.Mutex
	restartFunc RestartFunc
)

func SetRestartFunc(f RestartFunc) {
	restartMu.Lock()
	restartFunc = f
	restartMu.Unlock()
}

func callRestart(ctx context.Context) error {
	restartMu.Lock()
	f := restartFunc
	restartMu.Unlock()
	if f == nil {
		return errors.New("restart_unsupported")
	}
	return f(ctx)
}

var (
	targetVersionRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z][0-9A-Za-z.-]*)?$`)
	semverRe        = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z][0-9A-Za-z.-]*)?(\+[0-9A-Za-z.-]+)?$`)
	gitSuffixRe     = regexp.MustCompile(`[-+.](g[0-9a-f]{7,40}|[0-9a-f]{7,40})$`)
	taskIDRe        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
)

type semver struct {
	major, minor, patch int
	pre                 []string
}

func parseSemver(v string) (semver, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return semver{}, false
	}
	var s semver
	s.major, _ = strconv.Atoi(m[1])
	s.minor, _ = strconv.Atoi(m[2])
	s.patch, _ = strconv.Atoi(m[3])
	if m[4] != "" {
		s.pre = strings.Split(m[4][1:], ".")
	}
	return s, true
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func compareSemver(a, b semver) int {
	if c := cmpInt(a.major, b.major); c != 0 {
		return c
	}
	if c := cmpInt(a.minor, b.minor); c != 0 {
		return c
	}
	if c := cmpInt(a.patch, b.patch); c != 0 {
		return c
	}
	return comparePre(a.pre, b.pre)
}

func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := comparePreIdent(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(a), len(b))
}

func comparePreIdent(x, y string) int {
	xn, xerr := strconv.Atoi(x)
	yn, yerr := strconv.Atoi(y)
	switch {
	case xerr == nil && yerr == nil:
		return cmpInt(xn, yn)
	case xerr == nil:
		return -1
	case yerr == nil:
		return 1
	}
	return strings.Compare(x, y)
}

func IsDevBuild(version string) bool {
	v := strings.TrimSpace(version)
	switch {
	case v == "" || v == "dev" || v == "unknown":
		return true
	case strings.Contains(v, "-dev") || strings.Contains(v, "+"):
		return true
	}
	if m := gitSuffixRe.FindStringSubmatch(v); m != nil {
		sha := m[1]
		if strings.HasPrefix(sha, "g") {
			return true
		}
		return strings.ContainsAny(sha, "abcdef")
	}
	return false
}

var installMethodMarkers = []struct {
	method string
	parts  []string
}{
	{"dev", []string{"/go-build", "/__debug_bin"}},
	{"homebrew", []string{"/cellar/", "/opt/homebrew/", "/linuxbrew/"}},
	{"npm", []string{"/node_modules/", "/.npm-global/", "/pnpm/", "/.yarn/"}},
	{"msi", []string{"/program files", "/windowsapps/"}},
	{"standalone", []string{"/.local/bin/", "/.sigmashake/bin/", "/programs/ssg/", "/usr/local/bin/"}},
}

func pathHasAny(p string, parts []string) bool {
	for _, part := range parts {
		if strings.Contains(p, part) {
			return true
		}
	}
	return false
}

func DetectInstallMethod(execPath string) string {
	p := strings.ToLower(strings.ReplaceAll(execPath, `\`, "/"))
	if p == "" {
		return "unknown"
	}
	for _, m := range installMethodMarkers {
		if pathHasAny(p, m.parts) {
			return m.method
		}
	}
	return "unknown"
}

type updateDirective struct {
	TaskID          string  `json:"task_id"`
	RolloutID       string  `json:"rollout_id"`
	AgentID         string  `json:"agent_id"`
	TargetVersion   string  `json:"target_version"`
	FloorVersion    *string `json:"floor_version"`
	TargetChannel   *string `json:"target_channel"`
	AllowDevReplace bool    `json:"allow_dev_replace"`
}

type updateDecision struct {
	Status string
	Detail string
}

func decideUpdate(running, installMethod string, d updateDirective, keyPresent bool) updateDecision {
	if !targetVersionRe.MatchString(d.TargetVersion) {
		return updateDecision{"failed", "bad_envelope"}
	}
	target, _ := parseSemver(d.TargetVersion)
	rv, runningOK := parseSemver(running)
	floor, floorOK := decideUpdateFloor(d)
	if !floorOK {
		return updateDecision{"failed", "bad_envelope"}
	}
	lowest := decideUpdateLowest(floor, rv, runningOK)
	if lowest != nil && compareSemver(target, *lowest) < 0 {
		return updateDecision{"skipped", "downgrade_refused"}
	}
	if runningOK && compareSemver(target, rv) == 0 {
		return updateDecision{"succeeded", "applied"}
	}
	if decideUpdateDev(running, installMethod, d) {
		return updateDecision{"skipped", "dev_build"}
	}
	if !keyPresent {
		return updateDecision{"failed", "signing_key_absent"}
	}
	return updateDecision{}
}

func decideUpdateFloor(d updateDirective) (floor *semver, ok bool) {
	if d.FloorVersion == nil || *d.FloorVersion == "" {
		return nil, true
	}
	f, valid := parseSemver(*d.FloorVersion)
	if !valid {
		return nil, false
	}
	return &f, true
}

func decideUpdateLowest(floor *semver, rv semver, runningOK bool) *semver {
	if runningOK && (floor == nil || compareSemver(rv, *floor) > 0) {
		r := rv
		return &r
	}
	return floor
}

func decideUpdateDev(running, installMethod string, d updateDirective) bool {
	return !d.AllowDevReplace && (IsDevBuild(running) || installMethod == "dev")
}

type UpdatePending struct {
	TaskID   string `json:"task_id"`
	From     string `json:"from"`
	To       string `json:"to"`
	PrevPath string `json:"prev_path"`
	Boots    int    `json:"boots"`
	Deadline int64  `json:"deadline"`
}

func pendingPath(dir string) string { return filepath.Join(dir, UpdatePendingFileName) }

func ReadUpdatePending(dir string) (*UpdatePending, error) {
	raw, err := readBounded(pendingPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p UpdatePending
	if err := json.Unmarshal(raw, &p); err != nil || !taskIDRe.MatchString(p.TaskID) {
		return nil, errors.New("fleetmanage: the update marker is not valid")
	}
	return &p, nil
}

func writeUpdatePending(dir string, p UpdatePending) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeFileAtomic(pendingPath(dir), append(raw, '\n'), 0o700)
}

func removeUpdatePending(dir string) { _ = os.Remove(pendingPath(dir)) }

type updateResult struct {
	FleetTask string `json:"fleet_task"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	From      string `json:"from"`
	To        string `json:"to"`
	Message   string `json:"message"`
}

func parseUpdateResult(out []byte) (updateResult, bool) {
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, `{"fleet_task"`) {
			continue
		}
		var r updateResult
		if json.Unmarshal([]byte(line), &r) == nil && r.FleetTask != "" {
			return r, true
		}
	}
	return updateResult{}, false
}

var runUpdateCommand = func(ctx context.Context, exe string, args []string, outPath string) (int, error) {
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return -1, err
	}
	defer f.Close()
	cmd := exec.CommandContext(ctx, exe, args...)
	winhide.Hide(cmd)
	cmd.Stdin = nil
	cmd.Stdout = f
	cmd.Stderr = f
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

type updateReconciler struct {
	mu       sync.Mutex
	env      *Env
	ctx      context.Context
	inflight string
	done     map[string]bool
	now      func() time.Time
	wg       sync.WaitGroup
}

func newUpdateReconciler() *updateReconciler {
	return &updateReconciler{now: time.Now, done: map[string]bool{}, ctx: context.Background()}
}

func init() { Register(newUpdateReconciler()) }

func NewUpdateReconciler() Reconciler { return newUpdateReconciler() }

func (r *updateReconciler) Kind() string { return updateKind }

func (r *updateReconciler) wait() { r.wg.Wait() }

func (r *updateReconciler) Report() json.RawMessage {
	r.mu.Lock()
	env := r.env
	inflight := r.inflight
	r.mu.Unlock()
	h := currentHost()
	method := DetectInstallMethod(h.ExecPath)
	version := strings.TrimSpace(h.Version)
	if version == "" {
		version = "unknown"
	}
	var pending any
	if inflight != "" {
		pending = inflight
	} else if env != nil {
		if p, err := ReadUpdatePending(env.StateDir); err == nil && p != nil {
			pending = p.TaskID
		}
	}
	raw, err := json.Marshal(map[string]any{
		"running_version": version,
		"install_method":  method,
		"dev_build":       IsDevBuild(h.Version) || method == "dev",
		"pending_task_id": pending,
	})
	if err != nil {
		return nil
	}
	return raw
}

func postStatus(ctx context.Context, env *Env, taskID, status, detail, msg, version string) (settled bool) {
	if env == nil || env.HTTP == nil {
		return false
	}
	message := msg
	if detail != "" {
		message = "detail=" + detail + "; " + msg
	}
	if len(message) > 500 {
		message = message[:500]
	}
	body := map[string]any{"task_id": taskID, "status": status, "message": message}
	if version != "" {
		body["ssg_version"] = version
	}
	code, _, err := env.HTTP.PostJSON(ctx, updateStatusPath, body)
	if err != nil {
		env.logf("manage: update: cannot post the status: %v", err)
		return false
	}
	return code/100 == 2 || (code/100 == 4 && code != 429 && code != 408)
}

func (r *updateReconciler) Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	if isJSONNull(desired) {
		return nil
	}
	var d struct {
		TaskID   string            `json:"task_id"`
		Envelope fleetsig.Envelope `json:"envelope"`
	}
	if err := json.Unmarshal(desired, &d); err != nil || !taskIDRe.MatchString(d.TaskID) {
		return fail("bad_desired")
	}
	if r.reconcileBusy(env, d.TaskID) {
		return nil
	}
	dir, err := r.reconcileVerify(ctx, env, d.TaskID, d.Envelope)
	if err != nil {
		return err
	}
	h := currentHost()
	method := DetectInstallMethod(h.ExecPath)
	dec := decideUpdate(h.Version, method, dir, signingKeyPresent())
	if dec.Status != "" {
		if postStatus(ctx, env, d.TaskID, dec.Status, dec.Detail, "no update done", h.Version) {
			r.done[d.TaskID] = true
		}
		return nil
	}
	r.inflight = d.TaskID
	r.wg.Add(1)
	go r.execute(env, dir, h)
	return nil
}

func (r *updateReconciler) reconcileBusy(env *Env, taskID string) bool {
	if r.inflight == taskID || r.done[taskID] {
		return true
	}
	if r.inflight != "" {
		return true
	}
	p, err := ReadUpdatePending(env.StateDir)
	return err == nil && p != nil
}

func (r *updateReconciler) reconcileVerify(ctx context.Context, env *Env, taskID string, envelope fleetsig.Envelope) (updateDirective, error) {
	var dir updateDirective
	agentID, orgID := env.Identity()
	payload, err := env.Trust.Verify(envelope, fleetsig.Expect{
		Kind: fleetsig.KindUpdateDirective, OrgID: orgID, AgentID: agentID, Now: r.now(),
	})
	if err != nil {
		code := fleetsig.CodeOf(err)
		if code == "" {
			code = fleetsig.CodeBadEnvelope
		}
		if postStatus(ctx, env, taskID, "failed", "bad_envelope", "verify: "+code, "") {
			r.done[taskID] = true
		}
		return dir, fail(code)
	}
	if json.Unmarshal(payload, &dir) != nil || dir.TaskID != taskID {
		if postStatus(ctx, env, taskID, "failed", "bad_envelope", "the task id differs", "") {
			r.done[taskID] = true
		}
		return dir, fail("bad_envelope")
	}
	return dir, nil
}

func (r *updateReconciler) finishTask(taskID string, terminal bool) {
	r.mu.Lock()
	r.inflight = ""
	if terminal {
		r.done[taskID] = true
	}
	r.mu.Unlock()
}

func (r *updateReconciler) execute(env *Env, d updateDirective, h HostInfo) {
	defer r.wg.Done()
	ctx, cancel := context.WithTimeout(r.rootCtx(), updateRunTimeout)
	defer cancel()
	terminal := false
	defer func() { r.finishTask(d.TaskID, terminal) }()
	defer func() {
		if p := recover(); p != nil {
			env.logf("manage: update panicked: %v", p)
			removeUpdatePending(env.StateDir)
		}
	}()

	postStatus(ctx, env, d.TaskID, "downloading", "", "download of "+d.TargetVersion+" started", h.Version)
	marker := UpdatePending{
		TaskID: d.TaskID, From: h.Version, To: d.TargetVersion,
		PrevPath: h.ExecPath + ".prev", Boots: 0,
		Deadline: r.now().Add(updateDeadline).UnixMilli(),
	}
	if err := writeUpdatePending(env.StateDir, marker); err != nil {
		terminal = postStatus(ctx, env, d.TaskID, "failed", "update_failed", "cannot write the update marker", h.Version)
		return
	}
	outPath := filepath.Join(env.StateDir, "fleet-update-"+strconv.FormatInt(r.now().UnixNano(), 36)+".log")
	defer os.Remove(outPath)
	if ok, term := r.executeCommand(ctx, env, d, h, outPath); !ok {
		terminal = term
		return
	}
	postStatus(ctx, env, d.TaskID, "applying", "downloaded", "the new binary is in place; restart follows", h.Version)

	if err := callRestart(ctx); err != nil {
		r.rollback(ctx, env, marker, h, "restart_failed")
		terminal = true
		return
	}
	select {
	case <-time.After(updateRestartWait):
		r.rollback(ctx, env, marker, h, "restart_timeout")
		terminal = true
	case <-ctx.Done():
	}
}

func (r *updateReconciler) executeCommand(ctx context.Context, env *Env, d updateDirective, h HostInfo, outPath string) (ok, terminal bool) {
	code, runErr := runUpdateCommand(ctx, h.ExecPath, updateSubprocessArgs(d), outPath)
	out, _ := os.ReadFile(outPath)
	res, haveRes := parseUpdateResult(out)
	if runErr == nil && code == 0 && haveRes && res.Status == "applied" {
		return true, false
	}
	removeUpdatePending(env.StateDir)
	detail, msg := updateFailureText(res, haveRes)
	return false, postStatus(ctx, env, d.TaskID, "failed", detail, msg, h.Version)
}

func updateFailureText(res updateResult, haveRes bool) (detail, msg string) {
	detail = "update_failed"
	msg = "the update command failed"
	if haveRes && res.Detail != "" && validDetail(res.Detail) {
		detail = res.Detail
	}
	if haveRes && res.Message != "" {
		msg = res.Message
	}
	return detail, msg
}

func updateSubprocessArgs(d updateDirective) []string {
	args := []string{"update", "--to", d.TargetVersion, "--fleet-task", d.TaskID, "--json",
		"--allow-dev-replace=" + strconv.FormatBool(d.AllowDevReplace)}
	if d.FloorVersion != nil && *d.FloorVersion != "" {
		args = append(args, "--floor="+*d.FloorVersion)
	}
	return args
}

func validDetail(s string) bool {
	switch s {
	case "downloaded", "applied", "downgrade_refused", "dev_build", "signing_key_absent",
		"rolled_back", "self_test_failed", "bad_envelope", "update_failed",
		"install_method_unsupported", "halted", "checksum_failed", "signature_failed":
		return true
	}
	return false
}

func (r *updateReconciler) rootCtx() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

func (r *updateReconciler) Start(ctx context.Context, env *Env) {
	r.mu.Lock()
	r.env = env
	r.ctx = ctx
	r.mu.Unlock()
	p, err := ReadUpdatePending(env.StateDir)
	if err != nil {
		env.logf("manage: update: marker ignored: %v", err)
		removeUpdatePending(env.StateDir)
		return
	}
	if p == nil {
		return
	}
	h := currentHost()
	if strings.TrimSpace(h.Version) != p.To {
		removeUpdatePending(env.StateDir)
		postStatus(ctx, env, p.TaskID, "failed", "self_test_failed", "the running version is "+h.Version+", not "+p.To, h.Version)
		return
	}
	p.Boots++
	if err := writeUpdatePending(env.StateDir, *p); err != nil {
		env.logf("manage: update: cannot count the start: %v", err)
	}
	marker := *p
	r.wg.Add(1)
	go r.startWatch(ctx, env, marker, h)
}

func (r *updateReconciler) startWatch(ctx context.Context, env *Env, marker UpdatePending, h HostInfo) {
	defer r.wg.Done()
	if marker.Boots >= maxBoots || r.now().UnixMilli() > marker.Deadline {
		r.rollback(ctx, env, marker, h, "self_test_failed")
		return
	}
	deadline := time.Now().Add(selfTestWindow)
	for {
		if selfTest(env) == nil {
			removeUpdatePending(env.StateDir)
			postStatus(ctx, env, marker.TaskID, "succeeded", "applied", "updated to "+h.Version, h.Version)
			return
		}
		if time.Now().After(deadline) {
			r.rollback(ctx, env, marker, h, "self_test_failed")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(selfTestStep):
		}
	}
}

func selfTest(env *Env) error {
	if env.DB == nil {
		return errors.New("no database")
	}
	if env.Probe == nil {
		return errors.New("no probe")
	}
	return env.Probe()
}

func (r *updateReconciler) rollback(ctx context.Context, env *Env, p UpdatePending, h HostInfo, reason string) {
	env.logf("manage: update: rollback (%s)", reason)
	exe := h.ExecPath
	if p.PrevPath == "" {
		removeUpdatePending(env.StateDir)
		postStatus(ctx, env, p.TaskID, "failed", "self_test_failed", reason+"; no previous binary to restore", h.Version)
		return
	}
	if err := restoreBinary(p.PrevPath, exe); err != nil {
		env.logf("manage: update: cannot restore the previous binary: %v", err)
		removeUpdatePending(env.StateDir)
		postStatus(ctx, env, p.TaskID, "failed", "self_test_failed", reason+"; the previous binary was not restored", h.Version)
		return
	}
	posted := false
	for i := 0; i < 3 && !posted; i++ {
		posted = postStatus(ctx, env, p.TaskID, "failed", "rolled_back", reason+"; restored "+p.From, p.From)
		if !posted {
			select {
			case <-ctx.Done():
				i = 3
			case <-time.After(time.Second):
			}
		}
	}
	removeUpdatePending(env.StateDir)
	if err := callRestart(ctx); err != nil {
		env.logf("manage: update: restart after rollback failed: %v", err)
	}
}

func restoreBinary(prev, exe string) error {
	tmp := exe + ".restore-" + strconv.Itoa(os.Getpid())
	if err := restoreBinaryStage(prev, tmp); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmp, 0o755)
	}
	return restoreBinaryPlace(tmp, exe)
}

func restoreBinaryStage(prev, tmp string) error {
	src, err := os.Open(prev)
	if err != nil {
		return err
	}
	defer src.Close()
	if fi, err := src.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return errors.New("the previous binary is not a regular file")
	}
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func restoreBinaryPlace(tmp, exe string) error {
	if err := os.Rename(tmp, exe); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		_ = os.Remove(tmp)
		return err
	}
	aside := exe + ".failed-" + strconv.Itoa(os.Getpid())
	if err := os.Rename(exe, aside); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(aside, exe)
		_ = os.Remove(tmp)
		return fmt.Errorf("cannot place the previous binary: %w", err)
	}
	return nil
}
