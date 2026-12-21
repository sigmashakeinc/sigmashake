package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-desktop/internal/assetsec"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/shellrpc"
	"github.com/sigmashakeinc/ssg-desktop/internal/ssfwview"
	"github.com/sigmashakeinc/ssg-desktop/internal/update"
	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
	"sigmashake.com/ssfw/generated/ssfw"
)

const (
	ssfwFlag = "--ssfw-selfcheck"

	ssfwWailsOrigin = "wails://wails"

	ssfwSelfCheckOrigin = "http://127.0.0.1:5599"

	ssfwSelfCheckPort = 5599

	windowSetup  = "setup"
	windowWizard = "wizard"
	windowMain   = "main"
)

var (
	ssfwInFlatpak = update.IsFlatpak

	installSsfwBridge = ssfwview.Install

	ensureFrameGuard = ssfwview.EnsureFrameGuard

	rearmFrameGuard = ssfwview.RearmFrameGuard
)

type invoker struct{ app *App }

func (i invoker) Invoke(envelope string) string {
	raw, refusal, ok := ssfwview.GuardInvoke(envelope)
	if !ok {
		return refusal
	}
	return i.app.Invoke(raw)
}

func frameGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isDocumentRequest(r) {
			rearmFrameGuard()
		}
		ensureFrameGuard()
		next.ServeHTTP(w, r)
	})
}

func isDocumentRequest(r *http.Request) bool {
	path := r.URL.Path
	if r.Method != http.MethodGet || path == assetsec.ReportPath {
		return false
	}
	if strings.HasSuffix(path, "/") {
		return true
	}
	last := path[strings.LastIndex(path, "/")+1:]
	return !strings.Contains(last, ".") || strings.HasSuffix(last, ".html")
}

func retryFrameGuardOnNavigation() {
	rearmFrameGuard()
	ensureFrameGuard()
}

func boundSurface(app *App) any {
	type App struct{ invoker }
	return &App{invoker{app: app}}
}

func ssfwLane() ssfw.Lane {
	if ssfwInFlatpak() {
		return ssfw.LaneFlatpak
	}
	return ssfw.LaneDirect
}

type ssfwState struct {
	once       sync.Once
	dispatcher *ssfw.Dispatcher

	pageMu  sync.Mutex
	pageURL string

	dropLogged sync.Map
}

func (a *App) ssfwDispatcher() *ssfw.Dispatcher {
	a.bridge.once.Do(func() {
		a.bridge.dispatcher, _ = ssfw.NewDispatcher(&ssfwHost{app: a}, ssfw.Config{
			HostVersion: Version,
		})
	})
	return a.bridge.dispatcher
}

func (a *App) ssfwContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) setPage(target string) {
	a.bridge.pageMu.Lock()
	a.bridge.pageURL = target
	a.bridge.pageMu.Unlock()
}

func (a *App) currentPage() string {
	a.bridge.pageMu.Lock()
	defer a.bridge.pageMu.Unlock()
	return a.bridge.pageURL
}

func ssfwWindowFor(page string) (window, origin string) {
	u, err := url.Parse(page)
	if err != nil {
		return "", ""
	}
	if u.Scheme == "" && u.Host == "" {
		switch {
		case u.Path == "" || u.Path == "/":
			return windowSetup, ssfwWailsOrigin
		case u.Path == "/wizard" || strings.HasPrefix(u.Path, "/wizard/"):
			return windowWizard, ssfwWailsOrigin
		}
		return "", ""
	}
	if o := shellrpc.PageOrigin(page); o != "" {
		return windowMain, o
	}
	return "", ""
}

func (a *App) wailsCallContext() ssfw.CallContext {
	window, origin := ssfwWindowFor(a.currentPage())
	return ssfw.CallContext{Window: window, Os: ssfw.OsLinux, Lane: ssfwLane(), Origin: origin, LivePort: ssfwLivePort()}
}

func ssfwLivePort() int {
	port, _ := winopts.LiveDashboardPort()
	return port
}

func (a *App) dispatchMain(raw, origin string) string {
	return a.ssfwDispatcher().Dispatch(a.ssfwContext(), raw, ssfw.CallContext{
		Window: windowMain, Os: ssfw.OsLinux, Lane: ssfwLane(), Origin: origin, LivePort: ssfwLivePort(),
	})
}

func (a *App) wireSsfw() {
	ssfwview.SetDispatch(a.dispatchMain)
}

func (a *App) armSsfwBridge() {
	if err := installSsfwBridge(); err != nil {
		daemon.LogLinePublic("ssfw-bridge: install failed: " + err.Error())
	}
}

const selfCheckEnvelope = `{"v":1,"id":"sc","method":"ssfwSelfCheck","params":{}}`

func runSsfwSelfCheckCLI(args []string) bool {
	for _, a := range args {
		if a == ssfwFlag {
			exitFn(ssfwSelfCheck(os.Stdout, os.Stderr))
			return true
		}
	}
	return false
}

func ssfwSelfCheck(out, errOut io.Writer) int {
	return ssfwSelfCheckCall(out, errOut, ssfw.CallContext{
		Window: windowMain, Os: ssfw.OsLinux, Lane: ssfw.LaneDev, Origin: ssfwSelfCheckOrigin, LivePort: ssfwSelfCheckPort,
	})
}

func ssfwSelfCheckCall(out, errOut io.Writer, call ssfw.CallContext) int {
	reply := NewApp(nil).ssfwDispatcher().Dispatch(context.Background(), selfCheckEnvelope, call)
	var envelope struct {
		Ok     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	var result struct {
		Ok bool `json:"ok"`
	}
	if json.Unmarshal([]byte(reply), &envelope) != nil || !envelope.Ok || json.Unmarshal(envelope.Result, &result) != nil {
		fmt.Fprintf(errOut, "ssfw selfcheck: the dispatcher refused the call: %q\n", envelope.Error.Code)
		return 1
	}
	fmt.Fprintln(out, string(envelope.Result))
	if !result.Ok {
		return 1
	}
	return 0
}

const (
	splashWindowWidth  = 540
	splashWindowHeight = 480
	wizardWindowWidth  = 1040
	wizardWindowHeight = 760
)

func windowSizeFor(previousPage, nextPage string) (width, height int, resize bool) {
	from, _ := ssfwWindowFor(previousPage)
	to, _ := ssfwWindowFor(nextPage)
	if from == to || (from != windowSetup && from != windowWizard) {
		return 0, 0, false
	}
	switch to {
	case windowWizard:
		return wizardWindowWidth, wizardWindowHeight, true
	case windowSetup:
		return splashWindowWidth, splashWindowHeight, true
	}
	return 0, 0, false
}
