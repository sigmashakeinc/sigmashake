package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/remote"
)

const (
	terminalPeerAttachAuditTool = "terminal.peer-attach"
	terminalPeerAuditClient     = "ssg-terminal-peer"

	termPeersMax           = 16
	peerRelayDialTimeout   = 5 * time.Second
	peerRelayHeaderTimeout = 10 * time.Second

	peerConnectPath  = "/api/terminal/connect"
	peerSessionsPath = "/api/terminal/sessions"
	peerTokenHeader  = "X-SigmaShake-Token"

	peerStatusOK           = "ok"
	peerStatusUnauthorized = "unauthorized"
	peerStatusOffline      = "offline"
	peerStatusError        = "error"

	peerCodeUnauthorized = "peer_unauthorized"
	peerCodeUnreachable  = "peer_unreachable"
	peerCodeRelayed      = "relayed"
)

var (
	termPeersList        = remote.ListPeers
	termPeerLookup       = remote.LookupPeer
	termPeerProbeTimeout = 2 * time.Second
	termPeerWatchEvery   = 5 * time.Second
	termPeerHTTPClient   = newTermPeerClient()
	termPeerRelayRT      = newTermPeerTransport()
	termPeerAddrOK       = remote.IsTailnetAddr
	termPeerRouteOK      = remote.IsTailnetSource
	termPeerDialer       = &net.Dialer{Timeout: peerRelayDialTimeout}
)

var (
	errPeerAddrRefused  = errors.New("peer address is outside the tailnet")
	errPeerRouteRefused = errors.New("peer connection did not leave through the tailnet")
)

var peerRelayMessages = map[string]string{
	peerCodeUnauthorized: "the peer rejected the pairing token",
	peerCodeUnreachable:  "the peer host is unreachable",
}

func newTermPeerTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialTailnetPeer,
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: peerRelayHeaderTimeout,
	}
}

func dialTailnetPeer(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, err
	}
	last := error(errPeerAddrRefused)
	for _, ip := range ips {
		if !termPeerAddrOK(ip) {
			continue
		}
		conn, derr := dialTailnetIP(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		last = derr
	}
	return nil, last
}

func dialTailnetIP(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := termPeerDialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if !termPeerRouteOK(conn.LocalAddr()) {
		conn.Close()
		return nil, errPeerRouteRefused
	}
	return conn, nil
}

func newTermPeerClient() *http.Client {
	return &http.Client{
		Transport: newTermPeerTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type terminalPeerHostJSON struct {
	Name     string                     `json:"name"`
	Status   string                     `json:"status"`
	Error    string                     `json:"error"`
	ProbedAt int64                      `json:"probed_at"`
	Sessions []terminalHostsSessionJSON `json:"sessions"`
}

func fetchTermPeersAsync(ctx context.Context) <-chan []terminalPeerHostJSON {
	ch := make(chan []terminalPeerHostJSON, 1)
	go func() { ch <- probeTermPeers(ctx) }()
	return ch
}

func probeTermPeers(ctx context.Context) []terminalPeerHostJSON {
	peers, err := termPeersList()
	if err != nil {
		log.Print("[terminal/hosts] peer store unreadable")
		return []terminalPeerHostJSON{}
	}
	if len(peers) > termPeersMax {
		peers = peers[:termPeersMax]
	}
	out := make([]terminalPeerHostJSON, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = probeTermPeer(ctx, p)
		}()
	}
	wg.Wait()
	return out
}

func probeTermPeer(ctx context.Context, p remote.Peer) terminalPeerHostJSON {
	out := terminalPeerHostJSON{
		Name:     p.Name,
		ProbedAt: time.Now().UnixMilli(),
		Sessions: []terminalHostsSessionJSON{},
	}
	rows, status, msg := fetchTermPeerSessions(ctx, p)
	out.Status, out.Error = status, capTermHostsString(msg, termHostsMaxMsgLen)
	if status == peerStatusOK {
		out.Sessions = sanitizeTermPeerSessions(rows, p.Name)
	}
	return out
}

func fetchTermPeerSessions(ctx context.Context, p remote.Peer) ([]termHostsSessRaw, string, string) {
	ctx, cancel := context.WithTimeout(ctx, termPeerProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.BaseURL+peerSessionsPath, nil)
	if err != nil {
		return nil, peerStatusError, "peer address is not valid"
	}
	req.Header.Set(peerTokenHeader, p.Token)
	resp, err := termPeerHTTPClient.Do(req)
	if err != nil {
		return nil, peerStatusOffline, "peer is offline"
	}
	defer resp.Body.Close()
	if status, msg := termPeerStatusOf(resp.StatusCode); status != peerStatusOK {
		return nil, status, msg
	}
	var rows []termHostsSessRaw
	if err := json.NewDecoder(io.LimitReader(resp.Body, termHostsMaxBodyBytes+1)).Decode(&rows); err != nil {
		return nil, peerStatusError, "peer returned a session list that is not valid"
	}
	return rows, peerStatusOK, ""
}

func termPeerStatusOf(code int) (string, string) {
	switch code {
	case http.StatusOK:
		return peerStatusOK, ""
	case http.StatusUnauthorized, http.StatusForbidden:
		return peerStatusUnauthorized, "peer rejected the pairing token"
	default:
		return peerStatusError, fmt.Sprintf("peer returned status %d", code)
	}
}

func sanitizeTermPeerSessions(rows []termHostsSessRaw, peerName string) []terminalHostsSessionJSON {
	host := termHostsHostRaw{Probe: termHostsProbeRaw{Sessions: rows}}
	sessions := sanitizeTermHostsHost(host, "").Probe.Sessions
	for i := range sessions {
		sessions[i].Host = peerName
	}
	return sessions
}

type peerRelayRefusal struct {
	status int
	code   string
	msg    string
}

func peerRelayGate(req *http.Request) (remote.Peer, *peerRelayRefusal) {
	if isRemoteListenerRequest(req) || !isLoopbackPeer(req.RemoteAddr) {
		return remote.Peer{}, &peerRelayRefusal{http.StatusForbidden, "not_local", "the peer relay accepts local callers only"}
	}
	name := req.PathValue("peer")
	if !remote.ValidPeerName(name) {
		return remote.Peer{}, &peerRelayRefusal{http.StatusBadRequest, "bad_peer_name", "the peer name is not valid"}
	}
	if req.URL.Query().Get("id") == "" {
		return remote.Peer{}, &peerRelayRefusal{http.StatusBadRequest, "missing_id", "missing ?id="}
	}
	peer, ok := termPeerLookup(name)
	if !ok {
		return remote.Peer{}, &peerRelayRefusal{http.StatusNotFound, "peer_unknown", "no paired peer has this name"}
	}
	return peer, nil
}

type peerRelayError struct{ code string }

func (e *peerRelayError) Error() string { return e.code }

type peerRelayOutcome struct {
	router *Router
	req    *http.Request
	done   bool
}

func (o *peerRelayOutcome) record(code string) {
	if o.done {
		return
	}
	o.done = true
	o.router.peerRelayAudit(o.req, code)
}

func (o *peerRelayOutcome) modify(res *http.Response) error {
	if res.StatusCode != http.StatusSwitchingProtocols {
		clear(res.Header)
		return &peerRelayError{code: peerRelayCodeOf(res.StatusCode)}
	}
	for k := range res.Header {
		if !peerRelayResponseHeaderOK(k) {
			delete(res.Header, k)
		}
	}
	want := res.Request.Header.Get("Upgrade")
	if want == "" || !strings.EqualFold(res.Header.Get("Upgrade"), want) {
		return &peerRelayError{code: peerCodeUnreachable}
	}
	o.record(peerCodeRelayed)
	return nil
}

func (o *peerRelayOutcome) fail(w http.ResponseWriter, _ *http.Request, err error) {
	code := peerCodeUnreachable
	var pe *peerRelayError
	if errors.As(err, &pe) {
		code = pe.code
	}
	o.record(code)
	writeTerminalError(w, http.StatusBadGateway, code, peerRelayMessages[code])
}

func peerRelayCodeOf(status int) string {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return peerCodeUnauthorized
	default:
		return peerCodeUnreachable
	}
}

var peerRelayRequestHeaders = map[string]bool{
	"Upgrade":                  true,
	"Connection":               true,
	"Sec-Websocket-Key":        true,
	"Sec-Websocket-Version":    true,
	"Sec-Websocket-Extensions": true,
	"Sec-Websocket-Protocol":   true,
	"User-Agent":               true,
}

func stripPeerRelayHeaders(h http.Header) {
	for k := range h {
		if !peerRelayRequestHeaders[http.CanonicalHeaderKey(k)] {
			delete(h, k)
		}
	}
}

func peerRelayResponseHeaderOK(name string) bool {
	canon := http.CanonicalHeaderKey(name)
	return canon == "Upgrade" || canon == "Connection" || strings.HasPrefix(canon, "Sec-Websocket-")
}

type peerRelayWriter struct{ http.ResponseWriter }

func (w peerRelayWriter) WriteHeader(code int) {
	if code >= http.StatusContinue && code < http.StatusOK && code != http.StatusSwitchingProtocols {
		clear(w.Header())
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w peerRelayWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func peerRelayRewrite(peer remote.Peer, target *url.URL) func(*httputil.ProxyRequest) {
	return func(pr *httputil.ProxyRequest) {
		pr.Out.URL.Scheme = target.Scheme
		pr.Out.URL.Host = target.Host
		pr.Out.URL.Path = peerConnectPath
		pr.Out.URL.RawPath = ""
		q := pr.In.URL.Query()
		q.Del("token")
		pr.Out.URL.RawQuery = q.Encode()
		pr.Out.Host = ""
		stripPeerRelayHeaders(pr.Out.Header)
		pr.Out.Header.Set(peerTokenHeader, peer.Token)
	}
}

func newPeerRelayProxy(peer remote.Peer, target *url.URL, out *peerRelayOutcome) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite:        peerRelayRewrite(peer, target),
		Transport:      termPeerRelayRT,
		ModifyResponse: out.modify,
		ErrorHandler:   out.fail,
		ErrorLog:       log.New(io.Discard, "", 0),
	}
}

func peerRelayStillValid(orig remote.Peer) bool {
	cur, ok := termPeerLookup(orig.Name)
	return ok && cur.Token == orig.Token && cur.BaseURL == orig.BaseURL
}

func watchPeerRelay(ctx context.Context, cancel context.CancelFunc, orig remote.Peer, every time.Duration) func() {
	quit := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-quit:
				return
			case <-tick.C:
				if !peerRelayStillValid(orig) {
					cancel()
					return
				}
			}
		}
	}()
	return func() {
		close(quit)
		<-finished
	}
}

func (r *Router) handleTerminalPeerConnect(w http.ResponseWriter, req *http.Request) {
	out := &peerRelayOutcome{router: r, req: req}
	peer, refusal := peerRelayGate(req)
	if refusal != nil {
		out.record(refusal.code)
		writeTerminalError(w, refusal.status, refusal.code, refusal.msg)
		return
	}
	target, err := url.Parse(peer.BaseURL)
	if err != nil || target.Host == "" {
		out.fail(w, req, &peerRelayError{code: peerCodeUnreachable})
		return
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := watchPeerRelay(ctx, cancel, peer, termPeerWatchEvery)
	defer stop()
	defer cancel()
	newPeerRelayProxy(peer, target, out).ServeHTTP(peerRelayWriter{w}, req.WithContext(ctx))
}

type terminalPeerAttachAuditRow struct {
	Peer       string    `json:"peer"`
	SessionID  string    `json:"session_id"`
	ReadOnly   bool      `json:"readonly"`
	Outcome    string    `json:"outcome"`
	RemoteAddr string    `json:"remote_addr"`
	UserAgent  string    `json:"user_agent"`
	At         time.Time `json:"at"`
}

func (r *Router) peerRelayAudit(req *http.Request, outcome string) {
	at := time.Now()
	q := req.URL.Query()
	r.terminalWriteAudit(req, terminalPeerAuditClient, terminalPeerAttachAuditTool, terminalPeerAttachAuditRow{
		Peer:       capTermHostsString(req.PathValue("peer"), termHostsMaxNameLen),
		SessionID:  capTermHostsString(q.Get("id"), termHostsMaxNameLen),
		ReadOnly:   q.Get("readonly") == "1",
		Outcome:    outcome,
		RemoteAddr: req.RemoteAddr,
		UserAgent:  cutUserAgent(req.UserAgent()),
		At:         at,
	}, at)
}
