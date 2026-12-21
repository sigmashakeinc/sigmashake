package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

type updateApplyInput struct {
	goos          string
	healthVersion string
	targetVersion string
	parentKind    string

	healthPID          int
	pidfilePID         int
	pidfileCmdlinePort int

	healthLive   bool
	pidfileAlive bool
}

type updateApplyDecision struct {
	action      string
	message     string
	exitNonZero bool
}

const (
	updateApplyActionNone                = "none"
	updateApplyActionReexec              = "reexec"
	updateApplyActionReportSupervisor    = "report-supervisor"
	updateApplyActionReportOrphan        = "report-orphan"
	updateApplyActionReportNonCanonical  = "report-noncanonical"
	updateApplyActionSigtermRespawn      = "sigterm-respawn"
	updateApplyActionKillRespawn         = "kill-respawn"
	updateApplyActionReportWindowsManual = "report-windows-manual"
)

const updateApplyReexecReadyMargin = server.ReexecReadyMargin

const updateApplyVerifyTimeoutDefault = server.ReexecSelfCheckTimeout + updateApplyReexecReadyMargin

var (
	updateApplyVerifyTimeout      = updateApplyVerifyTimeoutDefault
	updateApplyVerifyPollInterval = 150 * time.Millisecond
)

var updateApplyTargetPort = serveDefaultPort

var updateApplyGOOS = runtime.GOOS

func updateApplyPlan(in updateApplyInput) updateApplyDecision {
	if in.pidfilePID == 0 || !in.pidfileAlive {
		return updateApplyDecision{action: updateApplyActionNone}
	}

	if in.healthLive && in.targetVersion != "" && in.healthVersion == in.targetVersion {
		return updateApplyDecision{
			action: updateApplyActionNone,
			message: fmt.Sprintf(
				"[ssg] dashboard already on %s (pid %d) — nothing to apply",
				in.healthVersion, in.healthPID),
		}
	}

	if in.healthLive {
		return updateApplyPlanLive(in)
	}
	return updateApplyPlanNoHealth(in)
}

func updateApplyPlanLive(in updateApplyInput) updateApplyDecision {
	if in.healthPID != in.pidfilePID {
		return updateApplyDecision{
			action: updateApplyActionNone,
			message: "[ssg] serve PID file does not match loopback /api/health pid — " +
				"skipping restart (cannot reexec; live serve PID does not match).",
		}
	}

	if in.goos == "windows" {
		return updateApplyPlanWindowsLive(in)
	}

	return updateApplyDecision{
		action:  updateApplyActionReexec,
		message: "[ssg] Restarting ssg dashboard with updated binary...",
	}
}

func updateApplyPlanWindowsLive(in updateApplyInput) updateApplyDecision {
	if in.parentKind != "" {
		return updateApplyDecision{
			action: updateApplyActionReportSupervisor,
			message: fmt.Sprintf(
				"[ssg] live dashboard %s on 127.0.0.1:5599 cannot reexec (Windows has no reexec); "+
					"supervisor %s must recycle it onto %s — not restarted, no PTYs touched",
				updateOrUnknown(in.healthVersion), in.parentKind, in.targetVersion),
			exitNonZero: true,
		}
	}
	return updateApplyDecision{
		action:      updateApplyActionReportWindowsManual,
		message:     "[ssg] cannot live-replace on Windows; stop and restart ssg serve yourself — not restarted",
		exitNonZero: true,
	}
}

func updateApplyPlanNoHealth(in updateApplyInput) updateApplyDecision {
	if in.pidfileCmdlinePort != 0 && in.pidfileCmdlinePort != serveDefaultPort {
		return updateApplyDecision{
			action: updateApplyActionReportNonCanonical,
			message: fmt.Sprintf(
				"[ssg] serve pid %d runs on non-canonical port %d; 5599 not live — not applied; "+
					"supervisor %s must recycle it onto 5599",
				in.pidfilePID, in.pidfileCmdlinePort, updateApplySupervisorLabel(in.parentKind)),
			exitNonZero: true,
		}
	}

	if in.parentKind != "" {
		return updateApplyDecision{
			action: updateApplyActionReportSupervisor,
			message: fmt.Sprintf(
				"[ssg] no live dashboard on 127.0.0.1:5599; supervisor %s must recycle pid %d onto %s — "+
					"not restarted, no PTYs touched",
				in.parentKind, in.pidfilePID, in.targetVersion),
			exitNonZero: true,
		}
	}

	if in.goos == "windows" {
		return updateApplyDecision{
			action: updateApplyActionKillRespawn,
			message: fmt.Sprintf(
				"[ssg] no live dashboard on 127.0.0.1:5599; restarting pidfile serve pid %d (unsupervised)",
				in.pidfilePID),
		}
	}
	return updateApplyDecision{
		action: updateApplyActionSigtermRespawn,
		message: fmt.Sprintf(
			"[ssg] no live dashboard on 127.0.0.1:5599; restarting pidfile serve pid %d (unsupervised) — "+
				"open PTYs will die",
			in.pidfilePID),
	}
}

func updateApplySupervisorLabel(parentKind string) string {
	if parentKind == "" {
		return "none"
	}
	return parentKind
}

type updateApplyReexecFailureInput struct {
	oldVersion    string
	pid           int
	parentKind    string
	targetVersion string
	statusCode    int
	hint          string
}

func updateApplyReexecFailure(in updateApplyReexecFailureInput) updateApplyDecision {
	codeDesc := "unreachable"
	if in.statusCode > 0 {
		codeDesc = strconv.Itoa(in.statusCode)
	}
	hintSuffix := ""
	if in.statusCode == http.StatusNotImplemented && in.hint != "" {
		hintSuffix = " — " + in.hint
	}
	if in.parentKind != "" {
		return updateApplyDecision{
			action: updateApplyActionReportSupervisor,
			message: fmt.Sprintf(
				"[ssg] live dashboard %s on 127.0.0.1:5599 cannot reexec (HTTP %s); "+
					"supervisor %s must recycle it onto %s — not restarted, no PTYs touched%s",
				updateOrUnknown(in.oldVersion), codeDesc, in.parentKind, in.targetVersion, hintSuffix),
			exitNonZero: true,
		}
	}
	return updateApplyDecision{
		action: updateApplyActionReportOrphan,
		message: fmt.Sprintf(
			"[ssg] live dashboard %s on 127.0.0.1:5599 (pid %d, no supervisor) cannot reexec; "+
				"not killed — SigmaShake Desktop recycles it on launch, or restart it yourself%s",
			updateOrUnknown(in.oldVersion), in.pid, hintSuffix),
		exitNonZero: true,
	}
}

func updateApplyReexecOutcome(oldVersion, targetVersion string, finalPID int, bootID, finalVersion string, matched bool) updateApplyDecision {
	if matched {
		return updateApplyDecision{
			action: "reexec-success",
			message: fmt.Sprintf(
				"[ssg] dashboard live-replaced via reexec: %s → %s (pid %d, boot %s)",
				updateOrUnknown(oldVersion), targetVersion, finalPID, bootID),
		}
	}
	shown := finalVersion
	if shown == "" {
		shown = updateOrUnknown(oldVersion)
	}
	return updateApplyDecision{
		action: "reexec-timeout",
		message: fmt.Sprintf(
			"[ssg] reexec accepted but 127.0.0.1:5599 still reports %s after %s — not applied",
			shown, updateApplyVerifyTimeout),
		exitNonZero: true,
	}
}

func updateApplyRespawnOutcome(newPID int, targetVersion, finalVersion string, finalLive, matched bool) updateApplyDecision {
	if matched {
		return updateApplyDecision{
			action:  "respawn-success",
			message: fmt.Sprintf("[ssg] dashboard restarted: %s (pid %d)", targetVersion, newPID),
		}
	}
	shown := finalVersion
	if !finalLive || shown == "" {
		shown = "nothing"
	}
	return updateApplyDecision{
		action: "respawn-unverified",
		message: fmt.Sprintf(
			"[ssg] respawned pid %d but 127.0.0.1:5599 reports %s — not verified",
			newPID, shown),
		exitNonZero: true,
	}
}

func updateApplySupervisorDisplay(token string) string {
	switch token {
	case "":
		return ""
	case "systemd-user":
		return "systemd --user " + updateServeSystemdUnitName
	case "desktop-mac":
		return "SigmaShake Desktop (macOS DaemonSupervisor)"
	case "desktop-windows":
		return "SigmaShake Desktop (Windows DaemonManager)"
	case "desktop-linux":
		return "SigmaShake Desktop (Linux DaemonSupervisor)"
	case "launchd":
		return "launchd"
	default:
		return token
	}
}

var updateDetectSupervisorFn = updateDetectSupervisor

func updateResolveParentKind(goos, healthSupervisor string, pid int) string {
	if healthSupervisor != "" {
		return updateApplySupervisorDisplay(healthSupervisor)
	}
	if goos == "windows" {
		return ""
	}
	return updateDetectSupervisorFn(pid)
}

func updateDetectSupervisor(pid int) string { return lifecycle.DetectSupervisor(pid) }

func updateSystemdUnitActiveForPID(pid int) bool { return lifecycle.SystemdUnitActiveForPID(pid) }

func updateProcessParentComm(pid int) (ppid int, comm string) {
	return lifecycle.ProcessParentComm(pid)
}

var updatePidfileCmdlinePortFn = updateSeamPidfileCmdlinePort

func updateSeamPidfileCmdlinePort(pid int) int {
	if runtime.GOOS != "linux" {
		return 0
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return 0
	}
	args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	for i, a := range args {
		if a == "--port" && i+1 < len(args) {
			if p, perr := strconv.Atoi(args[i+1]); perr == nil {
				return p
			}
		}
		if v, ok := strings.CutPrefix(a, "--port="); ok {
			if p, perr := strconv.Atoi(v); perr == nil {
				return p
			}
		}
	}
	return 0
}

type updateServeHealthInfo struct {
	pid        int
	version    string
	supervisor string
	bootID     string
}

func updateProbeServeHealth(port int) (updateServeHealthInfo, bool) {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return updateServeHealthInfo{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return updateServeHealthInfo{}, false
	}
	var body struct {
		PID         int    `json:"pid"`
		Version     string `json:"version"`
		Supervisor  string `json:"supervisor"`
		ServeBootID string `json:"serveBootId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return updateServeHealthInfo{}, false
	}
	if body.PID <= 0 {
		return updateServeHealthInfo{}, false
	}
	return updateServeHealthInfo{
		pid:        body.PID,
		version:    body.Version,
		supervisor: body.Supervisor,
		bootID:     body.ServeBootID,
	}, true
}

var updateReexecStatusCodeRe = lazyRe(`returned HTTP (\d+)`)

func updateReexecStatusCodeFromCaveat(caveat string) int {
	m := updateReexecStatusCodeRe().FindStringSubmatch(caveat)
	if m == nil {
		return 0
	}
	code, _ := strconv.Atoi(m[1])
	return code
}

var updateReexecHintRe = lazyRe(`(?s)returned HTTP 501 \(reexec_unsupported: (.+)\)$`)

const updateReexecHintMaxRunes = 200

func updateReexecHintFromCaveat(caveat string) string {
	m := updateReexecHintRe().FindStringSubmatch(caveat)
	if m == nil {
		return ""
	}
	return updateSanitizeHint(m[1])
}

func updateSanitizeHint(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > updateReexecHintMaxRunes {
		r = r[:updateReexecHintMaxRunes]
	}
	return string(r)
}

func updateRestartServeIfRunning(newBinaryPath, knownTargetVersion string) error {
	updateRepairServeSystemdUnit(newBinaryPath)

	pidfilePID := updateReadServePidfilePID()
	pidfileAlive := pidfilePID != 0 && procAlive(pidfilePID)

	spawnPath := newBinaryPath
	if spawnPath == "" {
		spawnPath = updateExecPath()
	}
	targetVersion := updateStandaloneVersionProbe(spawnPath)
	if targetVersion == "" {
		targetVersion = knownTargetVersion
	}

	health, healthLive := updateProbeServeHealth(updateApplyTargetPort)

	var parentKind string
	cmdlinePort := 0
	if pidfileAlive {
		parentKind, cmdlinePort = updateApplyParentInfo(pidfilePID, health, healthLive)
	}

	decision := updateApplyPlan(updateApplyInput{
		goos:               updateApplyGOOS,
		healthLive:         healthLive,
		healthPID:          health.pid,
		healthVersion:      health.version,
		pidfilePID:         pidfilePID,
		pidfileAlive:       pidfileAlive,
		pidfileCmdlinePort: cmdlinePort,
		targetVersion:      targetVersion,
		parentKind:         parentKind,
	})

	if healthLive && updateSchedulerMustRecord(decision) {
		updateRecordPendingRestart(targetVersion, health.pid, parentKind)
	}

	switch decision.action {
	case updateApplyActionReexec:
		return updateApplyDoReexec(decision, health, targetVersion, parentKind, spawnPath)
	case updateApplyActionSigtermRespawn, updateApplyActionKillRespawn:
		return updateApplyDoRespawn(decision, pidfilePID, spawnPath, targetVersion, decision.action == updateApplyActionKillRespawn)
	default:
		return updateApplyReport(decision)
	}
}

func updateReadServePidfilePID() int {
	raw, err := os.ReadFile(updateServePidPath())
	if err != nil {
		return 0
	}
	p, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if perr != nil {
		return 0
	}
	return p
}

func updateApplyParentInfo(pidfilePID int, health updateServeHealthInfo, healthLive bool) (parentKind string, cmdlinePort int) {
	basisPID := pidfilePID
	supervisorHint := ""
	if healthLive {
		basisPID = health.pid
		supervisorHint = health.supervisor
	}
	parentKind = updateResolveParentKind(runtime.GOOS, supervisorHint, basisPID)
	if !healthLive {
		cmdlinePort = updatePidfileCmdlinePortFn(pidfilePID)
	}
	return parentKind, cmdlinePort
}

func updateSchedulerMustRecord(decision updateApplyDecision) bool {
	return os.Getenv("SSG_UPDATE_INVOKED_BY") == "scheduler" &&
		(decision.action == updateApplyActionReportWindowsManual ||
			decision.action == updateApplyActionReportSupervisor)
}

func updateRecordReexecPending(targetVersion string, servePID int, supervisor string) {
	if os.Getenv("SSG_UPDATE_INVOKED_BY") != "scheduler" {
		return
	}
	updateRecordPendingRestart(targetVersion, servePID, supervisor)
}

func updateApplyReport(decision updateApplyDecision) error {
	if decision.message != "" {
		fmt.Fprintln(os.Stderr, decision.message)
	}
	if decision.exitNonZero {
		return excSilentErr{}
	}
	return nil
}

func updateApplyDoReexec(decision updateApplyDecision, health updateServeHealthInfo, targetVersion, parentKind, spawnPath string) error {
	fmt.Fprintln(os.Stderr, decision.message)

	opID := fmt.Sprintf("update-reexec-%d", time.Now().UnixNano())
	ok, caveat := requestServeReexec(updateApplyTargetPort, opID, spawnPath)
	if !ok {
		failure := updateApplyReexecFailure(updateApplyReexecFailureInput{
			oldVersion:    health.version,
			pid:           health.pid,
			parentKind:    parentKind,
			targetVersion: targetVersion,
			statusCode:    updateReexecStatusCodeFromCaveat(caveat),
			hint:          updateReexecHintFromCaveat(caveat),
		})
		updateRecordReexecPending(targetVersion, health.pid, parentKind)
		return updateApplyReport(failure)
	}

	final, finalOK := updateApplyAwaitTarget(targetVersion)
	matched := updateApplyHealthMatches(final, finalOK, targetVersion)
	outcome := updateApplyReexecOutcome(health.version, targetVersion, final.pid, final.bootID, final.version, matched)
	if matched {
		updateClearPendingRestart()
	} else {
		pid := health.pid
		if finalOK && final.pid > 0 {
			pid = final.pid
		}
		updateRecordReexecPending(targetVersion, pid, parentKind)
	}
	return updateApplyReport(outcome)
}

func updateApplyHealthMatches(final updateServeHealthInfo, finalOK bool, targetVersion string) bool {
	return finalOK && targetVersion != "" && final.version == targetVersion
}

func updateApplyAwaitTarget(targetVersion string) (final updateServeHealthInfo, finalOK bool) {
	deadline := time.Now().Add(updateApplyVerifyTimeout)
	for time.Now().Before(deadline) {
		final, finalOK = updateProbeServeHealth(updateApplyTargetPort)
		if updateApplyHealthMatches(final, finalOK, targetVersion) {
			break
		}
		time.Sleep(updateApplyVerifyPollInterval)
	}
	return final, finalOK
}

func updateApplyDoRespawn(decision updateApplyDecision, pid int, spawnPath, targetVersion string, useKill bool) error {
	fmt.Fprintln(os.Stderr, decision.message)

	newPID := updateApplyKillAndRespawnFn(pid, spawnPath, useKill)

	deadline := time.Now().Add(updateApplyVerifyTimeout)
	var final updateServeHealthInfo
	var finalOK bool
	for time.Now().Before(deadline) {
		final, finalOK = updateProbeServeHealth(updateApplyTargetPort)
		if finalOK && targetVersion != "" && final.version == targetVersion {
			break
		}
		time.Sleep(updateApplyVerifyPollInterval)
	}
	matched := finalOK && targetVersion != "" && final.version == targetVersion
	outcome := updateApplyRespawnOutcome(newPID, targetVersion, final.version, finalOK, matched)
	return updateApplyReport(outcome)
}

var updateApplyKillAndRespawnFn = updateApplyKillAndRespawn

func updateApplyKillAndRespawn(pid int, spawnPath string, useKill bool) int {
	if p, perr := os.FindProcess(pid); perr == nil {
		if useKill {
			_ = p.Kill()
		} else {
			_ = p.Signal(syscall.SIGTERM)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !procAlive(pid) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	logPath := filepath.Join(config.Home(), ".sigmashake", "serve.log")
	serveTightenLogMode(logPath, func(line string) { fmt.Fprintln(os.Stderr, line) })
	logFile, lerr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	respawn := exec.Command(spawnPath, "serve")
	respawn.Env = append(os.Environ(), "SSG_NO_BROWSER=1")
	winhide.Hide(respawn)
	if lerr == nil {
		respawn.Stdout = logFile
		respawn.Stderr = logFile
		defer logFile.Close()
	}
	respawn.Stdin = nil
	serveDetach(respawn)
	newPID := 0
	if respawn.Start() == nil {
		newPID = respawn.Process.Pid
		_ = respawn.Process.Release()
	}
	return newPID
}
