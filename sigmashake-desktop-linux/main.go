package main

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/appicon"
	"github.com/sigmashakeinc/ssg-desktop/internal/assetsec"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/headless"
	"github.com/sigmashakeinc/ssg-desktop/internal/legacylaunch"
	"github.com/sigmashakeinc/ssg-desktop/internal/parity"
	"github.com/sigmashakeinc/ssg-desktop/internal/prefs"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"github.com/sigmashakeinc/ssg-desktop/internal/update"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed frontend/setup
var setupAssets embed.FS

//go:embed frontend/wizard
var wizardAssets embed.FS

func main() {
	if runHeadlessFlags(os.Args[1:]) {
		return
	}

	if !bindingsBuild {
		enforceReadOnlyVolume()
	}

	if !bindingsBuild {
		armCrashCapture()
	}

	applyStartupPreferences()

	pendingArgs := os.Args[1:]

	if applyStagedUpdateOnRealStart(bindingsBuild, applyStagedUpdate) {
		return
	}

	app := NewApp(pendingArgs)

	trayCtx, trayCancel := context.WithCancel(context.Background())
	_ = trayCancel
	earlyState := tray.NewState(trayCtx, trayActions{app: app}, nil)
	app.trayState = earlyState

	if !bindingsBuild {
		defer app.armSignalShutdown()()
	}

	err := wails.Run(appOptions(app))
	if err != nil {
		log.Fatalf("wails.Run failed: %v", err)
	}

	daemon.EnsureStopped(app.currentHandles())
}

var headlessFlagHandlers = []func([]string) bool{
	runParitySelfCheckCLI,
	runSsfwSelfCheckCLI,
	runAttentionSelfCheckCLI,
	runHeadlessCLI,
	runPathRegCLI,
	runRollbackCLI,
}

func runHeadlessFlags(args []string) bool {
	for _, handle := range headlessFlagHandlers {
		if handle(args) {
			return true
		}
	}
	return false
}

func applyStartupPreferences() {
	p, err := prefs.Load()
	if err != nil {
		log.Printf("prefs.Load failed (continuing with defaults): %v", err)
	}

	var shellSet []string
	if backend, ok := winopts.ResolveGdkBackend(os.Getenv, p.Backend); ok {
		_ = os.Setenv("GDK_BACKEND", backend)
		shellSet = append(shellSet, "GDK_BACKEND")
	}

	policy := winopts.GPUAccelPolicy(os.Getenv, p.GPUAccel)
	if winopts.ForceDMABufRenderer(os.Getenv, policy) {
		_ = os.Setenv("WEBKIT_FORCE_DMABUF_RENDERER", "1")
		shellSet = append(shellSet, "WEBKIT_FORCE_DMABUF_RENDERER")
	}
	daemon.SetShellInjectedEnv(shellSet...)
	webview.SetHardwareAccelPolicy(policy)
}

func applyStagedUpdate() bool {
	applied, err := update.ApplyStagedUpdateIfReady(Version)
	if err != nil {
		log.Printf("staged update apply failed (continuing on current version): %v", err)
		return false
	}
	return applied
}

func applyStagedUpdateOnRealStart(bindings bool, apply func() bool) bool {
	if bindings {
		return false
	}
	return apply()
}

func withAppIconRegistration(startup func(context.Context)) func(context.Context) {
	return func(ctx context.Context) {
		registerAppIcon()
		migrateLegacyLaunchers()
		startup(ctx)
	}
}

func registerAppIcon() {
	path, wrote, err := appicon.EnsureInstalled()
	if err != nil {
		log.Printf("app icon registration failed (continuing without it): %v", err)
		return
	}
	if wrote {
		log.Printf("app icon registered: %s", path)
	}
}

var legacyMigrate = func() (legacylaunch.Result, error) {
	exe, err := os.Executable()
	if err != nil {
		return legacylaunch.Result{}, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return legacylaunch.Result{}, err
	}
	dirs, err := legacylaunch.DefaultDirs()
	if err != nil {
		return legacylaunch.Result{}, err
	}
	return legacylaunch.Migrate(dirs, exe)
}

func migrateLegacyLaunchers() {
	res, err := legacyMigrate()
	if err != nil {
		daemon.LogLinePublic("legacy launcher migration: " + legacylaunch.OneLine(err))
	}
	if len(res.Changed) > 0 {
		daemon.LogLinePublic("legacy launcher migration: updated " + strings.Join(res.Changed, ", "))
	}
}

func runParitySelfCheckCLI(args []string) bool {
	for _, a := range args {
		if a == "--parity-selfcheck" {
			name := parity.BinaryNameFromArgv0(os.Args[0])
			parity.EngineVersion = engineVersionText
			code := parity.RunSelfCheck(name, Version, os.Stdout)
			exitFn(code)
			return true
		}
	}
	return false
}

func runAttentionSelfCheckCLI(args []string) bool {
	code, handled := attentionSelfCheck(args, os.Stdout, os.Stderr)
	if !handled {
		return false
	}
	os.Exit(code)
	return true
}

var (
	headlessDeps           = headless.DefaultDeps
	headlessOut  io.Writer = os.Stdout
)

func runHeadlessCLI(args []string) bool {
	handled, _ := headless.Run(args, Version, headlessDeps(), headlessOut)
	return handled
}

func runRollbackCLI(args []string) bool {
	for _, a := range args {
		switch a {
		case "--rollback-check":
			rollbackCheckMain()
			return true
		case "--rollback":
			rollbackRunMain()
			return true
		}
	}
	return false
}

var exitFn = os.Exit

func rollbackFail(err error) {
	fmt.Fprintf(os.Stderr, "[SigmaShakeDesktop] %s\n", err.Error())
	exitFn(1)
}

func rollbackCheckMain() {
	res, err := update.RollbackCheck()
	if err != nil {
		rollbackFail(err)
		return
	}
	fmt.Printf("Would restore SigmaShake Desktop %s (you have %s).\nRetained at %s, recorded %s.\n",
		res.PreviousVersion, Version, res.RetainedBinary, res.RecordedAt.Format(time.RFC3339))
}

func rollbackRunMain() {
	res, err := update.RollbackRun()
	if err != nil {
		rollbackFail(err)
		return
	}
	fmt.Printf("SigmaShake Desktop rolled back to %s (restored from %s, recorded %s).\n",
		res.PreviousVersion, res.RetainedBinary, res.RecordedAt.Format(time.RFC3339))
}

var screenComposited = winopts.ScreenComposited

func appOptions(app *App) *options.App {
	p, _ := prefs.Load()
	opacity, translucent := winopts.ResolveWindowGlass(os.Getenv, p.WindowOpacity, screenComposited())
	bgAlpha := uint8(255)
	if translucent {
		bgAlpha = winopts.BackgroundAlpha(opacity)
	}

	app.hostInfo = DesktopHostInfo{
		Platform:           "linux",
		Glass:              translucent,
		ReduceTransparency: false,
		Opacity:            opacity,
		OpacityLive:        translucent,
	}

	var linuxOpts *linux.Options
	if translucent {
		linuxOpts = &linux.Options{
			WindowIsTranslucent: true,
		}
	}

	hideOnClose := hasTrayHost()
	closeMode := "window close: quit (no tray host)"
	if hideOnClose {
		closeMode = "window close: hide to tray (tray host present)"
	}
	app.closeModeLine = closeMode
	if app.trayState != nil {
		app.trayState.SetHostDecision(hideOnClose)
	}
	log.Print(closeMode)

	return &options.App{
		Title:  "SigmaShake Desktop",
		Width:  540,
		Height: 480,

		MinWidth:  200,
		MinHeight: 150,

		AssetServer: &assetserver.Options{
			Assets:     mustSub(setupAssets, "frontend/setup"),
			Handler:    wizardAssetHandler(),
			Middleware: assetMiddleware(),
		},

		HideWindowOnClose: hideOnClose,

		BackgroundColour: &options.RGBA{R: 18, G: 18, B: 18, A: bgAlpha},

		Bind: []interface{}{
			boundSurface(app),
		},

		OnStartup:  withAppIconRegistration(app.startup),
		OnDomReady: app.domReady,
		OnShutdown: app.shutdown,

		Logger:   logger.NewDefaultLogger(),
		LogLevel: logger.INFO,

		Linux: linuxOpts,

		Mac: &mac.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			About: &mac.AboutInfo{
				Title:   "SigmaShake Desktop",
				Message: "AI governance and guardrails for your coding agents.",
			},
		},

		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
			IsZoomControlEnabled: false,
			EnableSwipeGestures:  false,
			Theme:                windows.SystemDefault,
			WebviewUserDataPath:  "",
		},

		EnableDefaultContextMenu: true,

		Menu: appMenuFor(app, webview.DevtoolsAllowed(os.Getenv, Version)),
	}
}

var hasTrayHost = tray.HostAvailable

func assetMiddleware() assetserver.Middleware {
	policy := assetsec.Middleware(daemon.LogSecurityEvent)
	return func(next http.Handler) http.Handler {
		return frameGuardMiddleware(policy(next))
	}
}

func mustSub(fsys embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		log.Fatalf("embed sub %s: %v", dir, err)
	}
	return sub
}

func wizardAssetHandler() http.Handler {
	return http.StripPrefix("/wizard", http.FileServer(http.FS(mustSub(wizardAssets, "frontend/wizard"))))
}
