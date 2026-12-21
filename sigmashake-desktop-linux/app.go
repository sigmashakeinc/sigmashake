package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-desktop/internal/agenttoggles"
	"github.com/sigmashakeinc/ssg-desktop/internal/attention"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/execsub"
	"github.com/sigmashakeinc/ssg-desktop/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-desktop/internal/prefs"
	"github.com/sigmashakeinc/ssg-desktop/internal/shellguard"
	"github.com/sigmashakeinc/ssg-desktop/internal/shellrpc"
	"github.com/sigmashakeinc/ssg-desktop/internal/shutdown"
	"github.com/sigmashakeinc/ssg-desktop/internal/telemetry"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"github.com/sigmashakeinc/ssg-desktop/internal/update"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/sigmashakeinc/ssg-desktop/internal/window"
	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"sigmashake.com/ssfw/generated/ssfw"
)

const windowStateID = "dashboard"

type SetupStatus struct {
	Status  string  `json:"status"`
	Stage   string  `json:"stage,omitempty"`
	Message string  `json:"message,omitempty"`
	Percent float64 `json:"percent,omitempty"`
	Bytes   int64   `json:"bytes,omitempty"`
	Total   *int64  `json:"total,omitempty"`
}

type AgentMetaDto struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Vendor      string `json:"vendor"`
	Tagline     string `json:"tagline"`
	Accent      string `json:"accent"`
	Glyph       string `json:"glyph"`
	Recommended bool   `json:"recommended,omitempty"`
	Detected    bool   `json:"detected"`
	Healthy     bool   `json:"healthy"`
}

type WizardState struct {
	Profile         *string `json:"profile"`
	Agent           *string `json:"agent"`
	AuthCompleted   *bool   `json:"authCompleted"`
	SetupCompleted  bool    `json:"setupCompleted"`
	TermsAccepted   *bool   `json:"termsAccepted"`
	TermsVersion    *string `json:"termsVersion"`
	TermsAcceptedAt *string `json:"termsAcceptedAt"`
	DataHome        *string `json:"dataHome"`
}

type HubRulesetDto struct {
	ID            string              `json:"id"`
	Title         string              `json:"title"`
	Author        string              `json:"author"`
	Technologies  []string            `json:"technologies"`
	RuleCount     int                 `json:"ruleCount"`
	DownloadCount int                 `json:"downloadCount"`
	Categories    *[]HubCategoryCount `json:"categories,omitempty"`
}

type HubCategoryCount struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

type WizardMcpServerToggle struct {
	Enabled    bool     `json:"enabled"`
	ToolGroups []string `json:"toolGroups"`
}

type WizardResolvedAgentToggles struct {
	Hooks map[string]bool                  `json:"hooks"`
	Mcp   map[string]WizardMcpServerToggle `json:"mcp"`
}

type WizardAgentTogglesCatalog struct {
	Hooks             []WizardHookSpec    `json:"hooks"`
	Mcp               []WizardMcpSpec     `json:"mcp"`
	HookApplicability map[string][]string `json:"hookApplicability"`
	McpApplicability  map[string][]string `json:"mcpApplicability"`
}

type WizardHookSpec struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	WhyNeeded   string `json:"whyNeeded,omitempty"`
	Impact      string `json:"impact,omitempty"`
	Metric      string `json:"metric,omitempty"`
}

type WizardMcpSpec struct {
	ID         string               `json:"id"`
	Label      string               `json:"label"`
	ToolGroups []WizardMcpToolGroup `json:"toolGroups"`
	WhyNeeded  string               `json:"whyNeeded,omitempty"`
	Impact     string               `json:"impact,omitempty"`
	Metric     string               `json:"metric,omitempty"`
}

type WizardMcpToolGroup struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type WizardInitPlan struct {
	Cwd      string                     `json:"cwd"`
	Files    json.RawMessage            `json:"files"`
	Adapters json.RawMessage            `json:"adapters"`
	Extra    map[string]json.RawMessage `json:"-"`
}

type DesktopHostInfo struct {
	//goperf:ignore GP001 the JSON wire field order is fixed
	Platform           string  `json:"platform"`
	Glass              bool    `json:"glass"`
	ReduceTransparency bool    `json:"reduceTransparency"`
	Opacity            float64 `json:"opacity"`
	OpacityLive        bool    `json:"opacityLive"`
}

type App struct {
	ctx context.Context

	handles atomic.Pointer[daemon.Handles]

	currentStatus *SetupStatus

	pendingNavMu      sync.Mutex
	pendingNavigation string

	pendingFileOpens []string

	ssgPath string

	closeModeLine string

	trayState *tray.State

	updater *update.Updater

	pendingArgs []string

	dockBadge dockBadge

	ssgUpdateNotified string

	termsAcceptedThisSession bool

	wizardContinue sync.WaitGroup

	reconciler *daemon.Reconciler

	hostInfo   DesktopHostInfo
	hostInfoMu sync.Mutex

	bridge ssfwState

	guard *shellguard.Guard

	stopWake atomic.Pointer[context.CancelFunc]

	runCtx atomic.Pointer[context.Context]

	shutdownDone shutdown.Done
}

func NewApp(pendingArgs []string) *App {
	return &App{
		pendingArgs: pendingArgs,
		reconciler:  daemon.NewReconciler(),
	}
}

func (a *App) currentHandles() *daemon.Handles {
	return a.handles.Load()
}

func (a *App) setHandles(h *daemon.Handles) {
	a.handles.Store(h)
}

func (a *App) logCloseMode() {
	if a.closeModeLine != "" {
		daemon.LogLinePublic(a.closeModeLine)
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.runCtx.Store(&ctx)
	a.logCloseMode()
	a.wireShellRPC()

	telemetry.Init(Version)

	if f, ok := window.LoadFrame(windowStateID); ok {
		a.restoreWindowFrame(f)
	}

	go pollWindowFrame(a.ctx)

	for _, arg := range a.pendingArgs {
		if rp, ok := launchArgRulesPath(arg); ok {
			if p, err := filepath.Abs(rp); err == nil {
				a.pendingFileOpens = append(a.pendingFileOpens, p)
			}
		}
	}

	noteLaunchLink(a.pendingArgs)

	if !daemon.AcquireSingleInstanceLock() {
		a.forwardAndQuit()
		return
	}
	a.startFocusIPC()

	if a.trayState != nil {
		tray.Run(a.ctx, a.trayState)
	}

	startCaptureResponder(a.ctx)

	go a.checkDuplicateInstalls(currentDupDeps())

	fn, lg := ensureFileAssoc, wireLog
	go registerFileAssocWith(fn, lg)

	refresh := pathRefresh
	go refreshPathRegistration(refresh, lg)

	a.startShellGuard()

	go a.runStartupSequence()
}

func (a *App) domReady(ctx context.Context) {
	if a.currentStatus != nil {
		a.emitSetupStatus(ctx, *a.currentStatus)
	}
	if url := a.takePendingNavigation(); url != "" {
		a.replayNavigate(ctx, url)
	}

	wireExternalLinks()

	wireGuard()

	wireDevtools(webview.DevtoolsAllowed(os.Getenv, Version))

	wireMicPermission()

	webview.SetGPUAccelLogger(daemon.LogLinePublic)
	webview.SetGPUAccelReadbackHook(a.refreshGPUAccelNote)

	wireHardwareAccel()

	wireFullscreen()

	wireDownloads()

	injectDownloadShim(ctx)

}

func (a *App) shutdown(ctx context.Context) {
	defer a.shutdownDone.Close()

	if stop := a.stopWake.Load(); stop != nil {
		(*stop)()
	}

	lastWindowFrameMu.Lock()
	f, ok := lastWindowFrame, lastWindowFrameOK
	lastWindowFrameMu.Unlock()
	if ok {
		window.FlushFrame(windowStateID, f)
	}

	telemetry.Close(ctx)

	daemon.EnsureStopped(a.currentHandles())
	daemon.ReleaseSingleInstanceLock()
	if a.trayState != nil {
		a.trayState.Remove()
	}
	if a.dockBadge != nil {
		a.dockBadge.Close()
	}
}

func (a *App) runStartupSequence() {
	a.emitStatus(SetupStatus{Status: "resolving"})

	ssgPath, err := resolveSsgBinary()
	if err != nil || ssgPath == "" {
		a.emitStatus(SetupStatus{
			Status: "error",
			Stage:  "ssg-not-found",
			Message: "ssg engine not found. Install it with the installer:\n" +
				"  curl -fsSL https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh | sh\n" +
				"Or download a build from the releases page:\n" +
				"  https://github.com/sigmashakeinc/sigmashake/releases\n" +
				"Then relaunch SigmaShake Desktop. You can also set $SSG_BIN, or place the\n" +
				"binary at ~/.sigmashake/bin/ssg. Docs: https://docs.sigmashake.com/install-linux",
		})
		return
	}
	a.ssgPath = ssgPath

	ws, _ := daemon.LoadWizardState()
	if !ws.SetupCompleted {
		a.navigate("/wizard/")
		return
	}

	a.proceedPastWizard("")
}

func (a *App) proceedPastWizard(path string) {
	if !a.lifecycleGateAllows() {
		return
	}

	a.emitStatus(SetupStatus{Status: "starting-daemon"})
	restoreGovernedFolder()
	a.seedKeepSessions()
	handles, startErr := daemonStart(a.ssgPath, daemon.SsgEnv())
	if startErr != nil {
		telemetry.Emit(telemetry.NewEvent(telemetry.DaemonUnhealthy, Version, 0, false))
		a.emitStatus(SetupStatus{
			Status:  "error",
			Stage:   "daemon-spawn-failed",
			Message: startErr.Error(),
		})
		return
	}
	a.setHandles(handles)
	if handles.Adopted {
		telemetry.Emit(telemetry.NewEvent(telemetry.DaemonAdopted, Version, 0, true))
	} else {
		telemetry.Emit(telemetry.NewEvent(telemetry.DaemonSpawned, Version, 0, true))
	}

	webview.SetDashboardOrigin(fmt.Sprintf("http://127.0.0.1:%d", handles.DashboardPort))

	a.armShellBridge(handles.DashboardPort)

	a.emitStatus(SetupStatus{Status: "ready"})
	time.Sleep(startupReadyDelay)

	a.openMainDashboard(path)

	a.startBackgroundServices(handles)

	a.flushPendingFileOpens()

	startPluginChildren(a.ssgPath, daemon.SsgEnv())
}

func (a *App) lifecycleGateAllows() bool {
	lifecycleRead := lifecycleReadForAdoptSpawn()
	if lifecycleRead.MayAdoptOrSpawn() {
		return true
	}
	daemon.LogSecurityEvent("lifecycle_rejected", "warn", map[string]string{
		"stage":  "lifecycle-marker-blocked",
		"reason": lifecycleRead.Message(),
	})
	a.emitStatus(SetupStatus{
		Status:  "error",
		Stage:   "lifecycle-marker-blocked",
		Message: lifecycleRead.Message(),
	})
	return false
}

func (a *App) startBackgroundServices(handles *daemon.Handles) {
	a.updater = update.NewUpdater(a.ctx, winopts.LiveDashboard{}, a.ssgPath, Version, func(version string) {
		if a.trayState != nil {
			a.trayState.SetUpdateReady(version)
		}
	})
	wireUpdaterToken(a.updater)
	a.updater.SetNoticeHandler(a.showNotice)
	startBuiltinNotice(a)
	go startUpdater(a.updater)

	if a.trayState != nil {
		a.trayState.UpdateHandles(handles)
	} else {
		a.trayState = tray.NewState(a.ctx, trayActions{app: a}, handles)
		a.trayState.Rebuild()
	}

	go runProtectionPoller(a, a.ctx)

	go runAttentionPoller(a, a.ctx)

	go runTerminalExecWatcher(a, a.ctx)

	if a.trayState != nil {
		p, _ := prefs.Load()
		a.trayState.SetGPUAccelEnabled(strings.EqualFold(p.GPUAccel, "on"))
		a.refreshGPUAccelNote()
		if keepSessionsAvailable() {
			a.syncKeepSessionsRow()
		}
		op, _ := winopts.ResolveWindowOpacity(os.Getenv, p.WindowOpacity)
		a.hostInfoMu.Lock()
		live := a.hostInfo.OpacityLive
		a.hostInfoMu.Unlock()
		a.trayState.SetWindowOpacityLive(live)
		a.trayState.SetWindowOpacity(op)
	}
}

var windowPollInterval = 2 * time.Second

var (
	lastWindowFrameMu sync.Mutex
	lastWindowFrame   window.Frame
	lastWindowFrameOK bool
)

func pollWindowFrame(ctx context.Context) {
	ticker := time.NewTicker(windowPollInterval)
	defer ticker.Stop()
	var last window.Frame
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			x, y := windowGetPosition(ctx)
			w, h := windowGetSize(ctx)
			f := window.Frame{X: x, Y: y, Width: w, Height: h}
			lastWindowFrameMu.Lock()
			lastWindowFrame = f
			lastWindowFrameOK = true
			lastWindowFrameMu.Unlock()
			if f != last {
				window.SaveFrame(windowStateID, f)
				last = f
			}
		}
	}
}

var protectionPollInterval = 30 * time.Second

var sidecarDownRestartThreshold = 2

var restartSidecarInProgress atomic.Bool

func (a *App) restartSidecarIfDown(staleHandles *daemon.Handles) {
	if !restartSidecarInProgress.CompareAndSwap(false, true) {
		return
	}
	defer restartSidecarInProgress.Store(false)
	a.restartSidecarLocked(staleHandles)
}

func (a *App) restartSidecarLocked(staleHandles *daemon.Handles) {
	daemon.LogLinePublic(fmt.Sprintf(
		"mid-session watchdog: ssg serve on :%d is down (no /healthz answer, or its child does not own the port) — attempting restart",
		staleHandles.DashboardPort))

	newHandles, err := daemonStart(a.ssgPath, daemon.SsgEnv())
	if err != nil {
		daemon.LogLinePublic(fmt.Sprintf("mid-session watchdog: restart failed: %v", err))
		return
	}

	a.useHandles(newHandles)
	daemon.LogLinePublic(fmt.Sprintf(
		"mid-session watchdog: restarted — new ssg serve on :%d (adopted=%v)",
		newHandles.DashboardPort, newHandles.Adopted))
	if newHandles.Port() != 0 {
		a.openMainDashboard("")
	}
}

var windowReloadApp = runtime.WindowReloadApp

func (a *App) handleReconcileOutcome(h *daemon.Handles, o daemon.ReconcileOutcome) bool {
	if o.Action != daemon.ReconcileForeignPort {
		return false
	}
	a.restartAfterForeignPort(h)
	return true
}

func (a *App) restartAfterForeignPort(h *daemon.Handles) {
	if !restartSidecarInProgress.CompareAndSwap(false, true) {
		return
	}
	defer restartSidecarInProgress.Store(false)
	h.InvalidatePort()
	winopts.SetLiveDashboardPort(0)
	a.leaveDashboardOrigin()
	a.restartSidecarLocked(h)
}

func (a *App) leaveDashboardOrigin() {
	a.setPendingNavigation("")
	a.setPage("")
	a.emitStatus(SetupStatus{Status: "starting-daemon", Message: "Reconnecting to ssg…"})
	if a.ctx != nil {
		windowReloadApp(a.ctx)
	}
}

func reconcileLogDue(lastRefused *string, action, line string) bool {
	if action != daemon.ReconcileDowngradeRefused {
		*lastRefused = ""
		return true
	}
	if *lastRefused == line {
		return false
	}
	*lastRefused = line
	return true
}

func logReconcileOutcome(lastRefused *string, o daemon.ReconcileOutcome) {
	line := fmt.Sprintf("reconcile: %s — %s", o.Action, o.Detail)
	if reconcileLogDue(lastRefused, o.Action, line) {
		daemon.LogLinePublic(line)
	}
}

func (a *App) pollProtectionHealth(ctx context.Context) {
	if ctx == nil {
		return
	}
	var st protectionPollState

	a.probeProtectionOnce(&st)

	ticker := time.NewTicker(protectionPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.probeProtectionOnce(&st)
		}
	}
}

type protectionPollState struct {
	lastNotifiedEventAt    int64
	lastMemNotifiedEventAt int64
	consecutiveDown        int
	lastRefusedLine        string
}

func (a *App) probeProtectionOnce(st *protectionPollState) {
	h := a.currentHandles()
	if h == nil || a.trayState == nil {
		return
	}

	a.watchSidecar(st, h)

	status, memStatus := daemon.ProbeProtectionHealth(h.Port(), 3*time.Second)
	a.trayState.SetProtectionStatus(status)
	a.trayState.SetMemoryProtectionStatus(memStatus)

	outcome := a.reconciler.Reconcile(h, a.ssgPath, daemon.SsgEnv())
	logReconcileOutcome(&st.lastRefusedLine, outcome)
	if a.handleReconcileOutcome(h, outcome) {
		st.consecutiveDown = 0
		return
	}

	a.notifyNewTampers(st, status, memStatus)

	a.trayState.SetSsgUpdate(status.SsgUpdateAvailable, status.SsgLatestVersion)
	if status.SsgUpdateAvailable && status.SsgLatestVersion != "" &&
		status.SsgLatestVersion != a.ssgUpdateNotified {
		a.ssgUpdateNotified = status.SsgLatestVersion
		a.notifySsgUpdate(status.SsgLatestVersion)
	}
}

func (a *App) watchSidecar(st *protectionPollState, h *daemon.Handles) {
	if !restartSidecarInProgress.Load() && daemon.ForeignOwnsPort(h) {
		a.restartAfterForeignPort(h)
		st.consecutiveDown = 0
		return
	}
	if daemon.IsAlive(h) {
		st.consecutiveDown = 0
		return
	}
	st.consecutiveDown++
	if st.consecutiveDown >= sidecarDownRestartThreshold {
		a.restartSidecarIfDown(h)
		st.consecutiveDown = 0
	}
}

func (a *App) notifyNewTampers(st *protectionPollState, status daemon.ProtectionStatus, memStatus daemon.MemoryProtectionStatus) {
	if status.IsTamper() && status.LastEventAt > st.lastNotifiedEventAt {
		st.lastNotifiedEventAt = status.LastEventAt
		a.notifyConfigTamper(status)
	}
	if memStatus.IsTamper() && memStatus.LastEventAt > st.lastMemNotifiedEventAt {
		st.lastMemNotifiedEventAt = memStatus.LastEventAt
		a.notifyMemoryTamper(memStatus)
	}
}

func (a *App) notifyConfigTamper(status daemon.ProtectionStatus) {
	if a.ctx == nil {
		return
	}
	const (
		title = "SigmaShake"
		body  = "AI-agent config tamper detected - open the dashboard to review"
	)
	daemon.LogLinePublic(fmt.Sprintf("configguard: tamper detected (eventAt=%d, criticalOpen=%d) - notifying",
		status.LastEventAt, status.DriftCriticalOpen))
	n := notification{id: fmt.Sprintf("config-tamper-%d", status.LastEventAt), title: title, body: body, route: "/config-guard"}
	a.emitContract(a.ctx, ssfw.EventConfigTamper, n.tamper(int64(status.LastEventAt)))
}

func (a *App) notifyMemoryTamper(status daemon.MemoryProtectionStatus) {
	if a.ctx == nil {
		return
	}
	const (
		title = "SigmaShake"
		body  = "AI-agent memory tamper detected - open the dashboard to review"
	)
	daemon.LogLinePublic(fmt.Sprintf("memoryguard: tamper detected (eventAt=%d, criticalOpen=%d) - notifying",
		status.LastEventAt, status.DriftCriticalOpen))
	n := notification{id: fmt.Sprintf("memory-tamper-%d", status.LastEventAt), title: title, body: body, route: "/memory-guard"}
	a.emitContract(a.ctx, ssfw.EventMemoryTamper, ssfw.MemoryTamperPayload(n.tamper(int64(status.LastEventAt))))
}

func (a *App) runAttentionPoller(ctx context.Context) {
	if ctx == nil {
		return
	}
	h := a.currentHandles()
	if h == nil {
		return
	}
	port := 0

	notifier := attention.MultiNotifier{
		a.newToastNotifier(),
		&appNotifier{app: a},
	}

	var counter attention.PendingCountSetter
	if a.trayState != nil {
		a.dockBadge = newDockBadge(daemon.LogLinePublic)
		counter = badgedCounter{tray: a.trayState, badge: a.dockBadge}
	}

	homeDir, _ := os.UserHomeDir()
	sources := attention.BuildSources(
		daemon.SigmashakeHome(),
		homeDir,
		attention.HostnameOr("this machine"),
		port,
		daemon.ReadDashboardToken,
		daemon.LogLinePublic,
	)

	p := attention.New(attention.Config{
		Sources:  sources,
		Notifier: notifier,
		Counter:  counter,
		LogFunc:  daemon.LogLinePublic,
	})

	stop := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(stop)
	}()
	runAttentionPollerLoop(p, stop)
}

type appNotifier struct {
	app *App
}

func (n *appNotifier) Notify(id, title, body string) {
	if n.app == nil || n.app.ctx == nil {
		return
	}
	msg := notification{id: id, title: title, body: body, route: "/approvals"}
	n.app.emitContract(n.app.ctx, ssfw.EventSessionAttention, msg.attention())
}

func (a *App) showBuiltinNoticeOnce() {
	if a.ctx == nil {
		return
	}
	select {
	case <-a.ctx.Done():
		return
	case <-time.After(noticeDelay):
	}
	if n := update.BuiltinNotice(); update.NoticePending(n) && a.showNotice(n) {
		update.MarkNoticeSeen(n)
	}
}

func (a *App) showNotice(n update.Notice) bool {
	if a.ctx == nil || !n.Valid() {
		return false
	}
	window, origin := ssfwWindowFor(a.currentPage())
	if !a.eventAllowed(a.ctx, ssfw.EventSsgUpdateAvailable, window, origin) {
		daemon.LogLinePublic("notice: " + n.ID + " - no page can show it now, it stays unseen")
		return false
	}
	daemon.LogLinePublic("notice: " + n.ID + " - showing once")
	msg := notification{id: "notice-" + n.ID, title: "SigmaShake", body: n.Text, route: "/"}
	id, title, text := msg.text()
	a.emitContract(a.ctx, ssfw.EventSsgUpdateAvailable, ssfw.SsgUpdateAvailablePayload{
		Body: text, Id: id, Route: msg.route, Title: title, Version: clipRunes(Version, ssfwMaxVersion),
	})
	return true
}

func (a *App) notifySsgUpdate(version string) {
	if a.ctx == nil {
		return
	}
	body := fmt.Sprintf("SSG update available - v%s. Open the dashboard to update.", version)
	daemon.LogLinePublic("ssg-update: update available (v" + version + ") - notifying")
	n := notification{id: "ssg-update-" + version, title: "SigmaShake", body: body, route: "/"}
	id, title, text := n.text()
	a.emitContract(a.ctx, ssfw.EventSsgUpdateAvailable, ssfw.SsgUpdateAvailablePayload{
		Body: text, Id: id, Route: n.route, Title: title, Version: clipRunes(version, ssfwMaxVersion),
	})
}

func (a *App) startTerminalExecWatcher(ctx context.Context) {
	if ctx == nil {
		return
	}
	h := a.currentHandles()
	if h == nil {
		return
	}
	port := 0

	stop := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(stop)
	}()

	cfg := execsub.Config{
		Port:           port,
		Token:          daemon.ReadDashboardToken(),
		ReconnectDelay: 3 * time.Second,
		Log:            daemon.LogLinePublic,
		Handler: func(ev execsub.TerminalExecEvent) {
			a.focusAndNavigateTerminal(ev.SessionId)
		},
	}
	runExecSubscriber(cfg, stop)
}

func (a *App) focusAndNavigateTerminal(sessionId string) {
	if a.ctx == nil {
		return
	}

	a.focusWindow()

	path := "/plugins/terminal"
	if sessionId != "" {
		path += "?id=" + url.QueryEscape(sessionId)
	}
	a.openMainDashboard(path)
}

func (a *App) focusWindow() {
	if a.ctx == nil {
		return
	}
	windowUnminimise(a.ctx)
	windowShow(a.ctx)
	windowSetAlwaysOnTop(a.ctx, true)
	windowSetAlwaysOnTop(a.ctx, false)
	wireLog(focusRaiseLogMarker)
}

const focusRaiseLogMarker = "window focus: raise sequence ran"

func (a *App) emitStatus(s SetupStatus) {
	a.currentStatus = &s
	if a.ctx != nil {
		a.emitSetupStatus(a.ctx, s)
	}
}

func (a *App) openMainDashboard(path string) {
	h := a.currentHandles()
	if h == nil {
		return
	}
	port := h.Port()
	if port == 0 {
		return
	}
	token := daemon.ReadDashboardToken()
	path = dashboardNavPath(path)
	target := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	if token != "" && !strings.Contains(target, "token=") {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "token=" + url.QueryEscape(token)
	}
	a.navigate(target)
}

func dashboardNavPath(path string) string {
	if path == "" {
		return path
	}
	if strings.HasPrefix(path, "/") &&
		!strings.HasPrefix(path, "//") &&
		!strings.Contains(path, "\\") &&
		!strings.Contains(path, "://") {
		return path
	}
	log.Printf("openMainDashboard: refused a non-local dashboard path (len=%d); using /", len(path))
	return "/"
}

func (a *App) navigate(url string) {
	if url == "" {
		return
	}
	previous := a.currentPage()
	a.setPendingNavigation(url)
	a.setPage(url)
	if a.ctx != nil {
		retryFrameGuardOnNavigation()
		if w, h, ok := windowSizeFor(previous, url); ok {
			windowSetSize(a.ctx, w, h)
			windowCenter(a.ctx)
		}
		a.emitNavigate(a.ctx, previous, url)
		if from, _ := ssfwWindowFor(previous); from == windowSetup && navigationTargetRe.MatchString(url) {
			a.loadPageOnce(a.ctx, url)
		}
	}
}

func (a *App) flushPendingFileOpens() {
	pendingOpensMu.Lock()
	defer pendingOpensMu.Unlock()
	if len(a.pendingFileOpens) == 0 {
		return
	}
	ws, _ := daemon.LoadWizardState()
	if !ws.SetupCompleted || a.currentHandles() == nil {
		return
	}
	for _, p := range a.pendingFileOpens {
		path := "/plugins/workspace/?openFile=" + url.QueryEscape(p)
		a.openMainDashboard(path)
	}
	a.pendingFileOpens = nil
}

func (a *App) RetryStartup() map[string]interface{} {
	go a.runStartupSequence()
	return map[string]interface{}{"ok": true}
}

func (a *App) OpenStartupLog() map[string]interface{} {
	if err := openPath(daemon.LogPathForToday()); err != nil {
		return map[string]interface{}{"ok": false}
	}
	return map[string]interface{}{"ok": true}
}

func (a *App) GetStartupStatus() *SetupStatus {
	return a.currentStatus
}

func (a *App) GetPendingNavigation() map[string]interface{} {
	url := a.takePendingNavigation()
	if !navigationTargetOK(url) {
		url = ""
	}
	return map[string]interface{}{"url": url}
}

func (a *App) GetAppInfo() map[string]interface{} {
	return map[string]interface{}{"version": Version}
}

var Version = "dev"

var (
	emitEvent                  = runtime.EventsEmit
	quitApp                    = runtime.Quit
	openDirDialog              = runtime.OpenDirectoryDialog
	saveFileDialog             = runtime.SaveFileDialog
	resolveSsgBinary           = daemon.ResolveSsgBinary
	daemonStart                = daemon.Start
	startPluginChildren        = daemon.StartPluginChildren
	keepSessionsAvailable      = daemon.KeepSessionsAvailable
	lifecycleReadForAdoptSpawn = lifecycle.ReadForAdoptSpawn
	wireExternalLinks          = webview.WireExternalLinks
	wireDownloads              = webview.WireDownloads
	wireMicPermission          = webview.WireMicPermission
	wireHardwareAccel          = webview.WireHardwareAccelPolicy
	wireDevtools               = webview.WireDevtools
	setAutostart               = daemon.SetAutostart
)

var (
	startupReadyDelay      = 400 * time.Millisecond
	startUpdater           = (*update.Updater).Start
	startBuiltinNotice     = func(a *App) { go a.showBuiltinNoticeOnce() }
	noticeDelay            = 10 * time.Second
	runProtectionPoller    = (*App).pollProtectionHealth
	runAttentionPoller     = (*App).runAttentionPoller
	runTerminalExecWatcher = (*App).startTerminalExecWatcher
	runAttentionPollerLoop = (*attention.Poller).Run
	runExecSubscriber      = execsub.Run
	windowUnminimise       = runtime.WindowUnminimise
	windowShow             = runtime.WindowShow
	windowSetAlwaysOnTop   = runtime.WindowSetAlwaysOnTop
	windowSetPosition      = runtime.WindowSetPosition
	windowSetSize          = runtime.WindowSetSize
	windowCenter           = runtime.WindowCenter
	windowGetPosition      = runtime.WindowGetPosition
	windowGetSize          = runtime.WindowGetSize
)

const termsVersionMaxLen = 64

const errTermsBadVersion = "The version of the Apache-2.0 terms is not valid."

func (a *App) SetTermsAccepted(version string) map[string]interface{} {
	version = strings.TrimSpace(version)
	if version == "" || utf8.RuneCountInString(version) > termsVersionMaxLen ||
		strings.ContainsFunc(version, unicode.IsControl) {
		return map[string]interface{}{"ok": false, "error": errTermsBadVersion}
	}
	ws, err := daemon.LoadWizardState()
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	accepted := true
	acceptedAt := time.Now().UTC().Format(time.RFC3339)
	ws.TermsAccepted = &accepted
	ws.TermsVersion = &version
	ws.TermsAcceptedAt = &acceptedAt
	if err := daemon.SaveWizardState(ws); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	a.termsAcceptedThisSession = true
	return map[string]interface{}{"ok": true}
}

func (a *App) SetProfile(profile string) map[string]interface{} {
	ws, err := daemon.LoadWizardState()
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	ws.Profile = &profile
	if err := daemon.SaveWizardState(ws); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true}
}

func (a *App) ListAgents() map[string]interface{} {
	out, err := runSsg(a.ssgPath, []string{"init", "--list", "--json"}, 10*time.Second)
	if err == nil {
		var parsed []AgentMetaDto
		if jsonErr := json.Unmarshal([]byte(out), &parsed); jsonErr == nil {
			for i := range parsed {
				parsed[i].Glyph = agenttoggles.SafeGlyph(parsed[i].Glyph)
			}
			return map[string]interface{}{"ok": true, "agents": parsed}
		}
	}

	fallback := make([]AgentMetaDto, 0, len(agenttoggles.AgentMetaList))
	for _, m := range agenttoggles.AgentMetaList {
		fallback = append(fallback, AgentMetaDto{
			ID:          m.ID,
			DisplayName: m.DisplayName,
			Vendor:      m.Vendor,
			Tagline:     m.Tagline,
			Accent:      m.Accent,
			Glyph:       m.Glyph,
			Recommended: m.Recommended,
			Detected:    false,
			Healthy:     false,
		})
	}
	return map[string]interface{}{"ok": true, "agents": fallback, "fallbackUsed": true}
}

func (a *App) SetAgent(agent string) map[string]interface{} {
	ws, err := daemon.LoadWizardState()
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	ws.Agent = &agent
	if err := daemon.SaveWizardState(ws); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true}
}

func (a *App) SkipAgent() map[string]interface{} {
	return map[string]interface{}{"ok": true}
}

func (a *App) FinishWizard() map[string]interface{} {
	return a.finishWizardTo("")
}

func (a *App) FinishWizardToPath(path string) map[string]interface{} {
	if !strings.HasPrefix(path, "/") {
		return map[string]interface{}{"ok": false, "error": "path must start with /"}
	}
	return a.finishWizardTo(path)
}

func (a *App) requireTermsAcceptedThisSession() (map[string]interface{}, bool) {
	if a.termsAcceptedThisSession {
		return nil, true
	}
	daemon.LogLinePublic("wizard completion refused: Apache-2.0 terms not accepted this session")
	return map[string]interface{}{"ok": false, "error": "Accept the Apache-2.0 terms to continue."}, false
}

func (a *App) finishWizardTo(path string) map[string]interface{} {
	if errResult, ok := a.requireTermsAcceptedThisSession(); !ok {
		return errResult
	}
	if err := daemon.MarkWizardComplete(); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	a.navigate("/")
	a.wizardContinue.Add(1)
	go func() {
		defer a.wizardContinue.Done()
		a.proceedPastWizard(path)
	}()
	return map[string]interface{}{"ok": true}
}

func (a *App) MarkComplete() map[string]interface{} {
	if errResult, ok := a.requireTermsAcceptedThisSession(); !ok {
		return errResult
	}
	if err := daemon.MarkWizardComplete(); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	return map[string]interface{}{"ok": true}
}

func (a *App) GetWizardState() WizardState {
	ws, _ := daemon.LoadWizardState()
	return WizardState(ws)
}

func agentTogglesPath() string {
	return filepath.Join(daemon.SigmashakeHome(), "agent-toggles.json")
}

func (a *App) GetAgentToggles(agentID string) map[string]interface{} {
	if err := agenttoggles.ValidateAgentID(agentID); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}

	path := agentTogglesPath()
	file, err := agenttoggles.Load(path)
	fallbackUsed := false
	var saved *agenttoggles.AgentState
	if err != nil {
		fallbackUsed = true
	} else if state, ok := file.Agents[agentID]; ok {
		saved = &state
	}

	resolved := agenttoggles.Resolve(agentID, saved)
	mcpOut := make(map[string]WizardMcpServerToggle, len(resolved.Mcp))
	for id, m := range resolved.Mcp {
		mcpOut[id] = WizardMcpServerToggle{Enabled: m.Enabled, ToolGroups: m.ToolGroups}
	}
	return map[string]interface{}{
		"ok":           true,
		"fallbackUsed": fallbackUsed,
		"resolved": WizardResolvedAgentToggles{
			Hooks: resolved.Hooks,
			Mcp:   mcpOut,
		},
	}
}

type wizardMcpChangeDto struct {
	Enabled    *bool    `json:"enabled"`
	ToolGroups []string `json:"toolGroups"`
}

func (a *App) SetAgentToggles(agentID string, changes map[string]interface{}) map[string]interface{} {
	if err := agenttoggles.ValidateAgentID(agentID); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}

	raw, err := json.Marshal(changes)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": "invalid changes payload: " + err.Error()}
	}
	var parsed struct {
		Hooks map[string]bool               `json:"hooks"`
		Mcp   map[string]wizardMcpChangeDto `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return map[string]interface{}{"ok": false, "error": "invalid changes payload: " + err.Error()}
	}
	changeState := agenttoggles.AgentState{Hooks: parsed.Hooks}
	if parsed.Mcp != nil {
		changeState.Mcp = make(map[string]agenttoggles.McpState, len(parsed.Mcp))
		for id, c := range parsed.Mcp {
			changeState.Mcp[id] = agenttoggles.McpState{Enabled: c.Enabled, ToolGroups: c.ToolGroups}
		}
	}
	if err := agenttoggles.ValidateAgentState(agentID, changeState); err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}

	path := agentTogglesPath()
	lockErr := agenttoggles.WithLock(path, func() error {
		file, err := agenttoggles.Load(path)
		if err != nil {
			return err
		}

		existing := file.Agents[agentID]
		merged := agenttoggles.MergeAgentState(existing, changeState)
		if err := agenttoggles.ValidateAgentState(agentID, merged); err != nil {
			return err
		}
		file.Agents[agentID] = merged

		return agenttoggles.Save(path, file)
	})
	if lockErr != nil {
		return map[string]interface{}{"ok": false, "error": lockErr.Error()}
	}
	return map[string]interface{}{"ok": true}
}

func (a *App) ListHubRulesets(query string) map[string]interface{} {
	if hubArgIsOption(query) {
		return map[string]interface{}{"ok": false, "error": "invalid hub search query"}
	}
	args := []string{"hub", "search", "--json"}
	if query != "" {
		args = append(args, query)
	}
	out, err := runSsg(a.ssgPath, args, 15*time.Second)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	if !json.Valid([]byte(out)) {
		return map[string]interface{}{"ok": false, "error": "failed to parse hub search output: invalid JSON"}
	}
	var items []json.RawMessage
	if json.Unmarshal([]byte(out), &items) != nil {
		return map[string]interface{}{"ok": true, "rulesets": boundHubRulesets(nil)}
	}
	return map[string]interface{}{"ok": true, "rulesets": boundHubRulesets(items)}
}

const (
	hubMaxRulesets     = 500
	hubMaxTitleRunes   = 256
	hubMaxAuthorRunes  = 128
	hubMaxTechnologies = 64
	hubMaxTechRunes    = 64
	hubMaxIDRunes      = 128
	hubMaxCategories   = 128
	hubMaxCount        = 1<<53 - 1
)

var hubIntLiteral = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

func hubObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func hubCount(raw json.RawMessage) (int, bool) {
	if !hubIntLiteral.Match(raw) {
		return 0, false
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || n < 0 || n > hubMaxCount {
		return 0, false
	}
	return int(n), true
}

func boundHubRulesets(items []json.RawMessage) []HubRulesetDto {
	out := []HubRulesetDto{}
	for _, raw := range items {
		if len(out) == hubMaxRulesets {
			break
		}
		m, ok := hubObject(raw)
		if !ok {
			continue
		}
		id, ok := jsonString(m["id"])
		if !ok || utf8.RuneCountInString(id) > hubMaxIDRunes {
			continue
		}
		title, ok := jsonString(m["title"])
		if !ok {
			title = id
		}
		author, ok := jsonString(m["author"])
		if !ok {
			author = "unknown"
		}
		ruleCount, _ := hubCount(m["rule_count"])
		downloadCount, _ := hubCount(m["download_count"])
		out = append(out, HubRulesetDto{
			ID:            id,
			Title:         clipRunes(title, hubMaxTitleRunes),
			Author:        clipRunes(author, hubMaxAuthorRunes),
			Technologies:  boundHubTechnologies(m["technologies"]),
			RuleCount:     ruleCount,
			DownloadCount: downloadCount,
			Categories:    boundHubCategories(m["categories"]),
		})
	}
	return out
}

func boundHubTechnologies(raw json.RawMessage) []string {
	out := []string{}
	var elems []json.RawMessage
	if json.Unmarshal(raw, &elems) != nil {
		return out
	}
	for _, e := range elems {
		if len(out) == hubMaxTechnologies {
			break
		}
		s, ok := jsonString(e)
		if !ok {
			continue
		}
		out = append(out, clipRunes(s, hubMaxTechRunes))
	}
	return out
}

func boundHubCategories(raw json.RawMessage) *[]HubCategoryCount {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil
	}
	out := []HubCategoryCount{}
	for _, item := range items {
		if len(out) == hubMaxCategories {
			break
		}
		m, ok := hubObject(item)
		if !ok {
			continue
		}
		id, ok := jsonString(m["id"])
		if !ok || utf8.RuneCountInString(id) > hubMaxIDRunes {
			continue
		}
		count, ok := hubCount(m["count"])
		if !ok {
			continue
		}
		out = append(out, HubCategoryCount{ID: id, Count: count})
	}
	return &out
}

func jsonString(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func initPlanFlags(noSmart, noRules, noDevkit bool, selfProtection *bool) []string {
	args := []string{"init", "--json", "--dry-run", "--no-autostart"}
	if noDevkit {
		args = append(args, "--no-devkit")
	}
	if noSmart {
		args = append(args, "--no-smart")
	}
	if noRules {
		args = append(args, "--no-rules")
	}
	if selfProtection != nil && !*selfProtection {
		args = append(args, "--no-self-protection")
	}
	return args
}

func (a *App) GetInitPlan(projectDir, client string, noSmart, noRules, noDevkit bool, selfProtection *bool) map[string]interface{} {
	args := initPlanFlags(noSmart, noRules, noDevkit, selfProtection)
	if a.termsAcceptedThisSession {
		args = append(args, "--accept-terms")
	}
	if client != "" {
		args = append(args, "--client="+client)
	}
	if projectDir == "" {
		projectDir = daemon.DefaultProjectDir()
	}
	equivCmd := a.ssgPath + " " + strings.Join(args, " ")
	cmd := exec.Command(a.ssgPath, args...)
	cmd.Dir = projectDir
	cmd.Env = daemon.SsgEnv()
	raw, err := cmd.Output()
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error(), "equivalentCommand": equivCmd}
	}
	var plan map[string]interface{}
	if err := json.Unmarshal(raw, &plan); err != nil {
		return map[string]interface{}{"ok": false, "error": "failed to parse plan JSON: " + err.Error(), "equivalentCommand": equivCmd}
	}
	return map[string]interface{}{"ok": true, "plan": plan, "equivalentCommand": equivCmd}
}

func (a *App) GetDefaultProjectDir() map[string]interface{} {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	dir := daemon.DefaultProjectDir()
	return map[string]interface{}{"dir": dir, "home": home, "cwd": cwd}
}

func (a *App) PickDirectory(startDir, title string) map[string]interface{} {
	if title == "" {
		title = "Select Project Directory"
	}
	path, err := openDirDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            title,
		DefaultDirectory: startDir,
	})
	if err != nil {
		return map[string]interface{}{"ok": false, "reason": err.Error()}
	}
	if path == "" {
		return map[string]interface{}{"ok": false, "reason": "cancelled"}
	}
	return map[string]interface{}{"ok": true, "path": path}
}

func (a *App) RunInstall(
	projectDir string,
	client string,
	noSmart bool,
	noRules bool,
	noDevkit bool,
	selfProtection *bool,
	hubRulesets []string,
	createShortcut *bool,
	startAtLogin *bool,
) map[string]interface{} {
	var logBuf strings.Builder

	args := a.initArgs(client, noSmart, noRules, noDevkit, selfProtection)
	equivCmd := a.ssgPath + " " + strings.Join(args, " ")
	cmd := exec.Command(a.ssgPath, args...)
	cmd.Dir = projectDir
	cmd.Env = daemon.SsgEnv()
	out, err := cmd.CombinedOutput()
	logBuf.Write(out)
	if err != nil {
		return map[string]interface{}{
			"ok":                false,
			"error":             err.Error(),
			"log":               logBuf.String(),
			"equivalentCommand": equivCmd,
		}
	}

	if projectDir != "" {
		_, _ = rememberGovernedFolder(projectDir)
	}

	hubInstalled, hubFailed := a.pullHubRulesets(hubRulesets, &logBuf)

	if h := a.currentHandles(); h != nil {
		if port := h.Port(); port != 0 {
			token := daemon.ReadDashboardToken()
			_ = daemon.PostDaemon(port, token, "/api/rules/force-reload", nil)
		}
	}

	if startAtLogin != nil && *startAtLogin {
		if err := setAutostart(true); err != nil {
			daemon.LogLinePublic("runInstall: autostart failed: " + err.Error())
			logBuf.WriteString("\nCould not turn on start at login: " + err.Error() + "\nYou can turn it on from the tray menu.\n")
		}
	}

	return map[string]interface{}{
		"ok":                true,
		"log":               logBuf.String(),
		"equivalentCommand": equivCmd,
		"hubInstalled":      hubInstalled,
		"hubFailed":         hubFailed,
	}
}

func (a *App) initArgs(client string, noSmart, noRules, noDevkit bool, selfProtection *bool) []string {
	args := []string{"init", "--yes", "--no-autostart"}
	if noDevkit {
		args = append(args, "--no-devkit")
	}
	if client != "" {
		args = append(args, "--client="+client)
	}
	if noSmart {
		args = append(args, "--no-smart")
	}
	if noRules {
		args = append(args, "--no-rules")
	}
	if selfProtection != nil && !*selfProtection {
		args = append(args, "--no-self-protection")
	}
	if a.termsAcceptedThisSession {
		args = append(args, "--accept-terms")
	}
	return args
}

func hubArgIsOption(s string) bool {
	return strings.HasPrefix(s, "-")
}

func (a *App) pullHubRulesets(ids []string, logBuf *strings.Builder) (installed, failed []string) {
	rulesDir := filepath.Join(daemon.SigmashakeHome(), "rules")
	for _, id := range ids {
		if hubArgIsOption(id) {
			failed = append(failed, id)
			continue
		}
		pullOut, pullErr := runSsg(a.ssgPath, []string{"hub", "pull", id, "--path=" + rulesDir}, 30*time.Second)
		logBuf.WriteString(pullOut)
		if pullErr != nil {
			failed = append(failed, id)
		} else {
			installed = append(installed, id)
		}
	}
	return installed, failed
}

var ssgWaitDelay = 2 * time.Second

func runSsg(ssgPath string, args []string, timeout time.Duration) (string, error) {
	return runSsgWithEnv(ssgPath, args, nil, timeout)
}

func runSsgWithEnv(ssgPath string, args []string, extraEnv []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ssgPath, args...)
	cmd.Env = append(withoutAuthTokenEnv(daemon.SsgEnv()), extraEnv...)
	cmd.WaitDelay = ssgWaitDelay
	raw, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0 {
		err = nil
	}
	return string(raw), err
}

var authTokenEnvPrefixes = []string{"SSG_INSTALL_TOKEN=", "SSG_AUTH_TOKEN="}

func withoutAuthTokenEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		drop := false
		for _, p := range authTokenEnvPrefixes {
			if strings.HasPrefix(e, p) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, e)
		}
	}
	return out
}

func parseAgentList(output string) []AgentMetaDto {
	lineRe := regexp.MustCompile(`^\s*([\w-]+)(\s+\[detected(?:,\s*unhealthy)?\s*✓?\s*\])?`)
	unhealthyRe := regexp.MustCompile(`unhealthy`)
	var agents []AgentMetaDto
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		m := lineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id := m[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		detected := m[2] != ""
		healthy := detected && !unhealthyRe.MatchString(m[2])
		agents = append(agents, AgentMetaDto{
			ID:          id,
			DisplayName: id,
			Vendor:      "",
			Tagline:     "",
			Accent:      "#6366f1",
			Glyph:       "⚡",
			Detected:    detected,
			Healthy:     healthy,
		})
	}
	return agents
}

func openPath(path string) error {
	return daemon.OpenExternal(path)
}

var downloadRename = os.Rename

func writeDownloadBytes(destPath, contentB64 string) error {
	if destPath == "" {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil {
		return fmt.Errorf("SaveBlobDownload: base64 decode: %w", err)
	}
	if err := writeFileAtomic(destPath, data); err != nil {
		return fmt.Errorf("SaveBlobDownload: write %s: %w", destPath, err)
	}
	return nil
}

func writeFileAtomic(destPath string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".ssg-download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	if err = writeAndSyncDownload(tmp, data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return downloadRename(tmpName, destPath)
}

func writeAndSyncDownload(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func (a *App) SaveBlobDownload(filename string, contentB64 string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("SaveBlobDownload: app context not ready")
	}
	dest, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultFilename: filename,
		Title:           "Save File",
	})
	if err != nil {
		return "", fmt.Errorf("SaveBlobDownload: save dialog: %w", err)
	}
	if err := writeDownloadBytes(dest, contentB64); err != nil {
		return "", err
	}
	return dest, nil
}

const downloadShimJS = `(function(){
if(window.__ssgDownloadShimInstalled)return;
window.__ssgDownloadShimInstalled=true;
var blobs={};
var origCreate=URL.createObjectURL;
var origRevoke=URL.revokeObjectURL;
URL.createObjectURL=function(o){
  var u=origCreate.apply(URL,arguments);
  if(o&&typeof Blob!=='undefined'&&o instanceof Blob)blobs[u]=o;
  return u;
};
URL.revokeObjectURL=function(u){
  setTimeout(function(){delete blobs[u];},30000);
  return origRevoke.apply(URL,arguments);
};
function transport(){
  var h=window.webkit&&window.webkit.messageHandlers&&window.webkit.messageHandlers.ssfw;
  if(h)return function(env){h.postMessage(env);};
  if(window.go&&window.go.main&&window.go.main.App&&window.go.main.App.Invoke){
    return function(env){window.go.main.App.Invoke(env).catch(function(err){console.warn('saveBlobDownload:',err);});};
  }
  return null;
}
function toBlob(href){
  if(blobs[href])return Promise.resolve(blobs[href]);
  return fetch(href).then(function(r){return r.blob();});
}
function toB64(blob){
  return new Promise(function(res,rej){
    var fr=new FileReader();
    fr.onload=function(){var s=String(fr.result||'');res(s.slice(s.indexOf(',')+1));};
    fr.onerror=function(){rej(fr.error);};
    fr.readAsDataURL(blob);
  });
}
function intercept(el){
  if(!el||el.tagName!=='A'||!el.hasAttribute('download'))return false;
  var href=el.href||'';
  if(!(href.startsWith('blob:')||href.startsWith('data:')))return false;
  var send=transport();
  if(!send)return false;
  var name=el.getAttribute('download')||href.split('/').pop()||'download';
  toBlob(href).then(toB64).then(function(b64){
    send(JSON.stringify({v:1,id:'dl-'+Date.now(),method:'saveBlobDownload',params:{filename:name,contentB64:b64}}));
  }).catch(function(err){console.warn('download shim:',err);});
  return true;
}
document.addEventListener('click',function(e){
  var el=e.target;
  while(el&&el.tagName!=='A')el=el.parentElement;
  if(intercept(el)){e.preventDefault();e.stopPropagation();}
},true);
var origClick=HTMLAnchorElement.prototype.click;
HTMLAnchorElement.prototype.click=function(){
  if(!this.isConnected&&intercept(this))return;
  return origClick.apply(this,arguments);
};
})()`

var injectDownloadShim = func(ctx context.Context) {
	runtime.WindowExecJS(ctx, downloadShimJS)
}

func (a *App) Invoke(envelope string) string {
	return a.ssfwDispatcher().Dispatch(a.ssfwContext(), envelope, a.wailsCallContext())
}

func (a *App) hostInfoSnapshot() DesktopHostInfo {
	a.hostInfoMu.Lock()
	defer a.hostInfoMu.Unlock()
	return a.hostInfo
}

var windowExecJS = runtime.WindowExecJS

var windowSetBackgroundColour = runtime.WindowSetBackgroundColour

const (
	windowBackgroundR = 18
	windowBackgroundG = 18
	windowBackgroundB = 18
)

func (a *App) setWindowOpacity(opacity float64) map[string]interface{} {
	if math.IsNaN(opacity) || math.IsInf(opacity, 0) {
		return map[string]interface{}{"ok": false, "opacity": 1.0}
	}
	if opacity < 0 {
		opacity = 0
	} else if opacity > 1 {
		opacity = 1
	}
	if !a.persistWindowOpacity(opacity) {
		return map[string]interface{}{"ok": false, "opacity": opacity}
	}
	live := a.applyWindowOpacityLive(opacity)
	return map[string]interface{}{"ok": true, "opacity": opacity, "live": live, "restartRequired": !live}
}

func (a *App) applyWindowOpacityLive(opacity float64) bool {
	if a.ctx == nil {
		return false
	}
	a.hostInfoMu.Lock()
	live := a.hostInfo.OpacityLive
	a.hostInfoMu.Unlock()
	if !live {
		daemon.LogLinePublic("window-opacity: window was created opaque, restart to apply")
		return false
	}
	windowSetBackgroundColour(a.ctx, windowBackgroundR, windowBackgroundG, windowBackgroundB, winopts.BackgroundAlpha(opacity))
	a.hostInfoMu.Lock()
	a.hostInfo.Opacity = opacity
	a.hostInfoMu.Unlock()
	return true
}

func (a *App) wireShellRPC() {
	shellrpc.SetLogger(daemon.LogLinePublic)
	shellrpc.SetAudit(daemon.LogSecurityEvent)
	update.SetAudit(daemon.LogSecurityEvent)
	attention.SetAudit(daemon.LogSecurityEvent)
	daemon.SetSecurityAlert(a.securityAlertSink())
	a.wireSsfw()
}

func (a *App) securityAlertSink() func(id, title, body string) {
	n := newProductionNotifier(attention.NotifierOptions{
		OnActivate: func(string) { a.focusWindow() },
		Log:        wireLog,
	})
	if n == nil {
		return nil
	}
	return func(id, title, body string) {
		if a.ctx == nil {
			return
		}
		n.Notify(id, title, body)
	}
}

func (a *App) armShellBridge(port int) {
	if err := shellrpc.SetOrigin(fmt.Sprintf("http://127.0.0.1:%d", port)); err != nil {
		daemon.LogLinePublic("shell-bridge: origin refused: " + err.Error())
	}
	a.armSsfwBridge()
}

func (a *App) persistWindowOpacity(opacity float64) bool {
	p, err := prefs.Load()
	if err != nil {
		daemon.LogLinePublic("window-opacity: prefs load failed, starting from defaults: " + err.Error())
	}
	p.WindowOpacity = strconv.FormatFloat(opacity, 'f', -1, 64)
	if err := prefs.Save(p); err != nil {
		daemon.LogLinePublic("window-opacity: prefs save failed: " + err.Error())
		return false
	}
	if a.trayState != nil {
		a.trayState.SetWindowOpacity(opacity)
	}
	return true
}

var trayDashboardRoutes = map[tray.Action]string{
	tray.ActionOpen:        "",
	tray.ActionWorkspace:   "/plugins/workspace/",
	tray.ActionPlugins:     "/plugins",
	tray.ActionReload:      "",
	tray.ActionWizard:      "",
	tray.ActionFeedback:    "/support",
	tray.ActionConfigGuard: "/config-guard",
	tray.ActionMemoryGuard: "/memory-guard",
	tray.ActionUpdateSsg:   "/?update=ssg",
}

var trayToggles = map[tray.Action]func(*App){
	tray.ActionShowWindow:         (*App).focusWindow,
	tray.ActionAutostartToggle:    (*App).toggleAutostart,
	tray.ActionGPUAccelToggle:     (*App).toggleGPUAccel,
	tray.ActionKeepSessionsToggle: (*App).toggleKeepSessions,
}

func (a *App) handleTrayAction(action tray.Action) {
	if route, ok := trayDashboardRoutes[action]; ok {
		if action != tray.ActionReload {
			a.focusWindow()
		}
		a.openMainDashboard(route)
		return
	}
	if toggle, ok := trayToggles[action]; ok {
		toggle(a)
		return
	}
	switch action {
	case tray.ActionApplyUpdate:
		a.applyUpdateInBackground()
	case tray.ActionWindowOpacity100, tray.ActionWindowOpacity80, tray.ActionWindowOpacity65, tray.ActionWindowOpacity50, tray.ActionWindowOpacity35:
		a.applyOpacityPresetFromTray(action)
	case tray.ActionQuit:
		daemon.EnsureStopped(a.currentHandles())
		daemon.ReleaseSingleInstanceLock()
		quitApp(a.ctx)
	case tray.ActionQuitAndStop:
		a.quitAndStop()
	case tray.ActionRollback:
		a.rollbackFromTray()
	case tray.ActionChangeGovernedFolder:
		a.changeGovernedFolder()
	}
}

func (a *App) applyUpdateInBackground() {
	if a.updater == nil {
		return
	}
	go func() {
		if !ssfwInFlatpak() {
			stopOwnedServe(a.currentHandles(), stopServeWait)
			daemon.StopPluginChildren()
		}
		if err := a.updater.ApplyUpdate(); err != nil {
			daemon.LogLinePublic("apply-update failed: " + err.Error())
		}
	}()
}

func (a *App) toggleAutostart() {
	enabled, _ := daemon.IsAutostartEnabled()
	newState := !enabled
	apply := func() {
		if err := daemon.SetAutostart(newState); err != nil {
			daemon.LogLinePublic("autostart toggle failed: " + err.Error())
			return
		}
		if a.trayState != nil {
			a.trayState.SetAutostartEnabled(newState)
		}
	}
	if daemon.AutostartUsesPortal() {
		go apply()
		return
	}
	apply()
}

func (a *App) toggleGPUAccel() {
	p, err := prefs.Load()
	if err != nil {
		daemon.LogLinePublic("gpu-accel toggle: prefs load failed, starting from defaults: " + err.Error())
	}
	newEnabled := !strings.EqualFold(p.GPUAccel, "on")
	if newEnabled {
		p.GPUAccel = "on"
	} else {
		p.GPUAccel = "off"
	}
	if err := prefs.Save(p); err != nil {
		daemon.LogLinePublic("gpu-accel toggle: prefs save failed: " + err.Error())
		return
	}
	if a.trayState != nil {
		a.trayState.SetGPUAccelEnabled(newEnabled)
		a.refreshGPUAccelNote()
	}
}

func gpuAccelNoteFor(requested, readback string) string {
	applied := "off"
	if strings.EqualFold(requested, "on") {
		applied = "on"
	}
	return webview.GPUAccelMismatchNote(applied, readback)
}

func (a *App) refreshGPUAccelNote() {
	if a.trayState == nil {
		return
	}
	readback := webview.GPUAccelReadback()
	note := gpuAccelNoteFor(webview.HardwareAccelPolicy(), readback)
	a.trayState.SetGPUAccelNote(note)
	daemon.LogLinePublic("gpu-accel: tray note=" + note + " readback=" + readback)
}

func (a *App) seedKeepSessions() {
	if !keepSessionsAvailable() {
		return
	}
	p, err := prefs.Load()
	if err != nil {
		daemon.LogLinePublic("keep-sessions: prefs load failed, the setting stays off: " + err.Error())
	}
	daemon.SetKeepSessions(strings.EqualFold(p.KeepSessions, "on"))
}

func (a *App) toggleKeepSessions() {
	if !keepSessionsAvailable() {
		daemon.LogLinePublic("keep-sessions toggle refused: a Flatpak sandbox ends the ssg children when the app ends")
		return
	}
	p, err := prefs.Load()
	if err != nil {
		daemon.LogLinePublic("keep-sessions toggle: prefs load failed, starting from defaults: " + err.Error())
	}
	newOn := !strings.EqualFold(p.KeepSessions, "on")
	if newOn {
		p.KeepSessions = "on"
	} else {
		p.KeepSessions = ""
	}
	if err := prefs.Save(p); err != nil {
		daemon.LogLinePublic("keep-sessions toggle: prefs save failed: " + err.Error())
		return
	}
	daemon.SetKeepSessions(newOn)
	if newOn {
		daemon.LogLinePublic("keep-sessions: on. The ssg that runs now ends at the next quit. Restart SigmaShake Desktop to keep it.")
	} else {
		daemon.LogLinePublic("keep-sessions: off. A quit now ends every ssg that this app started.")
	}
	if a.trayState != nil {
		a.syncKeepSessionsRow()
	}
}

func (a *App) syncKeepSessionsRow() {
	on := daemon.KeepSessions()
	a.trayState.SetKeepSessionsState(on, on && !daemon.KeptChildRunning(a.currentHandles()))
}

func (a *App) applyOpacityPresetFromTray(action tray.Action) {
	v, ok := tray.WindowOpacityForAction(action)
	if !ok {
		return
	}
	if a.persistWindowOpacity(v) {
		a.applyWindowOpacityLive(v)
	}
}
