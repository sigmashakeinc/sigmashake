package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

type peerStatus int

const (
	peerUnavailable peerStatus = iota
	peerOK
	peerNotFound
)

var peerUIDLookup = lookupPeerUID

type peerKey struct{}

type peerVerdict struct{ allowed bool }

func peerAllowedAddr(remote, local string, self uint32) bool {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil || !ap.Addr().IsLoopback() {
		return true
	}
	srv, _ := netip.ParseAddrPort(local)
	uid, st := peerUIDLookup(ap, srv)
	switch st {
	case peerOK:
		return uid == self || uid == 0
	case peerNotFound:
		return false
	default:
		return true
	}
}

func peerGuard(next http.Handler) http.Handler {
	self := uint32(os.Geteuid())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var allowed bool
		if v, ok := r.Context().Value(peerKey{}).(peerVerdict); ok {
			allowed = v.allowed
		} else {
			local := ""
			if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && a != nil {
				local = a.String()
			}
			allowed = peerAllowedAddr(r.RemoteAddr, local, self)
		}
		if !allowed {
			auditReject(r, "peer uid not owner")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("forbidden: this API serves only the user that runs the daemon\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func procNetTCPLocal(ap netip.AddrPort) (string, bool) {
	a := ap.Addr().Unmap()
	if !a.Is4() {
		return "", false
	}
	b := a.As4()
	return fmt.Sprintf("%02X%02X%02X%02X:%04X", b[3], b[2], b[1], b[0], ap.Port()), true
}

const tcpEstablished = "01"

func parseProcNetTCP(r io.Reader, local, remote string) (uid uint32, found bool, rows int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 8 {
			continue
		}
		rows++
		if !strings.EqualFold(f[1], local) || !strings.EqualFold(f[2], remote) {
			continue
		}
		if f[3] != tcpEstablished {
			continue
		}
		n, perr := strconv.ParseUint(f[7], 10, 32)
		if perr != nil {
			continue
		}
		return uint32(n), true, rows, nil
	}
	return 0, false, rows, sc.Err()
}
