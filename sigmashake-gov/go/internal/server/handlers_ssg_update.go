package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/pathfix"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	ssgPhaseStarted     = "started"
	ssgPhaseOutput      = "output"
	ssgPhaseRestarting  = "restarting"
	ssgPhaseUnsupported = "unsupported"
	ssgPhaseDone        = "done"
	ssgPhaseError       = "error"
	ssgPhaseFailed      = "failed"
)

type ssgUpdateEvent struct {
	Phase       string `json:"phase"`
	Line        string `json:"line,omitempty"`
	HowToUpdate string `json:"howToUpdate,omitempty"`
	ExitCode    *int   `json:"exitCode,omitempty"`
}

type ssgUpdateJob struct {
	mu          sync.Mutex
	id          string
	buffer      []ssgUpdateEvent
	subscribers map[*ssgUpdateSubscriber]struct{}
	done        bool
	exitCode    *int
	startedAt   int64
}

type ssgUpdateSubscriber struct {
	ch chan ssgUpdateEvent
}

var (
	ssgApplyMu   sync.Mutex
	ssgActiveJob *ssgUpdateJob
	ssgJobsMu    sync.Mutex
	ssgJobs      = make(map[string]*ssgUpdateJob)
)

func ssgUpdatePublish(j *ssgUpdateJob, ev ssgUpdateEvent) {
	j.mu.Lock()
	j.buffer = append(j.buffer, ev)
	subs := make([]*ssgUpdateSubscriber, 0, len(j.subscribers))
	for s := range j.subscribers {
		subs = append(subs, s)
	}
	j.mu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- ev:
		default:
		}
	}
}

func ssgApplyTerminalEvent(code int, method, latest, installed string) ssgUpdateEvent {
	c := code
	if code != 0 {
		return ssgUpdateEvent{
			Phase:    ssgPhaseError,
			Line:     fmt.Sprintf("ssg update exited with code %d", code),
			ExitCode: &c,
		}
	}
	if latest != "" && installed != "" && semverGT(latest, installed) {
		return ssgUpdateEvent{
			Phase: ssgPhaseFailed,
			Line: fmt.Sprintf(
				"Update did not complete: the platform binary is still %s "+
					"(latest is %s). The coordinator package updated but the "+
					"platform binary did not. Recover manually: %s install -g %s@%s --force",
				installed, latest, method, ssgPlatformPkg(), latest),
			ExitCode: &c,
		}
	}
	return ssgUpdateEvent{Phase: ssgPhaseDone, ExitCode: &c}
}

func ssgApplyExactTargetTerminalEvent(code int, target, installed string) ssgUpdateEvent {
	c := code
	if code != 0 {
		return ssgUpdateEvent{
			Phase:    ssgPhaseError,
			Line:     fmt.Sprintf("ssg rollback exited with code %d", code),
			ExitCode: &c,
		}
	}
	if target != "" && installed != "" && installed != target {
		return ssgUpdateEvent{
			Phase: ssgPhaseFailed,
			Line: fmt.Sprintf(
				"Rollback did not complete: the platform binary is still %s "+
					"(target is %s). Recover manually: %s",
				installed, target, ssgHowToRollback(ssgUpdateDetectInstallMethod(), target)),
			ExitCode: &c,
		}
	}
	return ssgUpdateEvent{Phase: ssgPhaseDone, ExitCode: &c}
}

var ssgUpdateExecutable = os.Executable

func ssgUpdateDetectInstallMethod() string {
	execPath, err := ssgUpdateExecutable()
	if err != nil {
		execPath = ""
	}
	return ssgInstallMethodFromPath(execPath)
}

func ssgInstallMethodFromPath(execPath string) string {
	if strings.Contains(strings.ToLower(execPath), `\windowsapps\`) {
		return "store"
	}
	for _, m := range ssgInstallMarkers {
		if ssgPathHasAny(execPath, m.markers) {
			return m.method
		}
	}
	if strings.Contains(execPath, "node_modules") && strings.Contains(execPath, "bin") {
		return "npm"
	}
	if strings.Contains(execPath, "/.local/bin/") {
		return "standalone"
	}
	if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(execPath), `\programs\ssg\`) {
		return "standalone"
	}
	return "unknown"
}

var ssgInstallMarkers = []struct {
	method  string
	markers []string
}{
	{"brew", []string{"/Cellar/", "/opt/homebrew/", "/home/linuxbrew/"}},
	{"pip", []string{"/site-packages/"}},
	{"pnpm", []string{"/.local/share/pnpm/", "/Library/pnpm/", `\pnpm\`, "/pnpm-global/"}},
	{"yarn", []string{"/.yarn/bin/", "/.yarn/global/", "/.config/yarn/global/", `\Yarn\bin\`, `\Yarn\Data\global\`}},
	{"npm", []string{"/.npm-global/", `\.npm-global\`, "/npm/bin/", `\npm\node_modules\`}},
}

func ssgPathHasAny(execPath string, markers []string) bool {
	for _, m := range markers {
		if strings.Contains(execPath, m) {
			return true
		}
	}
	return false
}

func ssgUpdatePlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return runtime.GOOS
	}
}

func ssgUpdateArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	default:
		return runtime.GOARCH
	}
}

func ssgPlatformPkg() string {
	return fmt.Sprintf("@sigmashake/ssg-%s-%s", ssgUpdatePlatform(), ssgUpdateArch())
}

func ssgReadPkgJSONVersion(pkgDir string) string {
	raw, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	return m.Version
}

func ssgResolveNpmGlobalBin() string {
	cmd := exec.Command(pathfix.Resolve("npm"), "prefix", "-g")
	pathfix.ApplyChildEnv(cmd)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	prefix := strings.TrimSpace(string(out))
	if prefix == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return prefix
	}
	return filepath.Join(prefix, "bin")
}

func ssgResolvePnpmGlobalBin() string {
	cmd := exec.Command(pathfix.Resolve("pnpm"), "bin", "-g")
	pathfix.ApplyChildEnv(cmd)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func ssgResolveYarnGlobalBin() string {
	cmd := exec.Command(pathfix.Resolve("yarn"), "global", "bin")
	pathfix.ApplyChildEnv(cmd)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func ssgResolveNewBinary(method string) string {
	var dir string
	switch method {
	case "npm":
		dir = ssgResolveNpmGlobalBin()
	case "pnpm":
		dir = ssgResolvePnpmGlobalBin()
	case "yarn":
		dir = ssgResolveYarnGlobalBin()
	}
	if dir == "" {
		return ""
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	candidate := filepath.Join(dir, "ssg"+ext)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

func ssgCoordinatorRootFromLauncher(launcherPath string) string {
	real, err := filepath.EvalSymlinks(launcherPath)
	if err != nil {
		return ""
	}
	return filepath.Clean(filepath.Join(filepath.Dir(real), ".."))
}

func ssgReadInstalledPlatformVersionFromLauncher(launcherPath, platformPkg string) string {
	root := ssgCoordinatorRootFromLauncher(launcherPath)
	if root == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(root, "node_modules", platformPkg),
		filepath.Join(filepath.Dir(filepath.Dir(root)), platformPkg),
	}
	best := ""
	for _, dir := range candidates {
		v := ssgReadPkgJSONVersion(dir)
		if v == "" {
			continue
		}
		if best == "" || semverGT(v, best) {
			best = v
		}
	}
	return best
}

func ssgReadInstalledPlatformVersion(method string) string {
	launcher := ssgResolveNewBinary(method)
	if launcher == "" {
		return ""
	}
	return ssgReadInstalledPlatformVersionFromLauncher(launcher, ssgPlatformPkg())
}

func ssgApplySupported(method string) bool {
	switch method {
	case "npm", "pnpm", "yarn", "standalone":
		return true
	}
	return false
}

const storeHowToUpdate = "Updates are delivered automatically through the Microsoft Store."

func ssgHowToUpdate(method string) string {
	switch method {
	case "store":
		return storeHowToUpdate
	case "brew":
		return "brew upgrade ssg"
	case "pip":
		return "pip install --upgrade ssg"
	default:
		return "Download the latest installer from " + ssgInstallShURL + "\n" +
			"  (SigmaShake Desktop users: update via the installer)"
	}
}

func ssgHowToRollback(method, target string) string {
	if !ssgRollbackTargetRe().MatchString(target) {
		return "Choose an exact ssg version such as 1.0.7."
	}
	switch method {
	case "store":
		return storeHowToUpdate
	case "pip":
		return "pip install --force-reinstall ssg==" + target
	case "brew":
		return "Homebrew cannot safely roll back from the dashboard. Install a pinned CLI from " + ssgInstallShURL + "."
	default:
		return "Download the installer from " + ssgInstallShURL + " and run it with --version " + target
	}
}

var ssgRollbackTargetRe = lazyRe(`^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$`)

type ssgUpdateStatusPayload struct { //goperf:ignore GP001 wire key order
	CurrentVersion  string        `json:"currentVersion"`
	LatestVersion   string        `json:"latestVersion"`
	UpdateAvailable bool          `json:"updateAvailable"`
	InstallMethod   string        `json:"installMethod"`
	ApplySupported  bool          `json:"applySupported"`
	Channel         string        `json:"channel"`
	HowToUpdate     string        `json:"howToUpdate,omitempty"`
	Notice          *UpdateNotice `json:"notice,omitempty"`
}

func ssgReadChannel() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "stable"
	}
	raw, err := os.ReadFile(home + "/.sigmashake/channel.json")
	if err != nil {
		return "stable"
	}
	var parsed struct {
		Channel string `json:"channel"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "stable"
	}
	if parsed.Channel == "stable" || parsed.Channel == "unstable" {
		return parsed.Channel
	}
	return "stable"
}

func (r *Router) registerSsgUpdate() {
	r.mux.HandleFunc("GET /api/update/status", r.handleSsgUpdateStatus)
	r.mux.HandleFunc("POST /api/update/check", r.handleSsgUpdateCheck)
	r.mux.HandleFunc("POST /api/update/apply", r.handleSsgUpdateApply)
	r.mux.HandleFunc("POST /api/update/rollback", r.handleSsgUpdateRollback)
	r.mux.HandleFunc("GET /api/update/apply/{jobId}/stream", r.handleSsgUpdateApplyStream)
}

func (r *Router) handleSsgUpdateStatus(w http.ResponseWriter, req *http.Request) {
	if r.isStoreManaged() {
		writeJSON(w, http.StatusOK, ssgUpdateStatusPayload{
			CurrentVersion:  r.version,
			LatestVersion:   "",
			UpdateAvailable: false,
			InstallMethod:   "store",
			ApplySupported:  false,
			Channel:         ssgReadChannel(),
			HowToUpdate:     storeHowToUpdate,
			Notice:          currentUpdateNotice(),
		})
		return
	}

	r.updateCheckMu.Lock()
	latest := r.updateCheckLatest
	r.updateCheckMu.Unlock()

	method := ssgUpdateDetectInstallMethod()
	supported := ssgApplySupported(method)
	available := updateOffered(latest, r.version)
	channel := ssgReadChannel()

	payload := ssgUpdateStatusPayload{
		CurrentVersion:  r.version,
		LatestVersion:   latest,
		UpdateAvailable: available,
		InstallMethod:   method,
		ApplySupported:  supported,
		Channel:         channel,
		Notice:          currentUpdateNotice(),
	}
	if !supported && method != "" {
		payload.HowToUpdate = ssgHowToUpdate(method)
	}
	writeJSON(w, http.StatusOK, payload)
}

func (r *Router) handleSsgUpdateCheck(w http.ResponseWriter, req *http.Request) {
	if r.isStoreManaged() {
		writeJSON(w, http.StatusOK, ssgUpdateStatusPayload{
			CurrentVersion:  r.version,
			LatestVersion:   "",
			UpdateAvailable: false,
			InstallMethod:   "store",
			ApplySupported:  false,
			Channel:         ssgReadChannel(),
			HowToUpdate:     storeHowToUpdate,
			Notice:          currentUpdateNotice(),
		})
		return
	}

	r.updateCheckMu.Lock()
	r.updateCheckCheckedAt = time.Time{}
	r.updateCheckMu.Unlock()

	r.triggerUpdateCheck()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		r.updateCheckMu.Lock()
		checkedAt := r.updateCheckCheckedAt
		r.updateCheckMu.Unlock()
		if !checkedAt.IsZero() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	r.updateCheckMu.Lock()
	latest := r.updateCheckLatest
	r.updateCheckMu.Unlock()

	method := ssgUpdateDetectInstallMethod()
	supported := ssgApplySupported(method)
	available := updateOffered(latest, r.version)
	channel := ssgReadChannel()

	payload := ssgUpdateStatusPayload{
		CurrentVersion:  r.version,
		LatestVersion:   latest,
		UpdateAvailable: available,
		InstallMethod:   method,
		ApplySupported:  supported,
		Channel:         channel,
		Notice:          currentUpdateNotice(),
	}
	if !supported && method != "" {
		payload.HowToUpdate = ssgHowToUpdate(method)
	}
	writeJSON(w, http.StatusOK, payload)
}

func (r *Router) handleSsgUpdateApply(w http.ResponseWriter, req *http.Request) {
	r.handleSsgUpdateApplyTarget(w, req, "")
}

type ssgRollbackRequest struct {
	Version string `json:"version"`
}

func (r *Router) handleSsgUpdateRollback(w http.ResponseWriter, req *http.Request) {
	var body ssgRollbackRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid rollback request")
		return
	}
	target := strings.TrimSpace(body.Version)
	if !ssgRollbackTargetRe().MatchString(target) {
		writeError(w, http.StatusBadRequest, "version must be an exact semver, for example 1.0.7")
		return
	}
	if target == r.version {
		writeError(w, http.StatusBadRequest, "target version is already running")
		return
	}
	r.handleSsgUpdateApplyTarget(w, req, target)
}

func (r *Router) handleSsgUpdateApplyTarget(w http.ResponseWriter, req *http.Request, targetVersion string) {
	method := ssgUpdateDetectInstallMethod()
	supported := ssgApplySupported(method)

	if r.isStoreManaged() {
		method = "store"
		supported = false
	}

	job, claimed := ssgUpdateClaimJob()
	if !claimed {
		writeError(w, http.StatusConflict, "an update is already in progress")
		return
	}
	jobID := job.id

	ssgJobsMu.Lock()
	ssgJobs[jobID] = job
	ssgJobsMu.Unlock()

	if !supported {
		go ssgUpdateRunUnsupportedJob(job, method, targetVersion)
		writeJSON(w, http.StatusOK, map[string]string{"jobId": jobID})
		return
	}

	cmd, stdoutPipe, stderrPipe, errMsg := ssgUpdateSpawnChild(targetVersion)
	if errMsg != "" {
		ssgUpdateFailStart(job, errMsg)
		writeError(w, http.StatusInternalServerError, errMsg)
		return
	}

	ssgUpdatePublish(job, ssgUpdateEvent{Phase: ssgPhaseStarted})

	go r.ssgUpdateWatchChild(job, cmd, stdoutPipe, stderrPipe, method, targetVersion)

	writeJSON(w, http.StatusOK, map[string]string{"jobId": jobID})
}

func ssgUpdateClaimJob() (*ssgUpdateJob, bool) {
	ssgApplyMu.Lock()
	defer ssgApplyMu.Unlock()
	if ssgActiveJob != nil {
		ssgActiveJob.mu.Lock()
		alreadyDone := ssgActiveJob.done
		ssgActiveJob.mu.Unlock()
		if !alreadyDone {
			return nil, false
		}
	}

	job := &ssgUpdateJob{
		id:          wsrunNewUUID(),
		buffer:      make([]ssgUpdateEvent, 0, 64),
		subscribers: make(map[*ssgUpdateSubscriber]struct{}),
		done:        false,
		exitCode:    nil,
		startedAt:   time.Now().UnixMilli(),
	}
	ssgActiveJob = job
	return job, true
}

func ssgUpdateRunUnsupportedJob(job *ssgUpdateJob, method, targetVersion string) {
	howTo := ssgHowToUpdate(method)
	if targetVersion != "" {
		howTo = ssgHowToRollback(method, targetVersion)
	}
	ssgUpdatePublish(job, ssgUpdateEvent{
		Phase:       ssgPhaseUnsupported,
		HowToUpdate: howTo,
	})
	code := 0
	subs := ssgUpdateMarkDone(job, code)
	ssgUpdateFinishJob(job, ssgUpdateEvent{Phase: ssgPhaseDone, ExitCode: &code}, subs)
}

func ssgUpdateMarkDone(job *ssgUpdateJob, code int) []*ssgUpdateSubscriber {
	job.mu.Lock()
	job.done = true
	c := code
	job.exitCode = &c
	subs := make([]*ssgUpdateSubscriber, 0, len(job.subscribers))
	for s := range job.subscribers {
		subs = append(subs, s)
	}
	job.mu.Unlock()
	return subs
}

func ssgUpdateFinishJob(job *ssgUpdateJob, doneEv ssgUpdateEvent, subs []*ssgUpdateSubscriber) {
	job.mu.Lock()
	job.buffer = append(job.buffer, doneEv)
	job.mu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- doneEv:
		default:
		}
	}

	ssgApplyMu.Lock()
	if ssgActiveJob == job {
		ssgActiveJob = nil
	}
	ssgApplyMu.Unlock()

	jobID := job.id
	time.AfterFunc(60*time.Second, func() {
		ssgJobsMu.Lock()
		delete(ssgJobs, jobID)
		ssgJobsMu.Unlock()
	})
}

func ssgUpdateFailStart(job *ssgUpdateJob, errMsg string) {
	code := 1
	subs := ssgUpdateMarkDone(job, code)
	ssgUpdateFinishJob(job, ssgUpdateEvent{Phase: ssgPhaseError, Line: errMsg, ExitCode: &code}, subs)
}

func ssgUpdateSpawnChild(targetVersion string) (*exec.Cmd, io.ReadCloser, io.ReadCloser, string) {
	selfPath, err := ssgUpdateExecutable()
	if err != nil {
		return nil, nil, nil, "cannot resolve executable path: " + err.Error()
	}

	args := []string{"update"}
	if targetVersion != "" {
		args = append(args, "--target", targetVersion)
	}
	cmd := exec.Command(selfPath, args...)
	pathfix.ApplyChildEnv(cmd)
	winhide.Hide(cmd)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, "stdout pipe: " + err.Error()
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, nil, "stderr pipe: " + err.Error()
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, "start update: " + err.Error()
	}
	return cmd, stdoutPipe, stderrPipe, ""
}

func (r *Router) ssgUpdateWatchChild(job *ssgUpdateJob, cmd *exec.Cmd, stdoutPipe, stderrPipe io.ReadCloser, method, targetVersion string) {
	var wg sync.WaitGroup
	wg.Add(2)
	go ssgUpdatePumpLines(job, stdoutPipe, &wg)
	go ssgUpdatePumpLines(job, stderrPipe, &wg)
	wg.Wait()

	code := ssgUpdateExitCode(cmd.Wait())
	subs := ssgUpdateMarkDone(job, code)
	ssgUpdateFinishJob(job, r.ssgUpdateChildTerminalEvent(code, method, targetVersion), subs)
}

func ssgUpdatePumpLines(job *ssgUpdateJob, rc io.ReadCloser, wg *sync.WaitGroup) {
	defer wg.Done()
	scanner := bufio.NewScanner(rc)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "Restarting ssg dashboard") ||
			strings.Contains(line, "Dashboard restarted") {
			ssgUpdatePublish(job, ssgUpdateEvent{
				Phase: ssgPhaseRestarting,
				Line:  line,
			})
			continue
		}
		ssgUpdatePublish(job, ssgUpdateEvent{
			Phase: ssgPhaseOutput,
			Line:  line,
		})
	}
}

func ssgUpdateExitCode(waitErr error) int {
	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		return exitErr.ExitCode()
	}
	if waitErr != nil {
		return 1
	}
	return 0
}

func (r *Router) ssgUpdateChildTerminalEvent(code int, method, targetVersion string) ssgUpdateEvent {
	var latest, installed string
	if code == 0 && (method == "npm" || method == "pnpm" || method == "yarn") {
		r.updateCheckMu.Lock()
		latest = r.updateCheckLatest
		r.updateCheckMu.Unlock()
		installed = ssgReadInstalledPlatformVersion(method)
	}
	doneEv := ssgApplyTerminalEvent(code, method, latest, installed)
	if targetVersion != "" {
		doneEv = ssgApplyExactTargetTerminalEvent(code, targetVersion, installed)
	}
	return doneEv
}

func (r *Router) handleSsgUpdateApplyStream(w http.ResponseWriter, req *http.Request) {
	jobID := req.PathValue("jobId")
	ssgJobsMu.Lock()
	job, found := ssgJobs[jobID]
	ssgJobsMu.Unlock()
	if !found {
		writeError(w, http.StatusNotFound, "unknown job")
		return
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	job.mu.Lock()
	replay := make([]ssgUpdateEvent, len(job.buffer))
	copy(replay, job.buffer)
	alreadyDone := job.done
	var sub *ssgUpdateSubscriber
	if !alreadyDone {
		sub = &ssgUpdateSubscriber{ch: make(chan ssgUpdateEvent, 256)}
		job.subscribers[sub] = struct{}{}
	}
	job.mu.Unlock()

	ssgUpdateStreamFrames(w, fl, req, replay, alreadyDone, sub)

	if sub != nil {
		job.mu.Lock()
		delete(job.subscribers, sub)
		job.mu.Unlock()
	}
}

func ssgUpdateStreamFrames(w http.ResponseWriter, fl http.Flusher, req *http.Request, replay []ssgUpdateEvent, alreadyDone bool, sub *ssgUpdateSubscriber) {
	for _, ev := range replay {
		if err := ssgUpdateWriteSSEEvent(w, ev); err != nil {
			return
		}
	}
	fl.Flush()

	if alreadyDone {
		return
	}
	ssgUpdateTailFrames(w, fl, req, sub)
}

func ssgUpdateTailFrames(w http.ResponseWriter, fl http.Flusher, req *http.Request, sub *ssgUpdateSubscriber) {
	for {
		select {
		case <-req.Context().Done():
			return
		case ev, open := <-sub.ch:
			if !open {
				return
			}
			if err := ssgUpdateWriteSSEEvent(w, ev); err != nil {
				return
			}
			fl.Flush()
			if ssgUpdatePhaseEndsStream(ev.Phase) {
				return
			}
		}
	}
}

func ssgUpdatePhaseEndsStream(phase string) bool {
	return phase == ssgPhaseDone || phase == ssgPhaseError ||
		phase == ssgPhaseFailed || phase == ssgPhaseUnsupported ||
		phase == ssgPhaseRestarting
}

func ssgUpdateWriteSSEEvent(w http.ResponseWriter, ev ssgUpdateEvent) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err
}
