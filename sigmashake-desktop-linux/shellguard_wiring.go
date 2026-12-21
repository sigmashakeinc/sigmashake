package main

import (
	"context"
	"fmt"
	"net/url"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/shellguard"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const engineWarningTitle = "SigmaShake"

var (
	wireGuard          = webview.WireGuard
	guardEngineVersion = webview.EngineVersion
	guardWatchSleep    = shellguard.WatchSleep
	guardLog           = daemon.LogLinePublic
	guardReloadView    = webview.ReloadView
	guardLoadURI       = webview.LoadURI
	guardShowHTML      = webview.ShowHTML
	guardRunScript     = webview.RunScript
	guardServeAlive    = daemon.IsAlive
)

func engineVersionText() (version string, ok bool) {
	major, minor, ok := guardEngineVersion()
	if !ok {
		return "", false
	}
	return shellguard.WebKitVersion(major, minor), true
}

func (a *App) startShellGuard() {
	a.guard = shellguard.New(a.guardDeps())
	webview.SetGuardHandler(webview.GuardHandler{
		WebProcessTerminated: a.guard.OnWebProcessTerminated,
		LoadFinished:         a.guard.OnLoadFinished,
		LoadFailed:           a.guard.OnLoadFailed,
	})
	webview.RetryTarget = a.guardRetryTarget
	a.checkEngine()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	wakeCtx, stop := context.WithCancel(parent)
	a.stopWake.Store(&stop)
	go a.watchWake(wakeCtx, guardWatchSleep)
}

func (a *App) guardRetryTarget(uri string) string {
	origin := dashboardOrigin()
	if origin == "" || uri != origin+"/" || a.guard == nil || !a.guard.ErrorShown() || !a.dashboardShown() {
		return ""
	}
	target := a.currentPage()
	if sameDocumentURL(target, uri) {
		return ""
	}
	return target
}

func sameDocumentURL(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return documentKey(ua) == documentKey(ub)
}

func documentKey(u *url.URL) string {
	c := *u
	c.Fragment, c.RawFragment = "", ""
	if c.Path == "" {
		c.Path = "/"
	}
	return c.String()
}

func (a *App) guardDeps() shellguard.Deps {
	return shellguard.Deps{
		Reload:    a.guardReload,
		Navigate:  a.guardNavigate,
		ShowPage:  guardShowHTML,
		RunScript: guardRunScript,
		LivePort:  ssfwLivePort,
		Healthy:   a.serveHealthy,
		Log:       guardLog,
	}
}

func dashboardOrigin() string {
	port := ssfwLivePort()
	if port < 1 {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func (a *App) dashboardShown() bool {
	window, origin := ssfwWindowFor(a.currentPage())
	return window == windowMain && origin != "" && origin == dashboardOrigin()
}

func (a *App) guardReload() {
	if window, _ := ssfwWindowFor(a.currentPage()); window == windowMain && !a.dashboardShown() {
		guardLog("guard: the dashboard origin changed, the shell does not reload the old page")
		return
	}
	guardReloadView()
}

func (a *App) guardNavigate() {
	if a.dashboardShown() {
		guardLoadURI(a.currentPage())
	}
}

func (a *App) serveHealthy() bool {
	h := a.currentHandles()
	return h != nil && guardServeAlive(h)
}

func (a *App) onResume() {
	if a.guard != nil && a.dashboardShown() {
		a.guard.OnResume()
	}
}

func (a *App) watchWake(ctx context.Context, watch func(context.Context, func()) error) {
	if err := watch(ctx, a.onResume); err != nil {
		guardLog("wake: the refresh after sleep is off, logind is not reachable: " + err.Error())
	}
}

func (a *App) checkEngine() {
	version, ok := engineVersionText()
	if !ok {
		return
	}
	engine := shellguard.CheckEngine(version)
	guardLog(fmt.Sprintf("engine: floor=%s version=%s status=%s ok=%t",
		engine.Info.Floor, engine.Info.Version, engine.Info.Status, engine.Info.Ok))
	if engine.Warning != "" {
		go a.showEngineWarning(engine.Warning)
	}
}

func (a *App) showEngineWarning(text string) {
	_, _ = messageDialog(a.ctx, runtime.MessageDialogOptions{
		Type: runtime.WarningDialog, Title: engineWarningTitle, Message: text,
	})
}
