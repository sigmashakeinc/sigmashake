package tray

import (
	"context"
	"fmt"
	"math"
	"sync"

	"fyne.io/systray"
	"github.com/sigmashakeinc/ssg-desktop/internal/attention"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var (
	trayMessageDialog  = runtime.MessageDialog
	trayWindowHide     = runtime.WindowHide
	trayWindowMinimise = runtime.WindowMinimise
	trayWindowMaximise = runtime.WindowToggleMaximise
	trayToggleDevtools = webview.ToggleDevtools
	trayQuit           = runtime.Quit
	trayOpenExternal   = daemon.OpenExternal
)

type Action string

const (
	ActionOpen             Action = "open"
	ActionWorkspace        Action = "workspace"
	ActionPlugins          Action = "plugins"
	ActionReload           Action = "reload"
	ActionWizard           Action = "wizard"
	ActionFeedback         Action = "feedback"
	ActionLogs             Action = "logs"
	ActionSite             Action = "site"
	ActionDocs             Action = "docs"
	ActionAbout            Action = "about"
	ActionApplyUpdate      Action = "apply-update"
	ActionUpdateSsg        Action = "update-ssg"
	ActionConfigGuard      Action = "config-guard"
	ActionMemoryGuard      Action = "memory-guard"
	ActionPrivacy          Action = "privacy"
	ActionAutostartToggle  Action = "autostart-toggle"
	ActionGPUAccelToggle   Action = "gpu-accel-toggle"
	ActionWindowOpacity100 Action = "window-opacity-100"
	ActionWindowOpacity80  Action = "window-opacity-80"
	ActionWindowOpacity65  Action = "window-opacity-65"
	ActionWindowOpacity50  Action = "window-opacity-50"
	ActionWindowOpacity35  Action = "window-opacity-35"
	ActionNewWindow        Action = "new-window"
	ActionCloseWindow      Action = "close-window"
	ActionMinimize         Action = "minimize"
	ActionZoom             Action = "zoom"
	ActionToggleDevTools   Action = "toggle-devtools"
	ActionQuit             Action = "quit"
	ActionQuitAndStop      Action = "quit-and-stop"
	ActionRollback         Action = "rollback"

	ActionChangeGovernedFolder Action = "change-governed-folder"
	ActionKeepSessionsToggle   Action = "keep-sessions-toggle"
	ActionShowWindow           Action = "show-window"
)

type MenuItem struct {
	Label     string
	Action    Action
	Disabled  bool
	Separator bool
	Hidden    bool
}

type State struct {
	ctx              context.Context
	handler          ActionHandler
	updateVersion    string
	gpuAccelNote     string
	ssgUpdateVersion string

	mu               sync.RWMutex
	pendingBreakdown []attention.SourcePending

	handles                *daemon.Handles
	autostartEnabled       *bool
	gpuAccelEnabled        *bool
	keepSessionsEnabled    *bool
	windowOpacity          *float64
	protectionStatus       *daemon.ProtectionStatus
	memoryProtectionStatus *daemon.MemoryProtectionStatus
	pendingApprovalCount   *int
	flash                  *flashController

	updateReady         bool
	keepSessionsPending bool
	windowOpacityLive   bool
	ssgUpdateAvailable  bool
	starting            bool
	hostKnown           bool
	hostPresent         bool
}

type ActionHandler interface {
	HandleTrayAction(action Action)
}

func NewState(ctx context.Context, handler ActionHandler, handles *daemon.Handles) *State {
	return &State{
		ctx:      ctx,
		handler:  handler,
		handles:  handles,
		starting: handles == nil,
	}
}

func (s *State) SetHostDecision(present bool) {
	s.mu.Lock()
	s.hostKnown, s.hostPresent = true, present
	s.mu.Unlock()
}

func (s *State) HostDecision() (present, known bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hostPresent, s.hostKnown
}

func (s *State) UpdateHandles(handles *daemon.Handles) {
	s.mu.Lock()
	s.handles = handles
	s.starting = false
	s.mu.Unlock()
	s.Rebuild()
	RebuildNow()
}

func (s *State) SetUpdateReady(version string) {
	s.mu.Lock()
	s.updateReady = true
	s.updateVersion = version
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetSsgUpdate(available bool, version string) {
	s.mu.Lock()
	s.ssgUpdateAvailable = available
	s.ssgUpdateVersion = version
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetAutostartEnabled(enabled bool) {
	s.mu.Lock()
	s.autostartEnabled = &enabled
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetGPUAccelEnabled(enabled bool) {
	s.mu.Lock()
	s.gpuAccelEnabled = &enabled
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetGPUAccelNote(note string) {
	s.mu.Lock()
	s.gpuAccelNote = note
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetKeepSessionsEnabled(enabled bool) {
	s.SetKeepSessionsState(enabled, false)
}

func (s *State) SetKeepSessionsState(enabled, pending bool) {
	s.mu.Lock()
	s.keepSessionsEnabled = &enabled
	s.keepSessionsPending = enabled && pending
	s.mu.Unlock()
	s.Rebuild()
}

func (v *viewSnapshot) keepSessionsLabel() string {
	if *v.keepSessionsEnabled && v.keepSessionsPending {
		return "Disable Keep Terminal Sessions After Quit (applies after restart)"
	}
	return toggleLabel(*v.keepSessionsEnabled, "Enable Keep Terminal Sessions After Quit (restart required)", "Disable Keep Terminal Sessions After Quit")
}

func (s *State) SetWindowOpacity(opacity float64) {
	s.mu.Lock()
	s.windowOpacity = &opacity
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) SetWindowOpacityLive(live bool) {
	s.mu.Lock()
	s.windowOpacityLive = live
	s.mu.Unlock()
}

func WindowOpacityForAction(action Action) (float64, bool) {
	for _, p := range windowOpacityPresets {
		if p.action == action {
			return p.value, true
		}
	}
	return 0, false
}

var windowOpacityPresets = []struct {
	pct    int
	value  float64
	action Action
}{
	{100, 1.0, ActionWindowOpacity100},
	{80, 0.8, ActionWindowOpacity80},
	{65, 0.65, ActionWindowOpacity65},
	{50, 0.5, ActionWindowOpacity50},
	{35, 0.35, ActionWindowOpacity35},
}

func windowOpacityLabel(pct int, active, live bool) string {
	base := fmt.Sprintf("Window opacity %d%%", pct)
	if !live {
		base += " (restart required)"
	}
	if active {
		return "* " + base
	}
	return base
}

func (s *State) SetProtectionStatus(p daemon.ProtectionStatus) {
	s.mu.Lock()
	s.protectionStatus = &p
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) ProtectionStatus() *daemon.ProtectionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.protectionStatus
}

func (s *State) SetMemoryProtectionStatus(m daemon.MemoryProtectionStatus) {
	s.mu.Lock()
	s.memoryProtectionStatus = &m
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) MemoryProtectionStatus() *daemon.MemoryProtectionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memoryProtectionStatus
}

var newFlashControllerFn = func() *flashController {
	return newFlashController(liveSetIcon, makeNormalIcon(), makeAttentionIcon())
}

func (s *State) SetPendingCount(n int) {
	s.mu.Lock()
	s.pendingApprovalCount = &n
	if s.flash == nil {
		s.flash = newFlashControllerFn()
	}
	f := s.flash
	s.mu.Unlock()
	f.SetPending(n)
	s.Rebuild()
}

func (s *State) SetPendingBreakdown(parts []attention.SourcePending) {
	s.mu.Lock()
	s.pendingBreakdown = parts
	s.mu.Unlock()
	s.Rebuild()
}

func (s *State) PendingApprovalCount() *int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingApprovalCount
}

func (s *State) Remove() {
	s.mu.RLock()
	f := s.flash
	s.mu.RUnlock()
	if f != nil {
		f.Stop()
	}
	RebuildNow()
	systray.Quit()
}

func (s *State) Rebuild() []MenuItem {
	items := s.buildItems()

	RebuildNow()

	return items
}

func BuildMenuModel() []MenuItem {
	s := &State{starting: false}
	return s.buildItems()
}

func TargetForAction(action Action) string {
	switch action {
	case ActionSite:
		return "https://sigmashake.com"
	case ActionPrivacy:
		return "https://sigmashake.com/privacy"
	case ActionDocs:
		return "https://docs.sigmashake.com"
	default:
		return ""
	}
}

func (s *State) buildItems() []MenuItem {
	v := s.snapshot()
	items := []MenuItem{
		{Label: fmt.Sprintf("SigmaShake Desktop v%s", appVersion()), Disabled: true},
		{Separator: true},
	}

	if v.starting {
		items = append(items,
			MenuItem{Label: "Starting...", Disabled: true},
			MenuItem{Separator: true},
			MenuItem{Label: "Show Window", Action: ActionShowWindow},
			MenuItem{Label: "Quit", Action: ActionQuit},
		)
		return items
	}

	items = v.appendUpdateRows(items)
	items = v.appendProtectionRows(items)
	items = v.appendApprovalRow(items)

	items = append(items,
		MenuItem{Label: "Open Dashboard", Action: ActionOpen},
		MenuItem{Label: "Open Workspace", Action: ActionWorkspace},
		MenuItem{Label: "Open Plugins", Action: ActionPlugins},
		MenuItem{Label: "Reload Dashboard", Action: ActionReload},
		MenuItem{Label: "First-run Wizard", Action: ActionWizard},
		MenuItem{Separator: true},
	)

	items = v.appendToggleRows(items)

	return append(items,
		MenuItem{Label: "Send Feedback...", Action: ActionFeedback},
		MenuItem{Label: "View Logs", Action: ActionLogs},
		MenuItem{Label: "SigmaShake.com", Action: ActionSite},
		MenuItem{Label: "Privacy Policy", Action: ActionPrivacy},
		MenuItem{Label: "About SigmaShake Desktop...", Action: ActionAbout},
		MenuItem{Separator: true},
		MenuItem{Label: "Change Governed Folder...", Action: ActionChangeGovernedFolder},
		MenuItem{Label: "Roll Back to Previous Version...", Action: ActionRollback},
		MenuItem{Label: "Quit and Stop SSG", Action: ActionQuitAndStop},
		MenuItem{Separator: true},
		MenuItem{Label: "Quit", Action: ActionQuit},
	)
}

type viewSnapshot struct {
	pendingBreakdown       []attention.SourcePending
	updateVersion          string
	ssgUpdateVersion       string
	gpuAccelNote           string
	autostartEnabled       *bool
	gpuAccelEnabled        *bool
	keepSessionsEnabled    *bool
	windowOpacity          *float64
	protectionStatus       *daemon.ProtectionStatus
	memoryProtectionStatus *daemon.MemoryProtectionStatus
	pendingApprovalCount   *int
	starting               bool
	updateReady            bool
	ssgUpdateAvailable     bool
	keepSessionsPending    bool
	windowOpacityLive      bool
}

func (s *State) snapshot() *viewSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &viewSnapshot{
		starting:               s.starting,
		updateReady:            s.updateReady,
		updateVersion:          s.updateVersion,
		ssgUpdateAvailable:     s.ssgUpdateAvailable,
		ssgUpdateVersion:       s.ssgUpdateVersion,
		autostartEnabled:       s.autostartEnabled,
		gpuAccelEnabled:        s.gpuAccelEnabled,
		gpuAccelNote:           s.gpuAccelNote,
		keepSessionsEnabled:    s.keepSessionsEnabled,
		keepSessionsPending:    s.keepSessionsPending,
		windowOpacity:          s.windowOpacity,
		windowOpacityLive:      s.windowOpacityLive,
		protectionStatus:       s.protectionStatus,
		memoryProtectionStatus: s.memoryProtectionStatus,
		pendingApprovalCount:   s.pendingApprovalCount,
		pendingBreakdown:       append([]attention.SourcePending(nil), s.pendingBreakdown...),
	}
}

func (v *viewSnapshot) appendUpdateRows(items []MenuItem) []MenuItem {
	if v.updateReady {
		label := "Update ready - Restart to apply"
		if v.updateVersion != "" {
			label = fmt.Sprintf("Update v%s ready - Restart to apply", v.updateVersion)
		}
		items = append(items,
			MenuItem{Label: label, Action: ActionApplyUpdate},
			MenuItem{Separator: true},
		)
	}

	if v.ssgUpdateAvailable {
		label := "SSG update available"
		if v.ssgUpdateVersion != "" {
			label = fmt.Sprintf("SSG update available - v%s", v.ssgUpdateVersion)
		}
		items = append(items,
			MenuItem{Label: label, Action: ActionUpdateSsg},
			MenuItem{Separator: true},
		)
	}
	return items
}

func (v *viewSnapshot) appendProtectionRows(items []MenuItem) []MenuItem {
	prot, mem := v.protectionStatus, v.memoryProtectionStatus
	if prot != nil {
		items = append(items,
			MenuItem{Label: prot.BadgeLabel(), Action: ActionConfigGuard},
		)
	}
	if mem != nil {
		items = append(items,
			MenuItem{Label: mem.BadgeLabel(), Action: ActionMemoryGuard},
		)
	}

	if prot != nil || mem != nil {
		items = append(items, MenuItem{Separator: true})
	}
	return items
}

func (v *viewSnapshot) appendApprovalRow(items []MenuItem) []MenuItem {
	if v.pendingApprovalCount == nil || *v.pendingApprovalCount <= 0 {
		return items
	}
	label := fmt.Sprintf("Approvals pending: %d", *v.pendingApprovalCount)
	if bd := attention.FormatBreakdown(v.pendingBreakdown); bd != "" {
		label += " " + bd
	}
	return append(items,
		MenuItem{Label: label, Action: ActionOpen},
		MenuItem{Separator: true},
	)
}

func toggleLabel(enabled bool, enable, disable string) string {
	if enabled {
		return disable
	}
	return enable
}

func (v *viewSnapshot) appendToggleRows(items []MenuItem) []MenuItem {
	if v.autostartEnabled != nil {
		items = append(items,
			MenuItem{Label: toggleLabel(*v.autostartEnabled, "Enable Start at Login", "Disable Start at Login"), Action: ActionAutostartToggle},
			MenuItem{Separator: true},
		)
	}

	if v.gpuAccelEnabled != nil {
		gpuLabel := toggleLabel(*v.gpuAccelEnabled, "Enable GPU Acceleration (restart required)", "Disable GPU Acceleration (restart required)")
		if v.gpuAccelNote != "" {
			gpuLabel += " \u2014 WebKit: " + v.gpuAccelNote
		}
		items = append(items,
			MenuItem{Label: gpuLabel, Action: ActionGPUAccelToggle},
			MenuItem{Separator: true},
		)
	}

	if v.keepSessionsEnabled != nil {
		items = append(items,
			MenuItem{Label: v.keepSessionsLabel(), Action: ActionKeepSessionsToggle},
			MenuItem{Separator: true},
		)
	}

	if v.windowOpacity != nil {
		for _, p := range windowOpacityPresets {
			active := math.Abs(*v.windowOpacity-p.value) < 1e-9
			items = append(items, MenuItem{
				Label:  windowOpacityLabel(p.pct, active, v.windowOpacityLive),
				Action: p.action,
			})
		}
		items = append(items, MenuItem{Separator: true})
	}
	return items
}

func guardNeedsTooltip(tamper bool, status string, enabled bool) bool {
	return tamper || status == "attention" || !enabled || status == "disabled"
}

func (v *viewSnapshot) guardTooltip() (string, bool) {
	if p := v.protectionStatus; p != nil && p.Present && guardNeedsTooltip(p.IsTamper(), p.Status, p.Enabled) {
		return p.Tooltip(), true
	}
	if m := v.memoryProtectionStatus; m != nil && m.Present && guardNeedsTooltip(m.IsTamper(), m.Status, m.Enabled) {
		return m.Tooltip(), true
	}
	return "", false
}

func (s *State) Tooltip() string {
	v := s.snapshot()
	if v.starting {
		return "Starting SigmaShake..."
	}
	if v.updateReady {
		if v.updateVersion != "" {
			return fmt.Sprintf("Update ready v%s", v.updateVersion)
		}
		return "Update ready"
	}
	if tip, ok := v.guardTooltip(); ok {
		return tip
	}
	if v.pendingApprovalCount != nil && *v.pendingApprovalCount > 0 {
		tip := fmt.Sprintf("Approvals pending: %d", *v.pendingApprovalCount)
		if bd := attention.FormatBreakdown(v.pendingBreakdown); bd != "" {
			tip += " " + bd
		}
		return tip
	}
	return ""
}

var handlerActions = map[Action]bool{
	ActionOpen:             true,
	ActionWorkspace:        true,
	ActionPlugins:          true,
	ActionReload:           true,
	ActionWizard:           true,
	ActionFeedback:         true,
	ActionApplyUpdate:      true,
	ActionUpdateSsg:        true,
	ActionConfigGuard:      true,
	ActionMemoryGuard:      true,
	ActionAutostartToggle:  true,
	ActionGPUAccelToggle:   true,
	ActionWindowOpacity100: true,
	ActionWindowOpacity80:  true,
	ActionWindowOpacity65:  true,
	ActionWindowOpacity50:  true,
	ActionWindowOpacity35:  true,
	ActionRollback:         true,
	ActionQuitAndStop:      true,

	ActionChangeGovernedFolder: true,
	ActionKeepSessionsToggle:   true,
	ActionShowWindow:           true,
}

func IsHandlerAction(action Action) bool {
	return handlerActions[action]
}

func (s *State) Dispatch(ctx context.Context, action Action) {
	if handlerActions[action] {
		s.handler.HandleTrayAction(action)
		return
	}
	switch action {
	case ActionLogs:
		_ = trayOpenExternal(daemon.LogPathForToday())
	case ActionSite, ActionPrivacy, ActionDocs:
		_ = trayOpenExternal(TargetForAction(action))
	case ActionAbout:
		msg := fmt.Sprintf("SigmaShake Desktop\nVersion: %s\nBundle: com.sigmashake.desktop", appVersion())
		trayMessageDialog(ctx, runtime.MessageDialogOptions{
			Type:    runtime.InfoDialog,
			Title:   "About SigmaShake Desktop",
			Message: msg,
		})
	case ActionNewWindow:
		s.handler.HandleTrayAction(ActionOpen)
	case ActionQuit:
		s.handler.HandleTrayAction(ActionQuit)
		trayQuit(ctx)
	default:
		dispatchWindowControl(ctx, action)
	}
}

func dispatchWindowControl(ctx context.Context, action Action) {
	switch action {
	case ActionCloseWindow:
		trayWindowHide(ctx)
	case ActionMinimize:
		trayWindowMinimise(ctx)
	case ActionZoom:
		trayWindowMaximise(ctx)
	case ActionToggleDevTools:
		if !trayToggleDevtools() {
			daemon.LogLinePublic("toggle-devtools: the inspector is off in this build (set SSG_DESKTOP_DEVTOOLS=1 to turn it on)")
		}
	}
}

func appVersion() string {
	return "dev"
}
