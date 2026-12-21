package server

import (
	"errors"
	"net"
	"net/http"
	"strconv"

	"github.com/sigmashakeinc/ssg-go/internal/dashpop"
)

const popProofHeader = "X-SSG-PoP-Proof"

func init() { AuthCaps = append(AuthCaps, "pop1") }

func (r *Router) popVerifier() *dashpop.Verifier {
	r.popOnce.Do(func() { r.popV = dashpop.NewVerifier() })
	return r.popV
}

func listenerPort(req *http.Request) (int, bool) {
	addr, ok := req.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || addr == nil {
		return 0, false
	}
	if t, ok := addr.(*net.TCPAddr); ok {
		return t.Port, t.Port > 0
	}
	_, p, err := net.SplitHostPort(addr.String())
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(p)
	return n, err == nil && n > 0
}

func (o ownerAuth) popKeys() [][]byte {
	if o.state == nil || o.state.cur == "" {
		return nil
	}
	keys := [][]byte{dashpop.DeriveKey([]byte(o.state.cur))}
	if o.state.prev != "" && o.now.Before(o.state.prevUntil) {
		keys = append(keys, dashpop.DeriveKey([]byte(o.state.prev)))
	}
	return keys
}

func authStepPoP(req *http.Request, o ownerAuth, _ operatorLookup) (authResult, bool) {
	header := req.Header.Get(dashpop.HeaderName)
	if header == "" {
		return authResult{}, false
	}
	port, ok := listenerPort(req)
	if !ok || o.pop == nil {
		return authResult{}, true
	}
	res, err := o.pop.Verify(header, req.Method, req.Host, req.RequestURI, port, o.popKeys(), o.now)
	switch {
	case err == nil:
		return authResult{
			authed:    true,
			explicit:  true,
			principal: ownerPrincipal(),
			popProof:  dashpop.Proof(res.Key, res.Nonce, req.Host),
		}, true
	case errors.Is(err, dashpop.ErrNonceCacheFull):
		return authResult{popBusy: true}, true
	default:
		return authResult{}, true
	}
}

func setPoPProof(w http.ResponseWriter, res authResult) {
	if res.popProof != "" {
		w.Header().Set(popProofHeader, res.popProof)
	}
}
