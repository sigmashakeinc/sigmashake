package webview

import (
	"sync"
)

type GuardHandler struct {
	WebProcessTerminated func(reason int)
	LoadFinished         func(uri string)
	LoadFailed           func(uri, domain string, code int) string
}

var (
	scheduleGuardConnect func()
	cgoReloadView        func()
	cgoLoadURI           func(uri string)
	cgoShowHTML          func(html string)
	cgoRunScript         func(script string, handle uintptr)
	cgoEngineVersion     func() (major, minor uint)
)

var (
	guardMu      sync.RWMutex
	guardHandler GuardHandler

	scriptMu   sync.Mutex
	scriptSeq  uintptr
	scriptDone = map[uintptr]func(string){}
)

func SetGuardHandler(h GuardHandler) {
	guardMu.Lock()
	guardHandler = h
	guardMu.Unlock()
}

func WireGuard() {
	if scheduleGuardConnect != nil {
		scheduleGuardConnect()
	}
}

func ReloadView() {
	if cgoReloadView != nil {
		cgoReloadView()
	}
}

func LoadURI(uri string) {
	if cgoLoadURI != nil && uri != "" {
		cgoLoadURI(uri)
	}
}

func ShowHTML(html string) {
	if cgoShowHTML != nil && html != "" {
		cgoShowHTML(html)
	}
}

func RunScript(script string, done func(answer string)) {
	if cgoRunScript == nil {
		go done("")
		return
	}
	scriptMu.Lock()
	scriptSeq++
	handle := scriptSeq
	scriptDone[handle] = done
	scriptMu.Unlock()
	cgoRunScript(script, handle)
}

func finishScript(handle uintptr, answer string) {
	scriptMu.Lock()
	done := scriptDone[handle]
	delete(scriptDone, handle)
	scriptMu.Unlock()
	if done != nil {
		go done(answer)
	}
}

func EngineVersion() (major, minor uint, ok bool) {
	if cgoEngineVersion == nil {
		return 0, 0, false
	}
	major, minor = cgoEngineVersion()
	return major, minor, true
}

func currentGuardHandler() GuardHandler {
	guardMu.RLock()
	defer guardMu.RUnlock()
	return guardHandler
}

func handleWebProcessTerminated(reason int) {
	if h := currentGuardHandler().WebProcessTerminated; h != nil {
		h(reason)
	}
}

func handleLoadFinished(uri string) {
	if h := currentGuardHandler().LoadFinished; h != nil {
		h(uri)
	}
}

func handleLoadFailed(uri, domain string, code int) string {
	if h := currentGuardHandler().LoadFailed; h != nil {
		return h(uri, domain, code)
	}
	return ""
}
