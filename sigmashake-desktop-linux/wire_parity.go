package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/attention"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/deeplink"
	"github.com/sigmashakeinc/ssg-desktop/internal/fileassoc"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/sigmashakeinc/ssg-desktop/internal/window"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var (
	forwardToRunning      = daemon.ForwardToRunningInstance
	startFocusServer      = daemon.StartFocusServer
	windowHide            = runtime.WindowHide
	wireFullscreen        = webview.WireFullscreen
	ensureFileAssoc       = fileassoc.EnsureRegistered
	newProductionNotifier = attention.NewProductionNotifier
	runAttentionSelfCheck = attention.RunSelfCheck
	wireLog               = daemon.LogLinePublic
)

var pendingOpensMu sync.Mutex

func launchArgRulesPath(arg string) (string, bool) {
	if hasOtherURLScheme(arg) {
		return "", false
	}
	p := arg
	if len(arg) >= 7 && strings.EqualFold(arg[:7], "file://") {
		fp, ok := localPathFromFileURL(arg)
		if !ok {
			return "", false
		}
		p = fp
	}
	if !strings.HasSuffix(strings.ToLower(p), ".rules") {
		return "", false
	}
	return p, true
}

func hasOtherURLScheme(arg string) bool {
	i := strings.Index(arg, "://")
	return i > 0 && !strings.Contains(arg[:i], "/") && !strings.EqualFold(arg[:i], "file")
}

func localPathFromFileURL(arg string) (string, bool) {
	u, err := url.Parse(arg)
	if err != nil || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
		return "", false
	}
	return u.Path, true
}

func (a *App) forwardAndQuit() {
	shown := deeplink.RedactAll(a.pendingArgs)
	if err := forwardToRunning(a.pendingArgs); err != nil {
		wireLog(fmt.Sprintf(
			"single-instance: another SigmaShake Desktop instance owns ~/.sigmashake/desktop.lock "+
				"- exiting this instance. not forwarded: %v (args: %v)", err, shown))
	} else {
		wireLog(fmt.Sprintf(
			"single-instance: another SigmaShake Desktop instance owns ~/.sigmashake/desktop.lock "+
				"- exiting this instance. forwarded launch args to the running instance: %v", shown))
	}
	if a.ctx != nil {
		windowHide(a.ctx)
	}
	exitFn(0)
}

func (a *App) startFocusIPC() {
	if _, err := startFocusServer(a.handleForwardedLaunch); err != nil {
		wireLog("single-instance: focus IPC is off: " + err.Error())
	}
}

func (a *App) raiseDashboardForLink() {
	ws, _ := daemon.LoadWizardState()
	if ws.SetupCompleted && a.currentHandles() != nil && a.currentPage() == "" {
		a.openMainDashboard("")
	}
}

func noteLaunchLink(args []string) bool {
	if !deeplink.Any(args) {
		return false
	}
	wireLog("open-url received (sigmashake:// deep link)")
	return true
}

func (a *App) handleForwardedLaunch(msg daemon.FocusMessage) {
	if noteLaunchLink(msg.Args) {
		a.raiseDashboardForLink()
	}
	pendingOpensMu.Lock()
	for _, arg := range msg.Args {
		p, ok := launchArgRulesPath(arg)
		if !ok {
			continue
		}
		if !filepath.IsAbs(p) && msg.Cwd != "" {
			p = filepath.Join(msg.Cwd, p)
		}
		if abs, err := filepath.Abs(p); err == nil {
			a.pendingFileOpens = append(a.pendingFileOpens, abs)
		}
	}
	pendingOpensMu.Unlock()
	a.flushPendingFileOpens()
	a.focusWindow()
}

func (a *App) newToastNotifier() attention.Notifier {
	return newProductionNotifier(attention.NotifierOptions{
		OnActivate: a.onToastActivate,
		Log:        wireLog,
	})
}

func (a *App) onToastActivate(string) {
	a.focusWindow()
	a.openMainDashboard("/approvals")
}

func (a *App) restoreWindowFrame(f window.Frame) {
	if ok, _ := window.PositionRestoreSupported(os.Getenv); ok {
		windowSetPosition(a.ctx, f.X, f.Y)
	} else {
		wireLog("window position restore skipped on native Wayland; size only")
	}
	windowSetSize(a.ctx, f.Width, f.Height)
}

type tokenFuncSetter interface {
	SetDaemonTokenFunc(fn func() string)
}

func wireUpdaterToken(s tokenFuncSetter) {
	s.SetDaemonTokenFunc(daemon.ReadDashboardToken)
}

func registerFileAssoc() {
	registerFileAssocWith(ensureFileAssoc, wireLog)
}

func registerFileAssocWith(ensure func() (bool, error), logf func(string)) {
	changed, err := ensure()
	if err != nil {
		logf(fmt.Sprintf("file association: %v (changed=%v)", err, changed))
		return
	}
	logf(fmt.Sprintf("file association: ok (changed=%v)", changed))
}

type attentionSelfCheckArgs struct {
	wait         time.Duration
	focusRunning bool
	pollCycles   int
}

const (
	minPollCycles = 1
	maxPollCycles = 10
)

func parseAttentionSelfCheckArgs(args []string) (res attentionSelfCheckArgs, found bool, err error) {
	res, raw, found := scanAttentionSelfCheckArgs(args)
	if !found {
		return attentionSelfCheckArgs{}, false, nil
	}
	if raw.err != nil {
		return res, true, raw.err
	}
	err = raw.validateInto(&res)
	return res, true, err
}

type selfCheckRawArgs struct {
	waitText string
	pollText string
	pollSet  bool
	err      error
}

func flagValue(args []string, i int, flag string) (val string, next int, matched, missing bool) {
	a := args[i]
	if a == flag {
		if i+1 >= len(args) {
			return "", i, true, true
		}
		return args[i+1], i + 1, true, false
	}
	if strings.HasPrefix(a, flag+"=") {
		return strings.TrimPrefix(a, flag+"="), i, true, false
	}
	return "", i, false, false
}

func scanAttentionSelfCheckArgs(args []string) (res attentionSelfCheckArgs, raw selfCheckRawArgs, found bool) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--attention-selfcheck":
			found = true
			continue
		case "--focus-running":
			res.focusRunning = true
			continue
		}
		if v, next, ok, missing := flagValue(args, i, "--wait-activation"); ok {
			i = next
			raw.waitText = v
			if missing {
				raw.err = fmt.Errorf("--wait-activation needs a duration, for example 3s")
			}
			continue
		}
		if v, next, ok, missing := flagValue(args, i, "--poll-cycles"); ok {
			i = next
			raw.pollSet = true
			raw.pollText = v
			if missing {
				raw.err = fmt.Errorf("--poll-cycles needs a number from %d to %d", minPollCycles, maxPollCycles)
			}
		}
	}
	return res, raw, found
}

func (r selfCheckRawArgs) validateInto(res *attentionSelfCheckArgs) error {
	if r.waitText != "" {
		d, perr := time.ParseDuration(r.waitText)
		if perr != nil || d < 0 {
			return fmt.Errorf("--wait-activation: %q is not a valid duration", r.waitText)
		}
		res.wait = d
	}
	if r.pollSet {
		n, perr := strconv.Atoi(r.pollText)
		if perr != nil || n < minPollCycles || n > maxPollCycles {
			return fmt.Errorf("--poll-cycles: %q is not a number from %d to %d",
				r.pollText, minPollCycles, maxPollCycles)
		}
		res.pollCycles = n
	}
	return nil
}

func attentionSelfCheck(args []string, stdout, stderr io.Writer) (code int, handled bool) {
	parsed, found, err := parseAttentionSelfCheckArgs(args)
	if !found {
		return 0, false
	}
	if err != nil {
		fmt.Fprintf(stderr, "[SigmaShakeDesktop] %v\n", err)
		return 2, true
	}
	opts := attention.SelfCheckOptions{
		WaitActivation: parsed.wait,
		PollCycles:     parsed.pollCycles,
		Log:            func(s string) { fmt.Fprintln(stderr, s) },
	}
	if parsed.focusRunning {
		opts.OnActivate = func(string) {
			if ferr := forwardToRunning(nil); ferr != nil {
				fmt.Fprintf(stderr, "attention selfcheck: cannot raise the running instance: %v\n", ferr)
			}
		}
	}
	return runAttentionSelfCheck(context.Background(), opts, stdout), true
}
