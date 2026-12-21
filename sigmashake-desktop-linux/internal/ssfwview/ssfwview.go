package ssfwview

import (
	"encoding/json"
	"errors"
	"regexp"
	"runtime/cgo"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/shellrpc"
	"sigmashake.com/ssfw/generated/ssfw"
)

const (
	HandlerName  = "ssfw"
	MaxBodyBytes = 16<<20 + 16<<10

	largeBodyBytes   = 1 << 20
	maxLargeInFlight = 2
	idPeekBytes      = 512
	busyMessage      = "the shell is busy with other large requests, try again"
	deniedMessage    = "the call did not come from the main frame of the page"
	guardDownMessage = "the shell could not install its frame guard yet, so it refuses page calls; it retries on the next page load, reload the window to retry now"

	surfaceSsfw   = "ssfw"
	surfaceInvoke = "wails-invoke"

	guardRetryGap = time.Second
)

const (
	reasonOrigin   = "origin-mismatch"
	reasonEmpty    = "empty-body"
	reasonOversize = "oversize"
	reasonNoSink   = "no-dispatch"
	reasonBusy     = "busy"
	reasonFrame    = "frame-unknown"

	reasonGuardDown = "frame-guard-down"
)

var (
	mu         sync.RWMutex
	dispatch   func(raw, pageOrigin string) string
	loggedOnce = map[string]bool{}

	spawn = func(f func()) { go f() }

	largeSlots = make(chan struct{}, maxLargeInFlight)

	idPattern = regexp.MustCompile(`"id"\s*:\s*("(?:[^"\\]|\\.)*")`)

	scheduleInstall func(done func(ok bool))

	scheduleReply func(token uintptr, script string)

	installWait = 2 * time.Second

	scheduleGuardInstall func(done func(ok bool))

	guardNow = time.Now

	guardMu       sync.Mutex
	guardReady    atomic.Bool
	guardDown     atomic.Bool
	guardFailures atomic.Int32
	guardNextTry  atomic.Int64
)

var (
	errInstallTimeout = errors.New("ssfw bridge: GTK main loop did not register the handler in time")
	errInstallNoView  = errors.New("ssfw bridge: no webview to register the handler on")
)

func SetDispatch(f func(raw, pageOrigin string) string) {
	mu.Lock()
	dispatch = f
	mu.Unlock()
}

func Install() error {
	if scheduleInstall == nil {
		return nil
	}
	return awaitInstall(scheduleInstall)
}

func awaitInstall(schedule func(done func(ok bool))) error {
	ch := make(chan bool, 1)
	schedule(func(ok bool) { ch <- ok })
	select {
	case ok := <-ch:
		if !ok {
			return errInstallNoView
		}
		return nil
	case <-time.After(installWait):
		return errInstallTimeout
	}
}

func InstallFrameGuard() error {
	if scheduleGuardInstall == nil {
		return errInstallNoView
	}
	return awaitInstall(scheduleGuardInstall)
}

func EnsureFrameGuard() {
	if guardReady.Load() {
		return
	}
	guardMu.Lock()
	defer guardMu.Unlock()
	if guardReady.Load() || guardNow().UnixNano() < guardNextTry.Load() {
		return
	}
	if err := InstallFrameGuard(); err != nil {
		recordGuardFailure(err)
		return
	}
	recordGuardInstalled()
}

func RearmFrameGuard() {
	if guardReady.Load() {
		return
	}
	guardNextTry.Store(0)
}

func FrameGuardReady() bool { return guardReady.Load() }

func recordGuardFailure(err error) {
	guardNextTry.Store(guardNow().Add(guardRetryGap).UnixNano())
	failures := guardFailures.Add(1)
	guardDown.Store(true)
	shellrpc.Log("ssfwview: frame guard install failed (attempt " + strconv.Itoa(int(failures)) + "): " + err.Error())
	if failures == 1 {
		shellrpc.Audit("frame_guard_unavailable", "warn", map[string]string{"reason": err.Error()})
	}
}

func recordGuardInstalled() {
	failures := guardFailures.Swap(0)
	guardNextTry.Store(0)
	guardDown.Store(false)
	guardReady.Store(true)
	if failures > 0 {
		shellrpc.Log("ssfwview: frame guard installed after " + strconv.Itoa(int(failures)) + " failed attempts")
		shellrpc.Audit("frame_guard_recovered", "info", map[string]string{"failures": strconv.Itoa(int(failures))})
	}
}

func ReceiveScript(envelope string) string {
	lit, _ := json.Marshal(envelope)
	return "window.__ssfw&&window.__ssfw.receive(" + string(lit) + ");"
}

func refusal(body, pageURI string) string {
	configured := shellrpc.Origin()
	if configured == "" || shellrpc.PageOrigin(pageURI) != configured {
		return reasonOrigin
	}
	if body == "" {
		return reasonEmpty
	}
	if len(body) > MaxBodyBytes {
		return reasonOversize
	}
	return ""
}

func drop(reason string) {
	dropOnce(surfaceSsfw, reason)
}

func dropOnce(surface, reason string) {
	key := reason
	label := "ssfw message"
	if surface == surfaceInvoke {
		key = surface + ":" + reason
		label = "wails invoke call"
	}
	mu.Lock()
	first := !loggedOnce[key]
	loggedOnce[key] = true
	mu.Unlock()
	if first {
		shellrpc.Log("ssfwview: dropped " + label + " (" + reason + ")")
		if reason == reasonOrigin || reason == reasonFrame || reason == reasonGuardDown {
			shellrpc.Audit("rpc_origin_rejected", "warn", map[string]string{"surface": surface, "reason": reason})
		}
	}
}

func handleMessage(body, pageURI string, token uintptr) {
	reply := func(script string) {
		if scheduleReply != nil {
			scheduleReply(token, script)
		}
	}
	untagged, ok := untagBody(body)
	if !ok {
		drop(reasonFrame)
		reply("")
		return
	}
	Message(untagged, pageURI, reply)
}

func Message(body, pageURI string, reply func(script string)) {
	if reason := refusal(body, pageURI); reason != "" {
		drop(reason)
		reply("")
		return
	}
	mu.RLock()
	f := dispatch
	mu.RUnlock()
	if f == nil {
		drop(reasonNoSink)
		reply("")
		return
	}
	origin := shellrpc.PageOrigin(pageURI)
	if len(body) <= largeBodyBytes {
		spawn(func() { reply(ReceiveScript(f(body, origin))) })
		return
	}
	select {
	case largeSlots <- struct{}{}:
	default:
		drop(reasonBusy)
		reply(busyScript(body))
		return
	}
	spawn(func() {
		defer func() { <-largeSlots }()
		reply(ReceiveScript(f(body, origin)))
	})
}

func busyScript(body string) string {
	return ReceiveScript(errorReply(peekID(body), ssfw.CodeInternal, busyMessage))
}

func peekID(body string) string {
	peek := body
	if len(peek) > idPeekBytes {
		peek = peek[:idPeekBytes]
	}
	var id string
	if m := idPattern.FindStringSubmatch(peek); m != nil {
		_ = json.Unmarshal([]byte(m[1]), &id)
	}
	return id
}

func errorReply(id string, code ssfw.ErrorCode, message string) string {
	out, _ := json.Marshal(errorEnvelope{
		V: ssfw.ProtocolVersion, ID: id,
		Error: errorBody{Code: code, Message: message},
	})
	return string(out)
}

type errorBody struct {
	Code    ssfw.ErrorCode `json:"code"`
	Message string         `json:"message"`
}

type errorEnvelope struct {
	V     int       `json:"v"`
	ID    string    `json:"id"`
	Ok    bool      `json:"ok"`
	Error errorBody `json:"error"`
}

func newJobHandle(done func(ok bool)) uintptr {
	return uintptr(cgo.NewHandle(done))
}

func completeJob(h uintptr, ok bool) {
	hd := cgo.Handle(h)
	done, _ := hd.Value().(func(bool))
	hd.Delete()
	if done != nil {
		done(ok)
	}
}
