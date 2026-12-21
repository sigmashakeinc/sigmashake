package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"sigmashake.com/ssfw/generated/ssfw"
)

const (
	ssfwMaxErrorRunes = 4000
	ssfwMaxLogRunes   = 262144
	ssfwMaxReason     = 1000
	ssfwMaxVersion    = 64
)

type ssfwHost struct{ app *App }

var _ ssfw.Host = (*ssfwHost)(nil)

func ptrTo[T any](v T) *T { return &v }

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

var legacyLimits = map[string]int{
	"error":             ssfwMaxErrorRunes,
	"equivalentCommand": ssfwMaxErrorRunes,
	"log":               ssfwMaxLogRunes,
	"reason":            ssfwMaxReason,
}

func fromLegacy[R any](m map[string]interface{}) (R, error) {
	for key, limit := range legacyLimits {
		if s, ok := m[key].(string); ok {
			m[key] = clipRunes(s, limit)
		}
	}
	return recode[R](m)
}

func recode[R any](v any) (R, error) {
	var out R
	raw, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (h *ssfwHost) GetStartupStatus(_ context.Context, _ ssfw.GetStartupStatusParams) (ssfw.GetStartupStatusResult, error) {
	s := h.app.GetStartupStatus()
	if s == nil {
		return ssfw.GetStartupStatusResult{HasStatus: false}, nil
	}
	return ssfw.GetStartupStatusResult{HasStatus: true, Status: contractStartupStatus(*s)}, nil
}

func contractStartupStatus(s SetupStatus) *ssfw.GetStartupStatusResultStatus {
	out := &ssfw.GetStartupStatusResultStatus{Status: s.Status}
	switch s.Status {
	case "resolving", "starting-daemon", "downloading-ssg", "ready", "error":
	default:
		out.Status = "error"
	}
	if stage, ok := contractStage(s.Stage); ok && out.Stage == nil {
		out.Stage = ptrTo(stage)
	}
	if s.Message != "" {
		out.Message = ptrTo(clipRunes(s.Message, ssfwMaxErrorRunes))
	}
	if s.Percent > 0 {
		out.Percent = ptrTo(min(s.Percent, 100))
	}
	if s.Bytes > 0 {
		out.Bytes = ptrTo(s.Bytes)
	}
	if s.Total != nil && *s.Total >= 0 {
		out.Total = ptrTo(*s.Total)
	}
	return out
}

func contractStage(stage string) (string, bool) {
	switch stage {
	case "ssg-not-found", "daemon-spawn-failed", "daemon-failed", "window-failed":
		return stage, true
	case "lifecycle-marker-blocked":
		return "daemon-failed", true
	}
	return "", false
}

func (h *ssfwHost) GetAppInfo(_ context.Context, _ ssfw.GetAppInfoParams) (ssfw.GetAppInfoResult, error) {
	version, _ := h.app.GetAppInfo()["version"].(string)
	return ssfw.GetAppInfoResult{Version: clipRunes(version, ssfwMaxVersion)}, nil
}

func (h *ssfwHost) GetPendingNavigation(_ context.Context, _ ssfw.GetPendingNavigationParams) (ssfw.GetPendingNavigationResult, error) {
	url, _ := h.app.GetPendingNavigation()["url"].(string)
	return ssfw.GetPendingNavigationResult{Url: url}, nil
}

func (h *ssfwHost) OpenStartupLog(_ context.Context, _ ssfw.OpenStartupLogParams) (ssfw.OpenStartupLogResult, error) {
	return fromLegacy[ssfw.OpenStartupLogResult](h.app.OpenStartupLog())
}

func (h *ssfwHost) RetryStartup(_ context.Context, _ ssfw.RetryStartupParams) (ssfw.RetryStartupResult, error) {
	return fromLegacy[ssfw.RetryStartupResult](h.app.RetryStartup())
}

func (h *ssfwHost) SetTermsAccepted(_ context.Context, p ssfw.SetTermsAcceptedParams) (ssfw.SetTermsAcceptedResult, error) {
	return fromLegacy[ssfw.SetTermsAcceptedResult](h.app.SetTermsAccepted(p.Version))
}

func (h *ssfwHost) SetProfile(_ context.Context, p ssfw.SetProfileParams) (ssfw.SetProfileResult, error) {
	return fromLegacy[ssfw.SetProfileResult](h.app.SetProfile(p.Profile))
}

func (h *ssfwHost) ListAgents(_ context.Context, _ ssfw.ListAgentsParams) (ssfw.ListAgentsResult, error) {
	out, err := fromLegacy[ssfw.ListAgentsResult](h.app.ListAgents())
	if out.Agents == nil {
		out.Agents = []ssfw.ListAgentsResultAgentsItem{}
	}
	return out, err
}

func (h *ssfwHost) SetAgent(_ context.Context, p ssfw.SetAgentParams) (ssfw.SetAgentResult, error) {
	return fromLegacy[ssfw.SetAgentResult](h.app.SetAgent(p.Agent))
}

func (h *ssfwHost) SkipAgent(_ context.Context, _ ssfw.SkipAgentParams) (ssfw.SkipAgentResult, error) {
	return fromLegacy[ssfw.SkipAgentResult](h.app.SkipAgent())
}

func (h *ssfwHost) FinishWizard(_ context.Context, _ ssfw.FinishWizardParams) (ssfw.FinishWizardResult, error) {
	return fromLegacy[ssfw.FinishWizardResult](h.app.FinishWizard())
}

func (h *ssfwHost) FinishWizardToPath(_ context.Context, p ssfw.FinishWizardToPathParams) (ssfw.FinishWizardToPathResult, error) {
	path := "/"
	if p.Path != nil && strings.HasPrefix(*p.Path, "/") {
		path = *p.Path
	}
	return fromLegacy[ssfw.FinishWizardToPathResult](h.app.FinishWizardToPath(path))
}

func (h *ssfwHost) MarkComplete(_ context.Context, _ ssfw.MarkCompleteParams) (ssfw.MarkCompleteResult, error) {
	return fromLegacy[ssfw.MarkCompleteResult](h.app.MarkComplete())
}

func (h *ssfwHost) GetWizardState(_ context.Context, _ ssfw.GetWizardStateParams) (ssfw.GetWizardStateResult, error) {
	return recode[ssfw.GetWizardStateResult](h.app.GetWizardState())
}

func (h *ssfwHost) GetAgentToggles(_ context.Context, p ssfw.GetAgentTogglesParams) (ssfw.GetAgentTogglesResult, error) {
	legacy, err := recode[struct {
		Ok           bool    `json:"ok"`
		Error        *string `json:"error"`
		FallbackUsed *bool   `json:"fallbackUsed"`
		Resolved     *struct {
			Hooks map[string]bool                  `json:"hooks"`
			Mcp   map[string]WizardMcpServerToggle `json:"mcp"`
		} `json:"resolved"`
	}](h.app.GetAgentToggles(p.AgentId))
	if err != nil {
		return ssfw.GetAgentTogglesResult{}, err
	}
	out := ssfw.GetAgentTogglesResult{Ok: legacy.Ok, FallbackUsed: legacy.FallbackUsed}
	if legacy.Error != nil {
		out.Error = ptrTo(clipRunes(*legacy.Error, ssfwMaxErrorRunes))
	}
	if legacy.Resolved != nil {
		out.Resolved = contractResolvedToggles(legacy.Resolved.Hooks, legacy.Resolved.Mcp)
	}
	return out, nil
}

func contractResolvedToggles(hooks map[string]bool, mcp map[string]WizardMcpServerToggle) *ssfw.GetAgentTogglesResultResolved {
	out := &ssfw.GetAgentTogglesResultResolved{
		Hooks: make([]ssfw.GetAgentTogglesResultResolvedHooksItem, 0, len(hooks)),
		Mcp:   make([]ssfw.GetAgentTogglesResultResolvedMcpItem, 0, len(mcp)),
	}
	for _, id := range sortedKeys(hooks) {
		out.Hooks = append(out.Hooks, ssfw.GetAgentTogglesResultResolvedHooksItem{Id: id, Enabled: hooks[id]})
	}
	for _, id := range sortedKeys(mcp) {
		groups := mcp[id].ToolGroups
		if groups == nil {
			groups = []string{}
		}
		out.Mcp = append(out.Mcp, ssfw.GetAgentTogglesResultResolvedMcpItem{Id: id, Enabled: mcp[id].Enabled, ToolGroups: groups})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (h *ssfwHost) SetAgentToggles(_ context.Context, p ssfw.SetAgentTogglesParams) (ssfw.SetAgentTogglesResult, error) {
	changes := map[string]interface{}{}
	if p.Changes.Hooks != nil {
		hooks := make(map[string]bool, len(*p.Changes.Hooks))
		for _, item := range *p.Changes.Hooks {
			hooks[item.Id] = item.Enabled
		}
		changes["hooks"] = hooks
	}
	if p.Changes.Mcp != nil {
		mcp := make(map[string]interface{}, len(*p.Changes.Mcp))
		for _, item := range *p.Changes.Mcp {
			entry := map[string]interface{}{}
			if item.Enabled != nil {
				entry["enabled"] = *item.Enabled
			}
			if item.ToolGroups != nil {
				entry["toolGroups"] = *item.ToolGroups
			}
			mcp[item.Id] = entry
		}
		changes["mcp"] = mcp
	}
	return fromLegacy[ssfw.SetAgentTogglesResult](h.app.SetAgentToggles(p.AgentId, changes))
}

func (h *ssfwHost) ListHubRulesets(_ context.Context, p ssfw.ListHubRulesetsParams) (ssfw.ListHubRulesetsResult, error) {
	query := ""
	if p.Query != nil {
		query = *p.Query
	}
	out, err := fromLegacy[ssfw.ListHubRulesetsResult](h.app.ListHubRulesets(query))
	if out.Rulesets != nil {
		items := *out.Rulesets
		for i := range items {
			if items[i].Technologies == nil {
				items[i].Technologies = []string{}
			}
		}
	}
	return out, err
}

func (h *ssfwHost) GetInitPlan(_ context.Context, p ssfw.GetInitPlanParams) (ssfw.GetInitPlanResult, error) {
	out, err := fromLegacy[ssfw.GetInitPlanResult](h.app.GetInitPlan(
		derefOr(p.ProjectDir, ""), derefOr(p.Client, ""),
		derefOr(p.NoSmart, false), derefOr(p.NoRules, false), derefOr(p.NoDevkit, false), p.SelfProtection))
	if out.Plan != nil {
		normalizePlan(out.Plan)
	}
	return out, err
}

func derefOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

func normalizeAdapters(plan *ssfw.GetInitPlanResultPlan) {
	if plan.Adapters == nil {
		plan.Adapters = []ssfw.GetInitPlanResultPlanAdaptersItem{}
	}
	for i := range plan.Adapters {
		if plan.Adapters[i].Touches == nil {
			plan.Adapters[i].Touches = []string{}
		}
	}
}

func normalizeFiles(plan *ssfw.GetInitPlanResultPlan) {
	if plan.Files == nil {
		plan.Files = []ssfw.GetInitPlanResultPlanFilesItem{}
	}
	for i := range plan.Files {
		if d := plan.Files[i].PredictedDiff; d != nil && d.Hunks == nil {
			d.Hunks = []ssfw.GetInitPlanResultPlanFilesItemPredictedDiffHunksItem{}
		}
	}
}

func normalizePlan(plan *ssfw.GetInitPlanResultPlan) {
	normalizeAdapters(plan)
	if plan.Docs == nil {
		plan.Docs = []ssfw.GetInitPlanResultPlanDocsItem{}
	}
	normalizeFiles(plan)
	if plan.Devkit != nil && plan.Devkit.Tools == nil {
		plan.Devkit.Tools = []ssfw.GetInitPlanResultPlanDevkitToolsItem{}
	}
	if plan.SmartDetection.Rulesets == nil {
		plan.SmartDetection.Rulesets = []string{}
	}
}

func (h *ssfwHost) GetDefaultProjectDir(_ context.Context, _ ssfw.GetDefaultProjectDirParams) (ssfw.GetDefaultProjectDirResult, error) {
	return fromLegacy[ssfw.GetDefaultProjectDirResult](h.app.GetDefaultProjectDir())
}

func (h *ssfwHost) PickDirectory(_ context.Context, p ssfw.PickDirectoryParams) (ssfw.PickDirectoryResult, error) {
	return fromLegacy[ssfw.PickDirectoryResult](h.app.PickDirectory(derefOr(p.StartDir, ""), derefOr(p.Title, "")))
}

const termsVersion = "2026-06-13"

const errTermsNotAccepted = "Apache-2.0 terms not accepted. Tick the checkbox and try again."

func (h *ssfwHost) RunInstall(_ context.Context, p ssfw.RunInstallParams) (ssfw.RunInstallResult, error) {
	if derefOr(p.AcceptTerms, false) {
		if res := h.app.SetTermsAccepted(termsVersion); res["ok"] != true {
			msg := "Could not record the acceptance of the Apache-2.0 terms."
			if e, ok := res["error"].(string); ok && e != "" {
				msg += " " + e
			}
			return ssfw.RunInstallResult{Ok: false, Error: ptrTo(clipRunes(msg, ssfwMaxErrorRunes))}, nil
		}
	}
	if !h.app.termsAcceptedThisSession {
		daemon.LogLinePublic("runInstall refused: Apache-2.0 terms not accepted this session")
		return ssfw.RunInstallResult{Ok: false, Error: ptrTo(errTermsNotAccepted)}, nil
	}
	return fromLegacy[ssfw.RunInstallResult](h.app.RunInstall(
		derefOr(p.ProjectDir, ""), derefOr(p.Client, ""),
		derefOr(p.NoSmart, false), derefOr(p.NoRules, false), derefOr(p.NoDevkit, false), p.SelfProtection,
		derefOr(p.HubRulesets, nil), p.CreateShortcut, p.StartAtLogin))
}

func (h *ssfwHost) SaveBlobDownload(_ context.Context, p ssfw.SaveBlobDownloadParams) (ssfw.SaveBlobDownloadResult, error) {
	path, err := h.app.SaveBlobDownload(p.Filename, p.ContentB64)
	return ssfw.SaveBlobDownloadResult{Path: path}, err
}

func (h *ssfwHost) DesktopHostInfo(_ context.Context, _ ssfw.DesktopHostInfoParams) (ssfw.DesktopHostInfoResult, error) {
	info := h.app.hostInfoSnapshot()
	return ssfw.DesktopHostInfoResult{
		Glass:              info.Glass,
		Opacity:            info.Opacity,
		Platform:           info.Platform,
		ReduceTransparency: info.ReduceTransparency,
	}, nil
}

func (h *ssfwHost) SetWindowOpacity(_ context.Context, p ssfw.SetWindowOpacityParams) (ssfw.SetWindowOpacityResult, error) {
	res := h.app.setWindowOpacity(p.Opacity)
	ok, _ := res["ok"].(bool)
	opacity, _ := res["opacity"].(float64)
	return ssfw.SetWindowOpacityResult{Ok: ok, Opacity: opacity}, nil
}

func (h *ssfwHost) GetHostLane(_ context.Context, _ ssfw.GetHostLaneParams) (ssfw.GetHostLaneResult, error) {
	return ssfw.GetHostLaneResult{Os: string(ssfw.OsLinux), Lane: string(ssfwLane())}, nil
}

var errNoTray = errors.New("ssfw action: the tray is not ready")

var handleAppAction = (*App).handleTrayAction

type ssfwActions struct{ app *App }

var _ ssfw.ActionHandler = ssfwActions{}

func (s ssfwActions) run(ctx context.Context, action tray.Action) error {
	if tray.IsHandlerAction(action) || action == tray.ActionQuit {
		handleAppAction(s.app, action)
		return nil
	}
	state := s.app.trayState
	if state == nil {
		return fmt.Errorf("%w (%s)", errNoTray, action)
	}
	if s.app.ctx != nil {
		ctx = s.app.ctx
	}
	state.Dispatch(ctx, action)
	return nil
}

func (s ssfwActions) NewWindow(ctx context.Context) error { return s.run(ctx, tray.ActionNewWindow) }
func (s ssfwActions) CloseWindow(ctx context.Context) error {
	return s.run(ctx, tray.ActionCloseWindow)
}
func (s ssfwActions) Minimize(ctx context.Context) error { return s.run(ctx, tray.ActionMinimize) }
func (s ssfwActions) Zoom(ctx context.Context) error     { return s.run(ctx, tray.ActionZoom) }
func (s ssfwActions) ToggleDevtools(ctx context.Context) error {
	return s.run(ctx, tray.ActionToggleDevTools)
}

func (s ssfwActions) ChangeGovernedFolder(ctx context.Context) error {
	return s.run(ctx, tray.ActionChangeGovernedFolder)
}

func (s ssfwActions) About(ctx context.Context) error { return s.run(ctx, tray.ActionAbout) }
func (s ssfwActions) ApplyUpdate(ctx context.Context) error {
	return s.run(ctx, tray.ActionApplyUpdate)
}
func (s ssfwActions) AutostartToggle(ctx context.Context) error {
	return s.run(ctx, tray.ActionAutostartToggle)
}
func (s ssfwActions) ConfigGuard(ctx context.Context) error {
	return s.run(ctx, tray.ActionConfigGuard)
}
func (s ssfwActions) Docs(ctx context.Context) error     { return s.run(ctx, tray.ActionDocs) }
func (s ssfwActions) Feedback(ctx context.Context) error { return s.run(ctx, tray.ActionFeedback) }
func (s ssfwActions) GpuAccelToggle(ctx context.Context) error {
	return s.run(ctx, tray.ActionGPUAccelToggle)
}

func (s ssfwActions) KeepSessionsToggle(ctx context.Context) error {
	return s.run(ctx, tray.ActionKeepSessionsToggle)
}
func (s ssfwActions) Logs(ctx context.Context) error { return s.run(ctx, tray.ActionLogs) }
func (s ssfwActions) MemoryGuard(ctx context.Context) error {
	return s.run(ctx, tray.ActionMemoryGuard)
}
func (s ssfwActions) Open(ctx context.Context) error { return s.run(ctx, tray.ActionOpen) }

func (s ssfwActions) PendingApproval(ctx context.Context) error {
	return s.run(ctx, tray.ActionOpen)
}
func (s ssfwActions) Plugins(ctx context.Context) error { return s.run(ctx, tray.ActionPlugins) }
func (s ssfwActions) Privacy(ctx context.Context) error { return s.run(ctx, tray.ActionPrivacy) }
func (s ssfwActions) Quit(ctx context.Context) error    { return s.run(ctx, tray.ActionQuit) }
func (s ssfwActions) QuitAndStop(ctx context.Context) error {
	return s.run(ctx, tray.ActionQuitAndStop)
}
func (s ssfwActions) Reload(ctx context.Context) error    { return s.run(ctx, tray.ActionReload) }
func (s ssfwActions) Rollback(ctx context.Context) error  { return s.run(ctx, tray.ActionRollback) }
func (s ssfwActions) Site(ctx context.Context) error      { return s.run(ctx, tray.ActionSite) }
func (s ssfwActions) UpdateSsg(ctx context.Context) error { return s.run(ctx, tray.ActionUpdateSsg) }
func (s ssfwActions) WindowOpacity100(ctx context.Context) error {
	return s.run(ctx, tray.ActionWindowOpacity100)
}
func (s ssfwActions) WindowOpacity35(ctx context.Context) error {
	return s.run(ctx, tray.ActionWindowOpacity35)
}
func (s ssfwActions) WindowOpacity50(ctx context.Context) error {
	return s.run(ctx, tray.ActionWindowOpacity50)
}
func (s ssfwActions) WindowOpacity65(ctx context.Context) error {
	return s.run(ctx, tray.ActionWindowOpacity65)
}
func (s ssfwActions) WindowOpacity80(ctx context.Context) error {
	return s.run(ctx, tray.ActionWindowOpacity80)
}
func (s ssfwActions) Wizard(ctx context.Context) error    { return s.run(ctx, tray.ActionWizard) }
func (s ssfwActions) Workspace(ctx context.Context) error { return s.run(ctx, tray.ActionWorkspace) }
