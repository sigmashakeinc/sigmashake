package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/remote"
)

type remoteCtxKey struct{}

func isRemoteListenerRequest(req *http.Request) bool {
	v, _ := req.Context().Value(remoteCtxKey{}).(bool)
	return v
}

func terminalWSPeerAllowed(req *http.Request) bool {
	return isLoopbackRemote(req.RemoteAddr) || isRemoteListenerRequest(req)
}

type remoteRoute struct {
	methods []string
	segs    []string
}

func rr(methods string, pattern string) remoteRoute {
	return remoteRoute{
		methods: strings.Split(methods, "|"),
		segs:    strings.Split(strings.Trim(pattern, "/"), "/"),
	}
}

var remoteAllowlist = []remoteRoute{
	rr("GET", "/api/health"),
	rr("GET|POST", "/api/terminal/sessions"),
	rr("GET", "/api/terminal/emergency"),
	rr("POST", "/api/terminal/sessions/cancel-create"),
	rr("GET|PATCH|DELETE", "/api/terminal/sessions/{}"),
	rr("GET", "/api/terminal/sessions/{}/preview"),
	rr("GET", "/api/terminal/connect"),
	rr("GET", "/api/terminal/claude-accounts"),
	rr("GET", "/api/terminal/claude-accounts/usage"),
	rr("POST", "/api/terminal/sessions/{}/claude-account"),
	rr("DELETE", "/api/terminal/sessions/{}/claude-account/hold"),
	rr("POST", "/api/terminal/sessions/{}/claude-account/failover/now"),
	rr("DELETE", "/api/terminal/sessions/{}/claude-account/failover"),
	rr("PUT", "/api/terminal/sessions/{}/permission-mode"),
	rr("GET", "/api/terminal/accept"),
	rr("PUT", "/api/terminal/accept"),
	rr("GET", "/api/terminal/accept/held"),
	rr("POST", "/api/terminal/sessions/{}/accept/answer"),
	rr("PUT", "/api/terminal/sessions/{}/accept"),
	rr("GET", "/api/remote/pulse"),
	rr("POST|DELETE", "/api/remote/push-device"),
	rr("GET", "/api/terminal/attention"),
	rr("POST", "/api/terminal/sessions/{}/attention/decide"),
	rr("GET", "/api/terminal/sessions/{}/git"),
	rr("GET", "/api/terminal/agents"),
	rr("GET", "/api/terminal/workspaces"),
	rr("GET", "/api/json/workspace/projects"),
	rr("GET", "/api/rules/inbox"),
	rr("GET", "/api/rules/inbox/{}/thread"),
	rr("POST", "/api/terminal/sessions/{}/failover"),
	rr("POST", "/api/terminal/sessions/{}/restore"),
	rr("GET", "/api/remote/settings"),
	rr("POST", "/api/json/mode"),
	rr("POST", "/api/json/ask-mode"),
	rr("POST", "/api/json/session-banner"),
	rr("POST", "/api/json/sleep-mode"),
	rr("POST", "/api/json/self-protection"),
	rr("POST", "/api/json/rule-write-enforcement"),
	rr("POST", "/api/config-guard/enabled"),
	rr("POST", "/api/memory-guard/enabled"),
	rr("POST", "/api/config-guard/mode"),
	rr("POST", "/api/memory-guard/mode"),
	rr("POST", "/api/json/budget"),
	rr("PUT", "/api/json/tokenomics/target"),
	rr("POST", "/api/json/resource-limits"),
	rr("POST", "/api/json/limits"),
	rr("POST", "/api/json/audit-config"),
	rr("PUT", "/api/terminal/restore-policy"),
	rr("PUT", "/api/terminal/prefs"),
	rr("PUT", "/api/terminal/claude-accounts/settings"),
	rr("POST", "/api/json/plugins/enable"),
	rr("POST", "/api/json/plugins/disable"),
	rr("POST", "/api/rules/set-enabled"),
	rr("POST", "/api/voice/s2s/settings"),
	rr("POST", "/api/agent-threads/settings"),
	rr("PUT", "/api/json/workspace/settings"),
	rr("GET|POST", "/api/cloud/sessions"),
	rr("GET", "/api/cloud/sessions/{}"),
	rr("POST", "/api/cloud/sessions/{}/send"),
	rr("GET", "/api/cloud/jobs/{}"),
}

func remoteRouteAllowed(method, urlPath string) bool {
	if urlPath == "" || urlPath[0] != '/' || path.Clean(urlPath) != urlPath {
		return false
	}
	segs := strings.Split(strings.Trim(urlPath, "/"), "/")
	for _, rt := range remoteAllowlist {
		if len(rt.segs) != len(segs) || !containsString(rt.methods, method) {
			continue
		}
		if remoteRouteSegsFit(rt.segs, segs) {
			return true
		}
	}
	return false
}

func remoteRouteSegsFit(pattern, segs []string) bool {
	for i, want := range pattern {
		if want == "{}" {
			if !remoteIDSegmentOK(segs[i]) {
				return false
			}
			continue
		}
		if want != segs[i] {
			return false
		}
	}
	return true
}

const remoteIDSegmentMax = 128

func remoteIDSegmentOK(s string) bool {
	if s == "" || len(s) > remoteIDSegmentMax || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	remoteTokenFn   = remote.ReadToken
	remoteEnabledFn = remote.Enabled
	remoteIPv4Fn    = remote.TailnetIPv4
	remoteListenFn  = net.Listen
	remotePort      = remote.Port
	remoteWarnf     = func(format string, args ...any) { fmt.Fprintf(os.Stderr, format, args...) }

	remoteRetryMin = 5 * time.Second
	remoteRetryMax = 60 * time.Second
	remoteRecheck  = 60 * time.Second
	remoteLogFirst = 3
)

func remoteTokenOK(req *http.Request) bool {
	return constantTimeEquals(req.Header.Get("X-SigmaShake-Token"), remoteTokenFn())
}

var remoteRecheckInterval = 5 * time.Second

func remoteGrantValid(req *http.Request) bool {
	return remoteEnabledFn() && remoteTokenOK(req)
}

func watchRemoteGrant(ws *wsServerConn, req *http.Request, done <-chan struct{}) <-chan struct{} {
	if !isRemoteListenerRequest(req) {
		return nil
	}
	interval := remoteRecheckInterval
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if !remoteGrantValid(req) {
					ws.close()
					return
				}
			}
		}
	}()
	return exited
}

func (r *Router) serveRemote(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")

	if !r.remoteAuthGate(w, req, time.Now()) {
		return
	}
	if !remoteRouteAllowed(req.Method, req.URL.Path) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	req = req.WithContext(context.WithValue(req.Context(), remoteCtxKey{}, true))
	r.serveRemoteGuarded(w, req, r.mux)
}

func (s *Server) remoteBind(ip string) (*http.Server, string, error) {
	if parsed := net.ParseIP(ip); parsed == nil || parsed.IsUnspecified() {
		return nil, "", fmt.Errorf("refusing to bind %q", ip)
	}
	addr := net.JoinHostPort(ip, strconv.Itoa(remotePort))
	ln, err := remoteListenFn("tcp4", addr)
	if err != nil {
		return nil, "", fmt.Errorf("listen %s: %w", addr, err)
	}
	hs := &http.Server{
		Handler:           http.HandlerFunc(s.router.serveRemote),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	s.connTrack.attach(hs)
	remoteListeners.Store(hs, ln)
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			remoteWarnf("[serve] remote listener stopped: %v\n", err)
		}
	}()
	return hs, ln.Addr().String(), nil
}

func (s *Server) installRemote(hs *http.Server) (old *http.Server, ok bool) {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	if s.remoteDown {
		return nil, false
	}
	old, s.remoteSv = s.remoteSv, hs
	return old, true
}

var remoteListeners sync.Map

func closeRemoteServer(hs *http.Server) {
	if hs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	_ = hs.Shutdown(ctx)
	if ln, ok := remoteListeners.LoadAndDelete(hs); ok {
		_ = ln.(net.Listener).Close()
	}
}

func (s *Server) StartRemoteListener() string {
	if !remoteEnabledFn() {
		return ""
	}
	ip, err := remoteIPv4Fn()
	if err != nil {
		remoteWarnf("[serve] remote mode is on but the listener did not start: %v\n", err)
		return ""
	}
	hs, addr, err := s.remoteBind(ip)
	if err != nil {
		remoteWarnf("[serve] remote mode: %v\n", err)
		return ""
	}
	if _, ok := s.installRemote(hs); !ok {
		closeRemoteServer(hs)
		return ""
	}
	return addr
}

func (s *Server) StartRemoteWatch(onBound func(addr string)) bool {
	if !remoteEnabledFn() {
		return false
	}
	s.remoteMu.Lock()
	if s.remoteDown || s.remoteStop != nil {
		s.remoteMu.Unlock()
		return false
	}
	stop, done := make(chan struct{}), make(chan struct{})
	s.remoteStop, s.remoteDone = stop, done
	s.remoteMu.Unlock()
	go func() {
		defer close(done)
		s.remoteLoop(stop, onBound)
	}()
	return true
}

func (s *Server) remoteLoop(stop <-chan struct{}, onBound func(addr string)) {
	st := &remoteLoopState{s: s, backoff: remoteRetryMin}
	for {
		if !st.sleepOrStop(stop) {
			return
		}
		if !remoteEnabledFn() {
			remoteWarnf("[serve] remote listener: remote mode is off, listener stopped\n")
			closeRemoteServer(s.takeRemote())
			return
		}
		if !st.pass(onBound) {
			return
		}
	}
}

type remoteLoopState struct {
	s        *Server
	curIP    string
	backoff  time.Duration
	wait     time.Duration
	failures int
	lastMsg  string
}

func (st *remoteLoopState) warn(msg string) {
	st.failures++
	if st.failures <= remoteLogFirst || msg != st.lastMsg {
		remoteWarnf("[serve] remote listener: %s\n", msg)
	}
	st.lastMsg = msg
}

func (st *remoteLoopState) retry() {
	if st.curIP != "" {
		st.wait = remoteRecheck
		return
	}
	st.wait = st.backoff
	if st.backoff *= 2; st.backoff > remoteRetryMax {
		st.backoff = remoteRetryMax
	}
}

func (st *remoteLoopState) sleepOrStop(stop <-chan struct{}) bool {
	if st.wait > 0 {
		t := time.NewTimer(st.wait)
		select {
		case <-stop:
			t.Stop()
			return false
		case <-t.C:
		}
	}
	select {
	case <-stop:
		return false
	default:
	}
	return true
}

func (st *remoteLoopState) pass(onBound func(addr string)) bool {
	ip, err := remoteIPv4Fn()
	if err != nil {
		if st.curIP == "" {
			st.warn(fmt.Sprintf("did not start: %v", err))
		} else {
			st.warn(fmt.Sprintf("tailnet lookup failed, keeping %s: %v", st.curIP, err))
		}
		st.retry()
		return true
	}
	if st.curIP != "" && ip == st.curIP {
		st.failures, st.lastMsg = 0, ""
		st.wait = remoteRecheck
		return true
	}
	hs, addr, err := st.s.remoteBind(ip)
	if err != nil {
		st.warn(err.Error())
		st.retry()
		return true
	}
	return st.bound(hs, ip, addr, onBound)
}

func (st *remoteLoopState) bound(hs *http.Server, ip, addr string, onBound func(addr string)) bool {
	old, ok := st.s.installRemote(hs)
	if !ok {
		closeRemoteServer(hs)
		return false
	}
	closeRemoteServer(old)
	if st.curIP != "" {
		remoteWarnf("[serve] remote listener: tailnet address changed %s -> %s\n", st.curIP, ip)
	}
	st.curIP, st.failures, st.lastMsg, st.backoff, st.wait = ip, 0, "", remoteRetryMin, remoteRecheck
	if onBound != nil {
		onBound(addr)
	}
	return true
}

func (s *Server) takeRemote() *http.Server {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	hs := s.remoteSv
	s.remoteSv = nil
	return hs
}

func (s *Server) shutdownRemote() {
	s.remoteMu.Lock()
	s.remoteDown = true
	stop := s.remoteStop
	s.remoteStop = nil
	hs := s.remoteSv
	s.remoteSv = nil
	s.remoteMu.Unlock()
	if stop != nil {
		close(stop)
	}
	closeRemoteServer(hs)
}
