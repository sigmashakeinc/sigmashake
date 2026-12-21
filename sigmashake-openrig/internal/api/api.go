package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

const Version = "0.1.0"

const DefaultMaxTotalSeats = 16

const maxBodyBytes = 1 << 20

var pageOrigins = map[string]bool{"http://127.0.0.1:5599": true, "http://localhost:5599": true}

type Deps struct {
	Store              *store.Store
	Seats              *seat.Client
	Mail               *clients.Mailbox
	Board              *clients.Board
	Token              string
	DashboardTokenFile string
	IntrospectTimeout  time.Duration
	MaxSeats           int
	MaxTotalSeats      int
	AgentOS            *brief.AgentOS
	Mesh               *clients.Mesh
	CICD               *clients.CICD
	GitHead            func(ctx context.Context, dir string) string
	DispatchWait       time.Duration
	DispatchTimeout    time.Duration
	AutoDownGrace      time.Duration
	AutoDownStale      time.Duration
	DefaultCwd         string
	BriefDir           string
	Wt                 func(ctx context.Context, dir string, args ...string) (string, string, error)
	SeatTmpRoot        string
	ReadyTimeout       time.Duration
	Poll               time.Duration
	Heartbeat          time.Duration
	Now                func() time.Time
	Logf               func(format string, a ...any)
	HostGOOS           string
	CLIFileExists      func(path string) bool
	CommitOnOrigin     func(ctx context.Context, dir, sha string) (bool, error)
	SessionsOn         func() bool
	SessionsOnFor      func(id string) bool
}

type Server struct {
	d        Deps
	hub      *hub
	mux      *http.ServeMux
	opMu     sync.Mutex
	swarmMu  sync.Mutex
	life     context.Context
	endLife  context.CancelFunc
	stop     chan struct{}
	stopOnce sync.Once
	taskMu   sync.Mutex
	tasks    map[string]context.CancelFunc

	hostMu sync.Mutex
	host   string

	notes sync.WaitGroup

	intro introspector

	adMu           sync.Mutex
	autoDownWarned map[string]bool
	autoDownFailed map[string]autoDownMemo
	autoDownKept   map[string]string
}

func New(d Deps) *Server {
	fillTimeDefaults(&d)
	fillSeamDefaults(&d)
	s := &Server{d: d, hub: newHub(), mux: http.NewServeMux(), stop: make(chan struct{}), tasks: map[string]context.CancelFunc{}}
	s.life, s.endLife = context.WithCancel(context.Background())
	m := s.mux
	m.HandleFunc("GET /healthz", s.handleHealth)
	m.HandleFunc("GET /api/rigs", s.handleList)
	m.HandleFunc("GET /api/rigs/{name}", s.handleGet)
	m.HandleFunc("POST /api/rigs", s.handleUp)
	m.HandleFunc("POST /api/rigs/{name}/down", s.handleDown)
	m.HandleFunc("POST /api/rigs/{name}/restore", s.handleRestore)
	m.HandleFunc("POST /api/rigs/{name}/send", s.handleSend)
	m.HandleFunc("POST /api/rigs/{name}/broadcast", s.handleBroadcast)
	m.HandleFunc("GET /api/rigs/{name}/queue", s.handleQueueList)
	m.HandleFunc("POST /api/rigs/{name}/queue", s.handleQueueOp)
	m.HandleFunc("GET /api/agenda", s.handleAgenda)
	m.HandleFunc("GET /api/events", s.handleEvents)
	m.HandleFunc("GET /api/mesh", s.handleMesh)
	m.HandleFunc("GET /api/cicd", s.handleCICD)
	return s
}

func fillTimeDefaults(d *Deps) {
	if d.ReadyTimeout <= 0 {
		d.ReadyTimeout = 15 * time.Second
	}
	if d.Poll <= 0 {
		d.Poll = 500 * time.Millisecond
	}
	if d.Heartbeat <= 0 {
		d.Heartbeat = 15 * time.Second
	}
	if d.DispatchWait <= 0 {
		d.DispatchWait = 3 * time.Second
	}
	if d.DispatchTimeout <= 0 {
		d.DispatchTimeout = 2 * time.Hour
	}
}

func fillSeamDefaults(d *Deps) {
	if d.MaxSeats <= 0 {
		d.MaxSeats = spec.DefaultMaxSeats
	}
	if d.MaxTotalSeats <= 0 {
		d.MaxTotalSeats = DefaultMaxTotalSeats
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logf == nil {
		d.Logf = func(string, ...any) {}
	}
	if d.HostGOOS == "" {
		d.HostGOOS = runtime.GOOS
	}
	if d.CommitOnOrigin == nil {
		d.CommitOnOrigin = clients.OnOrigin
	}
}

func (s *Server) Shutdown() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.endLife()
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, "host is not loopback")
			return
		}
		origin, ok := s.checkOrigin(w, r)
		if !ok || !s.checkMethod(w, r, origin) {
			return
		}
		if id := r.Header.Get(datadir.SessionIDHeader); id != "" {
			r = r.WithContext(datadir.WithSession(r.Context(), id))
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) checkOrigin(w http.ResponseWriter, r *http.Request) (origin string, ok bool) {
	origin = r.Header.Get("Origin")
	switch {
	case origin == "null":
		return origin, s.nullOrigin(w, r)
	case origin == "":
		return origin, true
	}
	if u, err := url.Parse(origin); err != nil || !loopbackHost(u.Host) {
		writeErr(w, http.StatusForbidden, "origin is not loopback")
		return origin, false
	}
	if pageOrigins[origin] {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	return origin, true
}

func (s *Server) checkMethod(w http.ResponseWriter, r *http.Request, origin string) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return true
	case http.MethodOptions:
		if preflightAllowed(origin, r.URL.Path, r.Header.Get("Access-Control-Request-Method")) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
			w.Header().Set("Access-Control-Allow-Headers", pluginTokenHeader)
		}
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	if !s.authorized(r) {
		writeErr(w, http.StatusUnauthorized, "bearer token required")
		return false
	}
	return true
}

func (s *Server) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && s.d.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.d.Token)) == 1
}

func loopbackHost(hostport string) bool {
	h := hostport
	if sh, _, err := net.SplitHostPort(hostport); err == nil {
		h = sh
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

const ServiceName = "openrigd"

func CheckLoopbackIPAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q is not host:port", addr)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("address %q is not a loopback IP", addr)
	}
	return nil
}

func CheckLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q is not host:port", addr)
	}
	if !loopbackHost(host) {
		return fmt.Errorf("address %q is not loopback", addr)
	}
	return nil
}

func CheckBound(addr net.Addr) error {
	if ta, ok := addr.(*net.TCPAddr); !ok || !ta.IP.IsLoopback() {
		return fmt.Errorf("listener address %s is not loopback", addr)
	}
	return nil
}

func CheckLoopbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || !loopbackHost(u.Host) {
		return fmt.Errorf("url %q is not an http loopback url", raw)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) sessionsOff(ctx context.Context) bool {
	if id := datadir.SessionFrom(ctx); id != "" && s.d.SessionsOnFor != nil {
		return !s.d.SessionsOnFor(id)
	}
	return s.d.SessionsOn != nil && !s.d.SessionsOn()
}

func writeSessionsOff(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]string{"error": datadir.SessionsOffText, "code": "openrig_sessions_off"})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"ok": true, "service": ServiceName, "version": Version, "platform": osName(), "sessions": !s.sessionsOff(r.Context()), "rigs": len(s.d.Store.List())}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	rigs := s.d.Store.List()
	if vals, filtered := r.URL.Query()["status"]; filtered {
		if len(vals) != 1 || vals[0] != "up" {
			writeErr(w, http.StatusBadRequest, "unknown status filter")
			return
		}
		rigs = upRigs(rigs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"rigs": publicRigs(rigs)})
}

func upRigs(rs []store.Rig) []store.Rig {
	out := []store.Rig{}
	for _, r := range rs {
		if r.Status == "up" {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	rig, ok := s.d.Store.Get(r.PathValue("name"))
	if !ok {
		writeErr(w, http.StatusNotFound, "rig not found")
		return
	}
	writeJSON(w, http.StatusOK, publicRig(rig))
}

type rigView struct {
	Name      string        `json:"name"`
	Status    string        `json:"status"`
	Goal      string        `json:"goal"`
	CreatedAt time.Time     `json:"createdAt"`
	Seats     []store.Seat  `json:"seats"`
	Edges     []spec.Edge   `json:"edges"`
	Swarm     string        `json:"swarm,omitempty"`
	Blocks    []store.Block `json:"blocks,omitempty"`
	Replies   []store.Reply `json:"replies,omitempty"`
	Down      bool          `json:"down,omitempty"`
	Owner     string        `json:"owner,omitempty"`
}

func publicRig(r store.Rig) rigView {
	return rigView{Name: r.Name, Status: r.Status, Goal: r.Goal, CreatedAt: r.CreatedAt, Seats: r.Seats, Edges: r.Edges, Swarm: r.Swarm, Blocks: r.Blocks, Replies: r.Replies, Down: r.Down, Owner: r.Owner}
}

func publicRigs(rs []store.Rig) []rigView {
	out := make([]rigView, 0, len(rs))
	for _, r := range rs {
		out = append(out, publicRig(r))
	}
	return out
}

func (s *Server) mailHost(ctx context.Context) (string, error) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if s.host != "" {
		return s.host, nil
	}
	if s.d.Mail == nil {
		return "", errors.New("mailbox client is not set")
	}
	h, err := s.d.Mail.Host(ctx)
	if err == nil {
		s.host = h
	}
	return h, err
}

type agendaItem struct {
	ID       string   `json:"id"`
	Lane     string   `json:"lane"`
	Kind     string   `json:"kind"`
	Status   string   `json:"status"`
	Title    string   `json:"title"`
	StartsAt int64    `json:"startsAt"`
	EndsAt   *int64   `json:"endsAt"`
	Source   string   `json:"source"`
	Ref      *string  `json:"ref"`
	ParentID *string  `json:"parentId"`
	Paths    []string `json:"paths"`
}

type agendaLane struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Order  int    `json:"order"`
	Source string `json:"source"`
}

const agendaMax = 200

var agendaStatus = map[string]string{store.Starting: "waiting", store.Ready: "running", store.Failed: "failed", store.Exited: "done"}

func agendaRigs(rigs []store.Rig) []store.Rig {
	live, ended := []store.Rig{}, []store.Rig{}
	for _, r := range rigs {
		if rigIsLive(r) {
			live = append(live, r)
		} else {
			ended = append(ended, r)
		}
	}
	newest := func(rs []store.Rig) {
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].CreatedAt.After(rs[j].CreatedAt) })
	}
	newest(live)
	newest(ended)
	return append(live, ended...)
}

func rigIsLive(r store.Rig) bool {
	if r.Down {
		return false
	}
	for _, st := range r.Seats {
		if st.Status == store.Starting || st.Status == store.Ready {
			return true
		}
	}
	return false
}

func (s *Server) handleAgenda(w http.ResponseWriter, _ *http.Request) {
	lanes, items := []agendaLane{}, []agendaItem{}
outer:
	for _, rig := range agendaRigs(s.d.Store.List()) {
		for _, st := range rig.Seats {
			if len(items) == agendaMax {
				break outer
			}
			lane := "agent:" + st.Address
			var ref *string
			if st.SessionID != "" {
				id := st.SessionID
				ref = &id
			}
			status := agendaStatus[st.Status]
			title := rig.Name + "/" + st.ID + " (" + st.Agent + ")"
			if st.Asleep {
				status, title = "blocked", title+" (asleep)"
			}
			lanes = append(lanes, agendaLane{ID: lane, Name: st.Address, Kind: "agent", Order: len(lanes), Source: "openrig"})
			items = append(items, agendaItem{
				ID: "openrig:" + st.Address, Lane: lane, Kind: "session", Status: status,
				Title: title, StartsAt: rig.CreatedAt.UnixMilli(),
				Source: "openrig", Ref: ref, Paths: []string{},
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"at": s.d.Now().UnixMilli(), "lanes": lanes, "items": items})
}
