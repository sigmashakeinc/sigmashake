package shellguard

import (
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/shellrpc"
	"sigmashake.com/ssfw/generated/ssfw"
)

const (
	ReasonTerminatedByAPI = 2

	NetworkErrorCancelled = 302

	GIOErrorCancelled = 19

	DomainWebKitNetwork = "WebKitNetworkError"
	DomainWebKitPolicy  = "WebKitPolicyError"
	DomainWebKitPlugin  = "WebKitPluginError"
	DomainGIO           = "g-io-error-quark"

	osName = "linux"
)

type Deps struct {
	Reload          func()
	Navigate        func()
	ShowPage        func(html string)
	RunScript       func(script string, done func(answer string))
	LivePort        func() int
	Healthy         func() bool
	Now             func() int64
	After           func(ms int64, f func())
	Log             func(line string)
	HealthTimeoutMs int64
}

type Guard struct {
	d Deps

	crashes      []int64
	alternateFor string
	lastWakeMs   int64
	gen          uint64

	mu             sync.Mutex
	errorShown     bool
	probed         bool
	crashPageShown bool
}

var epoch = time.Now()

func New(d Deps) *Guard {
	fillViewDefaults(&d)
	fillTimeDefaults(&d)
	if d.LivePort == nil {
		d.LivePort = func() int { return 0 }
	}
	if d.Healthy == nil {
		d.Healthy = func() bool { return false }
	}
	if d.Log == nil {
		d.Log = func(string) {}
	}
	return &Guard{d: d, lastWakeMs: -1}
}

func fillViewDefaults(d *Deps) {
	if d.Reload == nil {
		d.Reload = func() {}
	}
	if d.Navigate == nil {
		d.Navigate = func() {}
	}
	if d.ShowPage == nil {
		d.ShowPage = func(string) {}
	}
	if d.RunScript == nil {
		d.RunScript = func(string, func(string)) {}
	}
}

func fillTimeDefaults(d *Deps) {
	if d.Now == nil {
		d.Now = func() int64 { return time.Since(epoch).Milliseconds() }
	}
	if d.After == nil {
		d.After = func(ms int64, f func()) { time.AfterFunc(time.Duration(ms)*time.Millisecond, f) }
	}
	if d.HealthTimeoutMs <= 0 {
		d.HealthTimeoutMs = ssfw.WakeHealthTimeoutMs
	}
}

func (g *Guard) OnWebProcessTerminated(reason int) {
	if reason == ReasonTerminatedByAPI {
		return
	}
	now := g.d.Now()
	g.mu.Lock()
	decision := ssfw.RecoveryDecision(g.crashes, now)
	g.crashes = append(g.keepRecent(now), now)
	g.gen++
	gen := g.gen
	shown := g.crashPageShown
	g.mu.Unlock()
	switch {
	case shown:
		g.d.Log("web-content: the page process stopped while the error page shows, the shell shows the page again later")
		g.d.After(longestBackoffMs(), func() { g.ifLatest(gen, true, g.showCrashPage) })
	case decision.Action == ssfw.RecoveryReload:
		g.d.Log("web-content: the page process stopped (reason " + strconv.Itoa(reason) +
			"), reload in " + strconv.FormatInt(decision.ReloadAfterMs, 10) + " ms")
		g.d.After(decision.ReloadAfterMs, func() { g.ifLatest(gen, false, g.reloadView) })
	default:
		g.d.Log("web-content: the page process stopped again and again, the shell shows the error page")
		g.showCrashPage()
	}
}

func longestBackoffMs() int64 {
	var longest int64
	for _, ms := range ssfw.RecoveryBackoffMs() {
		if ms > longest {
			longest = ms
		}
	}
	return longest
}

func (g *Guard) ifLatest(gen uint64, wantCrashPage bool, f func()) {
	g.mu.Lock()
	ok := g.gen == gen && g.crashPageShown == wantCrashPage
	g.mu.Unlock()
	if ok {
		f()
	}
}

func (g *Guard) showCrashPage() {
	g.mu.Lock()
	g.crashPageShown = true
	g.mu.Unlock()
	g.showError(ssfw.RecoveryTerminalPage)
}

func (g *Guard) keepRecent(now int64) []int64 {
	kept := make([]int64, 0, len(g.crashes)+1)
	for _, at := range g.crashes {
		if now-at < ssfw.RecoveryWindowMs {
			kept = append(kept, at)
		}
	}
	return kept
}

func (g *Guard) OnResume() {
	now := g.d.Now()
	g.mu.Lock()
	last := g.lastWakeMs
	if ssfw.WakeDecision(last, now, true) == ssfw.WakeIgnore {
		g.mu.Unlock()
		return
	}
	g.lastWakeMs = now
	g.mu.Unlock()

	switch ssfw.WakeDecision(-1, now, g.healthWithinTimeout()) {
	case ssfw.WakeReloadView:
		g.d.Log("wake: the server answers, the shell reloads the view")
		g.reloadView()
	default:
		g.d.Log("wake: the server does not answer, the shell shows the serve-down page")
		g.showError(ssfw.PageServeDown)
	}
}

func (g *Guard) healthWithinTimeout() bool {
	answer := make(chan bool, 1)
	go func() { answer <- g.d.Healthy() }()
	select {
	case ok := <-answer:
		return ok
	case <-time.After(time.Duration(g.d.HealthTimeoutMs) * time.Millisecond):
		return false
	}
}

func (g *Guard) reloadView() {
	g.mu.Lock()
	shown := g.errorShown
	g.mu.Unlock()
	if shown {
		g.d.Navigate()
		return
	}
	g.d.Reload()
}

func (g *Guard) showError(variant string) {
	g.mu.Lock()
	g.errorShown = true
	g.mu.Unlock()
	g.d.ShowPage(ssfw.ErrorPage(variant, g.d.LivePort()))
}

func (g *Guard) OnLoadFailed(failingURI, domain string, code int) string {
	port := g.d.LivePort()
	if !serveUnreachable(domain, code) || !isLiveOrigin(failingURI, port) {
		return ""
	}
	g.mu.Lock()
	g.errorShown = true
	g.alternateFor = failingURI
	g.mu.Unlock()
	g.d.Log("serve-down: the dashboard page did not load, the shell shows the serve-down page")
	return ssfw.ErrorPage(ssfw.PageServeDown, port)
}

func serveUnreachable(domain string, code int) bool {
	switch domain {
	case DomainWebKitPolicy, DomainWebKitPlugin:
		return false
	case DomainWebKitNetwork:
		return code != NetworkErrorCancelled
	case DomainGIO:
		return code != GIOErrorCancelled
	}
	return true
}

func (g *Guard) OnLoadFinished(uri string) {
	if !isLiveOrigin(uri, g.d.LivePort()) {
		return
	}
	g.mu.Lock()
	if g.alternateFor != "" {
		own := g.alternateFor == uri
		g.alternateFor = ""
		if own {
			g.mu.Unlock()
			return
		}
	}
	g.errorShown = false
	g.crashPageShown = false
	first := !g.probed
	g.probed = true
	g.mu.Unlock()
	if first {
		g.d.RunScript(ssfw.EngineProbeScript, g.onProbeAnswer)
	}
}

func (g *Guard) onProbeAnswer(answer string) {
	verdict := ssfw.EngineProbeVerdict(answer)
	if verdict == "ok" {
		g.d.Log("engine-probe: ok")
		return
	}
	g.d.Log("engine-probe: " + verdict + " (the dashboard may not display correctly, the shell keeps running)")
}

func (g *Guard) ErrorShown() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.errorShown
}

func isLiveOrigin(uri string, port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	return shellrpc.PageOrigin(uri) == "http://127.0.0.1:"+strconv.Itoa(port)
}
