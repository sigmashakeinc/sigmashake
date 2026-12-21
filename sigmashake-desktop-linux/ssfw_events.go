package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/ssfwview"
	"sigmashake.com/ssfw/generated/ssfw"
)

const ssfwEventChannel = "ssfw"

const (
	ssfwMaxEventID    = 128
	ssfwMaxEventTitle = 128
	ssfwMaxEventBody  = 500
)

func (a *App) emitContract(ctx context.Context, event ssfw.Event, payload any) {
	a.emitContractTo(ctx, a.currentPage(), event, payload)
}

func (a *App) emitContractTo(ctx context.Context, page string, event ssfw.Event, payload any) {
	window, origin := ssfwWindowFor(page)
	if !a.eventAllowed(ctx, event, window, origin) {
		a.logEventDrop(event, window, "the contract does not allow it")
		return
	}
	envelope, err := ssfw.EncodeEvent(event, payload)
	if err != nil {
		a.logEventDrop(event, window, err.Error())
		return
	}
	if window == windowMain {
		windowExecJS(ctx, ssfwview.ReceiveScript(envelope))
		return
	}
	emitEvent(ctx, ssfwEventChannel, envelope)
}

func (a *App) eventAllowed(ctx context.Context, event ssfw.Event, window, origin string) bool {
	if window == "" {
		return false
	}
	lane := ssfwLane()
	livePort := ssfwLivePort()
	return ssfw.EventAllowed(event, window, origin, livePort, ssfw.OsLinux, lane)
}

func (a *App) logEventDrop(event ssfw.Event, window, reason string) {
	key := string(event) + "/" + window
	if _, seen := a.bridge.dropLogged.LoadOrStore(key, true); seen {
		return
	}
	daemon.LogLinePublic(fmt.Sprintf("ssfw-event: dropped %s for window %q: %s", event, window, reason))
}

func (a *App) emitSetupStatus(ctx context.Context, s SetupStatus) {
	a.emitContract(ctx, ssfw.EventSetupStatus, ssfw.SetupStatusPayload(*contractStartupStatus(s)))
}

func (a *App) emitNavigate(ctx context.Context, previousPage, url string) {
	if window, _ := ssfwWindowFor(previousPage); window == windowSetup || window == windowWizard {
		a.emitContractTo(ctx, previousPage, ssfw.EventNavigate, ssfw.NavigatePayload(url))
		return
	}
	a.loadPage(ctx, url)
}

func (a *App) replayNavigate(ctx context.Context, url string) {
	a.emitContractTo(ctx, "", ssfw.EventNavigate, ssfw.NavigatePayload(url))
	a.loadPageOnce(ctx, url)
}

func (a *App) loadPageOnce(ctx context.Context, url string) {
	if !navigationTargetOK(url) {
		a.logEventDrop(ssfw.EventNavigate, "webview", "the target is not a host page")
		return
	}
	literal, _ := json.Marshal(url)
	windowExecJS(ctx, "(function(t){var u=new URL(t,window.location.href).href;if(u!==window.location.href){window.location.assign(u);}})("+string(literal)+");")
}

func (a *App) loadPage(ctx context.Context, url string) {
	if !navigationTargetOK(url) {
		a.logEventDrop(ssfw.EventNavigate, "webview", "the target is not a host page")
		return
	}
	literal, _ := json.Marshal(url)
	windowExecJS(ctx, "window.location.assign("+string(literal)+");")
}

var navigationTargetRe = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}(?:[/?#]|$)`)

func navigationTargetOK(url string) bool {
	if strings.HasPrefix(url, "/") {
		return !strings.HasPrefix(url, "//") && !strings.Contains(url, `\`)
	}
	return navigationTargetRe.MatchString(url)
}

func (a *App) setPendingNavigation(url string) {
	a.pendingNavMu.Lock()
	a.pendingNavigation = url
	a.pendingNavMu.Unlock()
}

func (a *App) takePendingNavigation() string {
	a.pendingNavMu.Lock()
	defer a.pendingNavMu.Unlock()
	url := a.pendingNavigation
	a.pendingNavigation = ""
	return url
}

type notification struct{ id, title, body, route string }

func (n notification) text() (id, title, body string) {
	return clipRunes(n.id, ssfwMaxEventID), clipRunes(n.title, ssfwMaxEventTitle), clipRunes(n.body, ssfwMaxEventBody)
}

func (n notification) tamper(eventAt int64) ssfw.ConfigTamperPayload {
	id, title, body := n.text()
	return ssfw.ConfigTamperPayload{Body: body, EventAt: eventAt, Id: id, Route: n.route, Title: title}
}

func (n notification) attention() ssfw.SessionAttentionPayload {
	id, title, body := n.text()
	return ssfw.SessionAttentionPayload{Body: body, Id: id, Route: n.route, Title: title}
}
