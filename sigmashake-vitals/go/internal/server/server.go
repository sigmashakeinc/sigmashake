package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/auditlog"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/datadir"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/store"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

type Source interface {
	Snapshot() vmodel.Snapshot
	Health() vmodel.Health
	Recent(n int) []store.Row
	Subscribe() (<-chan vmodel.Snapshot, func())
}

type Server struct {
	source  Source
	dataDir string
	webDir  string
	mux     *http.ServeMux
	Port    int

	noUI       bool
	listenAddr string
	livePortN  atomic.Int32

	intro introspector

	sseActive atomic.Int32

	audit atomic.Pointer[auditlog.Log]

	mu     sync.Mutex
	srv    *http.Server
	closed bool
}

func New(source Source, dataDir string) *Server {
	s := &Server{
		source:  source,
		dataDir: dataDir,
		webDir:  resolveWebDir(),
		mux:     http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

const defaultPort = 7914

const DefaultPort = defaultPort

func PortFromEnv() int {
	if v := os.Getenv("SIGMASHAKE_VITALS_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 65535-6 {
			return n
		}
	}
	return 0
}

func startPort() int {
	if n := PortFromEnv(); n != 0 {
		return n
	}
	return defaultPort
}

const ServiceName = "sigmashake-vitals"

const ServiceHeader = "X-Sigmashake-Service"

func (s *Server) SetNoUI(v bool) { s.noUI = v }

func ParseListenAddr(addr string) (string, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("listen address %q: want loopback host:port (%v)", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return "", fmt.Errorf("listen address %q: invalid port", addr)
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("listen address %q: refused, the host must be a loopback address (127.0.0.1 or ::1)", addr)
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

func (s *Server) SetListenAddr(addr string) error {
	a, err := ParseListenAddr(addr)
	if err != nil {
		return err
	}
	s.listenAddr = a
	return nil
}

func (s *Server) livePort() int { return int(s.livePortN.Load()) }

func (s *Server) bind() (net.Listener, string, int, error) {
	if s.listenAddr != "" {
		ln, err := net.Listen("tcp", s.listenAddr)
		if err != nil {
			return nil, "", 0, fmt.Errorf("server: bind %s: %w", s.listenAddr, err)
		}
		tcp := ln.Addr().(*net.TCPAddr)
		return ln, tcp.IP.String(), tcp.Port, nil
	}
	first := startPort()
	ln, port, err := bindFirstFree(first, first+6)
	if err != nil {
		return nil, "", 0, fmt.Errorf("server: bind: %w", err)
	}
	return ln, "127.0.0.1", port, nil
}

func (s *Server) Listen() error {
	ln, host, port, err := s.bind()
	if err != nil {
		return err
	}
	s.Port = port
	s.livePortN.Store(int32(port))
	if err := writePortFile(s.dataDir, port); err != nil {
		log.Printf("server: cannot write the port file: %v", err)
	}
	log.Printf("server: listening on %s (ui=%t)", net.JoinHostPort(host, strconv.Itoa(port)), !s.noUI)
	s.openAuditLog(port)
	self := uint32(os.Geteuid())
	srv := &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, peerKey{}, peerVerdict{allowed: peerAllowedAddr(c.RemoteAddr().String(), c.LocalAddr().String(), self)})
		},
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	s.srv = srv
	s.mu.Unlock()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	srv := s.srv
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Close()
}

const (
	auditLogFile     = "audit.jsonl"
	auditLogMaxBytes = 1 << 20
)

func (s *Server) openAuditLog(port int) {
	lg, err := auditlog.Open(filepath.Join(s.dataDir, auditLogFile), auditLogMaxBytes)
	if err != nil {
		log.Printf("server: audit log unavailable: %v", err)
		return
	}
	if serr := lg.Status(); serr != nil {
		log.Printf("server: ALERT: audit log chain was broken, the old file is kept as %s.broken: %v", auditLogFile, serr)
	}
	_ = lg.Append("start", map[string]string{"port": strconv.Itoa(port)})
	s.audit.Store(lg)
}

type auditKey struct{}

func (s *Server) withAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lg := s.audit.Load(); lg != nil {
			r = r.WithContext(context.WithValue(r.Context(), auditKey{}, lg))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handler() http.Handler {
	return s.withAudit(peerGuard(hostGuard(s.livePort, corsMiddleware(s.pluginAuthorized, s.mux))))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler().ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/api/health", s.handleAPIHealth)
	s.mux.HandleFunc("/api/vitals", s.handleAPIVitals)
	s.mux.HandleFunc("/api/sessions", s.handleAPISessions)
	s.mux.HandleFunc("/api/gate", s.handleAPIGate)
	s.mux.HandleFunc("/api/analytics", s.handleAPIAnalytics)
	s.mux.HandleFunc("/api/stream", s.handleAPIStream)
	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	h := s.source.Health()
	w.Header().Set(ServiceHeader, ServiceName)
	healthy := h.Status == "ok" || h.Status == ""
	if wantsJSON(r) {
		st := h.Status
		if healthy {
			st = "ok"
		}
		body := map[string]any{"service": ServiceName, "status": st}
		if h.Reason != "" && !healthy {
			body["reason"] = h.Reason
		}
		w.Header().Set("Content-Type", "application/json")
		if !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(body)
		return
	}
	if healthy {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	body := h.Status
	if h.Reason != "" {
		body = h.Status + ": " + h.Reason
	}
	_, _ = w.Write([]byte(body))
}

func wantsJSON(r *http.Request) bool {
	return r.URL.Query().Get("format") == "json" ||
		strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (s *Server) handleAPIHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.source.Health())
}

func (s *Server) handleAPIVitals(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.source.Snapshot().Host)
}

func (s *Server) handleAPISessions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.source.Snapshot().Sessions)
}

func (s *Server) handleAPIGate(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.source.Snapshot().Gates)
}

func (s *Server) handleAPIAnalytics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.source.Recent(120))
}

var sseHeartbeat = 15 * time.Second

var maxSSEClients int32 = 16

func (s *Server) handleAPIStream(w http.ResponseWriter, r *http.Request) {
	if !s.acquireSSESlot(w, r) {
		return
	}
	defer s.sseActive.Add(-1)

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	if snap := s.source.Snapshot(); !snap.GeneratedAt.IsZero() {
		writeSSEEvent(w, "snapshot", snap)
		flusher.Flush()
	}

	ch, unsub := s.source.Subscribe()
	defer unsub()

	s.runSSELoop(w, r, flusher, ch)
}

func (s *Server) acquireSSESlot(w http.ResponseWriter, r *http.Request) bool {
	if s.sseActive.Add(1) > maxSSEClients {
		s.sseActive.Add(-1)
		auditReject(r, "sse client limit")
		w.Header().Set("Retry-After", "5")
		http.Error(w, "too many open streams", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (s *Server) runSSELoop(w http.ResponseWriter, r *http.Request, flusher http.Flusher, ch <-chan vmodel.Snapshot) {
	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			writeSSEEvent(w, "snapshot", snap)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

var staticAssets = map[string]string{
	"/":              "index.html",
	"/index.html":    "index.html",
	"/tokens.css":    "tokens.css",
	"/shell.css":     "shell.css",
	"/app.css":       "app.css",
	"/theme-init.js": "theme-init.js",
	"/app.js":        "app.js",
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeAPINotFound(w)
		return
	}
	if s.noUI {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name, ok := staticAssets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if s.serveWebFile(w, r, name) {
		return
	}
	if name != "index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(fallbackHTML))
}

func writeAPINotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":"not found"}` + "\n"))
}

func (s *Server) serveWebFile(w http.ResponseWriter, r *http.Request, name string) bool {
	if s.webDir == "" {
		return false
	}
	f, err := os.Open(filepath.Join(s.webDir, name))
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	http.ServeContent(w, r, name, fi.ModTime(), f)
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Printf("server: json encode: %v", err)
	}
}

func writeSSEEvent(w http.ResponseWriter, event string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("server: sse marshal: %v", err)
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
}

func isLoopbackOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" {
		return false
	}
	if origin != "http://"+u.Host || strings.HasSuffix(u.Host, ":") {
		return false
	}
	return isLoopbackHostname(u.Hostname()) && validOptionalPort(u.Port())
}

func isLoopbackHostname(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost":
		return true
	}
	return false
}

func validOptionalPort(port string) bool {
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func isAPIRead(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/")
}

func corsMiddleware(auth func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "null" {
			if !nullOrigin(auth, w, r) {
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if isAPIRead(r) {
			w.Header().Add("Vary", "Origin")
			if isLoopbackOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func nullOrigin(auth func(*http.Request) bool, w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == http.MethodOptions:
		nullPreflight(w, r)
		return false
	case isAPIRead(r):
		w.Header().Add("Vary", "Origin")
		if !auth(r) {
			refuseNull(w, r, "plugin_token_required", "null origin without a valid plugin token")
			return false
		}
		w.Header().Set("Access-Control-Allow-Origin", "null")
		return true
	}
	refuseNull(w, r, "origin_null_read_only", "null origin outside a read of /api/")
	return false
}

func refuseNull(w http.ResponseWriter, r *http.Request, code, reason string) {
	auditReject(r, reason)
	h := w.Header()
	h.Set("Vary", "Origin")
	h.Set("Access-Control-Allow-Origin", "null")
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`{"ok":false,"error":"` + code + `"}` + "\n"))
}

func nullPreflight(w http.ResponseWriter, r *http.Request) {
	method := strings.ToUpper(strings.TrimSpace(r.Header.Get("Access-Control-Request-Method")))
	if (method != http.MethodGet && method != http.MethodHead) ||
		!strings.HasPrefix(r.URL.Path, "/api/") ||
		!onlyTokenHeader(strings.Join(r.Header.Values("Access-Control-Request-Headers"), ",")) {
		refuseNull(w, r, "origin_null_read_only", "null origin preflight not allowed")
		return
	}
	h := w.Header()
	h.Add("Vary", "Origin")
	h.Add("Vary", "Access-Control-Request-Method")
	h.Add("Vary", "Access-Control-Request-Headers")
	h.Set("Access-Control-Allow-Origin", "null")
	h.Set("Access-Control-Allow-Methods", "GET, HEAD")
	h.Set("Access-Control-Allow-Headers", pluginTokenHeader)
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

func onlyTokenHeader(list string) bool {
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if name != "" && !strings.EqualFold(name, pluginTokenHeader) {
			return false
		}
	}
	return true
}

func allowedHost(host string, port int) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "[::1]":
		return true
	}
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		return false
	}
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost", "::1":
	default:
		return false
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return false
	}
	return port == 0 || n == port
}

func hostGuard(livePort func() int, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Host, livePort()) {
			auditReject(r, "host not loopback")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusMisdirectedRequest)
			_, _ = w.Write([]byte("misdirected request: Host must be a loopback address\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type rejectAudit struct {
	mu      sync.Mutex
	last    time.Time
	skipped int
}

func (a *rejectAudit) allow(now time.Time) (bool, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.last.IsZero() && now.Sub(a.last) < time.Second {
		a.skipped++
		return false, 0
	}
	hidden := a.skipped
	a.last, a.skipped = now, 0
	return true, hidden
}

var rejectLog = &rejectAudit{}

func auditReject(r *http.Request, reason string) {
	ok, hidden := rejectLog.allow(time.Now())
	if !ok {
		return
	}
	cut := func(v string) string {
		if len(v) > 64 {
			v = v[:64]
		}
		return strconv.Quote(v)
	}
	log.Printf("server: audit: rejected request reason=%q method=%s path=%s host=%s remote=%s hidden=%d",
		reason, cut(r.Method), cut(r.URL.Path), cut(r.Host), cut(r.RemoteAddr), hidden)
	if lg, ok := r.Context().Value(auditKey{}).(*auditlog.Log); ok && lg != nil {
		if err := lg.Append("rejected", map[string]string{
			"reason": reason,
			"method": r.Method,
			"path":   r.URL.Path,
			"host":   r.Host,
			"remote": r.RemoteAddr,
			"hidden": strconv.Itoa(hidden),
		}); err != nil {
			log.Printf("server: audit file write failed: %v", err)
		}
	}
}

func bindFirstFree(start, end int) (net.Listener, int, error) {
	for p := start; p <= end; p++ {
		addr := "127.0.0.1:" + strconv.Itoa(p)
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, p, nil
		}
	}
	return nil, 0, fmt.Errorf("no free port in %d-%d", start, end)
}

func writePortFile(dataDir string, port int) error {
	if err := datadir.EnsurePrivate(dataDir); err != nil {
		return err
	}
	path := filepath.Join(dataDir, "vitals.port")
	if err := os.WriteFile(path, []byte(strconv.Itoa(port)), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func resolveWebDir() string {
	if v := os.Getenv("SIGMASHAKE_VITALS_WEB"); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v
		}
	}
	exe, err := os.Executable()
	if err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "web")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if _, err := os.Stat("./web"); err == nil {
		return "./web"
	}
	return ""
}

const fallbackHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>SigmaShake Vitals</title>
<style>body{font-family:monospace;background:#0d1117;color:#c9d1d9;padding:2rem}
h1{color:#58a6ff}pre{background:#161b22;padding:1rem;border-radius:6px;overflow:auto}</style>
</head>
<body>
<h1>SigmaShake Vitals</h1>
<p>Dashboard not yet installed. API endpoints are live:</p>
<ul>
<li><a href="/healthz">/healthz</a></li>
<li><a href="/api/health">/api/health</a></li>
<li><a href="/api/vitals">/api/vitals</a></li>
<li><a href="/api/sessions">/api/sessions</a></li>
<li><a href="/api/gate">/api/gate</a></li>
<li><a href="/api/analytics">/api/analytics</a></li>
<li><a href="/api/stream">/api/stream (SSE)</a></li>
</ul>
<script>
const pre = document.createElement('pre');
document.body.appendChild(pre);
const es = new EventSource('/api/stream');
es.addEventListener('snapshot', e => {
  const d = JSON.parse(e.data);
  pre.textContent = JSON.stringify({
    cpu: d.host?.cpu?.total_pct?.toFixed(1) + '%',
    mem: d.host?.mem?.used_pct?.toFixed(1) + '%',
    sessions: d.sessions?.length,
    alerts: d.alerts?.length,
    at: d.generated_at,
  }, null, 2);
});
</script>
</body></html>
`
