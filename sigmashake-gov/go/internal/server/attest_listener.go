package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	attestSockReadHeaderTimeout = 5 * time.Second
	attestSockIdle              = 30 * time.Second
	attestSockWriteTimeout      = 10 * time.Minute
	attestSockDialProbe         = 300 * time.Millisecond
)

type attestListener struct {
	path string
	ln   net.Listener
	srv  *http.Server
	done chan struct{}
}

func (l *attestListener) close() {
	if l == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = l.srv.Shutdown(ctx)
	_ = l.srv.Close()
	<-l.done
	_ = os.Remove(l.path)
}

func (r *Router) attestSocketHandler() http.Handler {
	mint := r.attestMintHandler()
	evidenceMint := r.evidenceMintHandler()
	statusMint := r.statusMintHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := req.URL.Path
		if !attestSocketServes(req.Method, path) {
			attestRefuse(w, http.StatusNotFound, "not_found")
			return
		}
		for _, h := range []string{"Authorization", "X-SigmaShake-Token", "Cookie", "Origin", "Sec-Fetch-Site", presenceHeader, "X-Forwarded-For"} {
			req.Header.Del(h)
		}
		req.Host = "127.0.0.1"
		switch path {
		case attestMintPath:
			mint(w, req)
			return
		case evidenceMintPath:
			evidenceMint(w, req)
			return
		case statusMintPath:
			statusMint(w, req)
			return
		}
		r.ServeHTTP(w, req)
	})
}

func attestSocketServes(method, path string) bool {
	switch method {
	case http.MethodPost:
		return path == attestMintPath || path == attestUsePath || path == evidenceMintPath || path == evidenceUsePath || path == statusMintPath
	case http.MethodGet:
		return path == statusUsePath
	}
	return false
}

func (r *Router) attestConnContext(ctx context.Context, c net.Conn) context.Context {
	p, err := r.attest.peerFn()(c)
	return withAttestPeer(ctx, attestPeerInfo{p: p, err: err})
}

var errAttestSockBusy = errors.New("another process serves the attest socket")

var errAttestSockUnclear = errors.New("the attest socket is not shown to be stale")

var attestDial = func(path string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", path, timeout)
}

func attestPrepareSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 && runtime.GOOS != "windows" {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	conn, derr := attestDial(path, attestSockDialProbe)
	if derr == nil {
		_ = conn.Close()
		return errAttestSockBusy
	}
	if class, why := config.ClassifyDialError(path, derr); class == config.DialNotOurs {
		return fmt.Errorf("%w: %s: %s", errAttestSockUnclear, path, why)
	}
	if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return rerr
	}
	return nil
}

func (r *Router) serveAttestSocket(path string) (*attestListener, error) {
	if err := config.EnsureAttestSocketDir(path); err != nil {
		return nil, err
	}
	if err := attestPrepareSocket(path); err != nil {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("attest socket: listen %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	srv := &http.Server{
		Handler:           r.attestSocketHandler(),
		ConnContext:       r.attestConnContext,
		ReadHeaderTimeout: attestSockReadHeaderTimeout,
		ReadTimeout:       attestSockReadHeaderTimeout * 2,
		WriteTimeout:      attestSockWriteTimeout,
		IdleTimeout:       attestSockIdle,
		MaxHeaderBytes:    16 << 10,
	}
	l := &attestListener{path: path, ln: ln, srv: srv, done: make(chan struct{})}
	go func() {
		defer close(l.done)
		_ = srv.Serve(ln)
	}()
	return l, nil
}

func (r *Router) startAttestSocket() {
	path := config.AttestSocketPath()
	l, err := r.serveAttestSocket(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: agent-attest socket not started: %v\n", err)
		return
	}
	r.attest.sockMu.Lock()
	old := r.attest.sock
	r.attest.sock = l
	r.attest.sockMu.Unlock()
	old.close()
}

func (r *Router) stopAttestSocket() {
	if r == nil {
		return
	}
	r.attest.sockMu.Lock()
	l := r.attest.sock
	r.attest.sock = nil
	r.attest.sockMu.Unlock()
	l.close()
}
