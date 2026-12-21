package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var scionStatusArgs = []string{"status", "--json"}

const (
	scionStatusTimeout = 2 * time.Second
	scionStatusTTL     = time.Second
	scionStatusMaxOut  = 1 << 20
	scionDiagMax       = 4096
	scionSchemaPrefix  = "scion.status."
	scionPluginID      = "sigmashake-scion"
	scionStatusPath    = "/api/terminal/scion"
)

var errScionTooLarge = errors.New("output too large")

type scionExecFunc func(ctx context.Context, bin string, args []string) ([]byte, error)

type scionFlight struct {
	done chan struct{}
	body []byte
}

type scionSource struct {
	mu      sync.Mutex
	lookup  func() (string, error)
	exec    scionExecFunc
	now     func() time.Time
	logf    func(format string, a ...any)
	timeout time.Duration
	ttl     time.Duration
	bin     string
	body    []byte
	at      time.Time
	flight  *scionFlight
	seen    map[string]bool
	bg      bool
	noBG    bool
}

var scionStatusSource = newScionSource()

func newScionSource() *scionSource {
	return &scionSource{
		lookup:  scionFindBinary,
		exec:    scionRunExec,
		now:     time.Now,
		logf:    log.Printf,
		timeout: scionStatusTimeout,
		ttl:     scionStatusTTL,
		seen:    map[string]bool{},
		noBG:    testing.Testing(),
	}
}

func scionBinaryName() string {
	if runtime.GOOS == "windows" {
		return "scion.exe"
	}
	return "scion"
}

func scionFindBinary() (string, error) {
	if p, err := exec.LookPath("scion"); err == nil {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", exec.ErrNotFound
	}
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin")} {
		p := filepath.Join(dir, scionBinaryName())
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

type scionCapWriter struct {
	buf  bytes.Buffer
	over bool
}

func (w *scionCapWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > scionStatusMaxOut {
		w.over = true
		return 0, errScionTooLarge
	}
	return w.buf.Write(p)
}

var scionWaitDelay = 500 * time.Millisecond

type scionDiagWriter struct {
	buf bytes.Buffer
}

func (w *scionDiagWriter) Write(p []byte) (int, error) {
	if room := scionDiagMax - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

type scionExitError struct {
	ee     *exec.ExitError
	stdout []byte
	stderr []byte
}

func (e *scionExitError) Error() string { return e.ee.Error() }

func (e *scionExitError) Unwrap() error { return e.ee }

func scionHead(b []byte) []byte {
	if len(b) > scionDiagMax {
		b = b[:scionDiagMax]
	}
	return append([]byte(nil), b...)
}

func scionRunExec(ctx context.Context, bin string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = scionWaitDelay
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	winhide.Hide(cmd)
	scionConfigureProc(cmd)
	out := &scionCapWriter{}
	cmd.Stdout = out
	diag := &scionDiagWriter{}
	cmd.Stderr = diag
	err := cmd.Run()
	if out.over || errors.Is(err, errScionTooLarge) {
		return nil, errScionTooLarge
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, &scionExitError{ee: ee, stdout: scionHead(out.buf.Bytes()), stderr: scionHead(diag.buf.Bytes())}
		}
		return nil, err
	}
	return out.buf.Bytes(), nil
}

func scionUnavailable(reason string) []byte {
	b, _ := json.Marshal(map[string]any{"available": false, "reason": reason})
	return b
}

func (s *scionSource) get(ctx context.Context) []byte {
	s.mu.Lock()
	if s.body != nil && s.now().Sub(s.at) < s.ttl {
		b := s.body
		s.mu.Unlock()
		return b
	}
	if f := s.flight; f != nil {
		s.mu.Unlock()
		select {
		case <-f.done:
			return f.body
		case <-ctx.Done():
			return scionUnavailable("timeout")
		}
	}
	f := &scionFlight{done: make(chan struct{})}
	s.flight = f
	s.mu.Unlock()

	finished := false
	defer func() {
		if finished {
			return
		}
		s.mu.Lock()
		f.body = scionUnavailable("scion failed")
		s.body = f.body
		s.at = s.now()
		s.flight = nil
		s.mu.Unlock()
		close(f.done)
	}()

	body, reason := s.fetch()

	s.mu.Lock()
	logIt := false
	if reason == "" {
		s.seen = map[string]bool{}
	} else if !s.seen[reason] {
		s.seen[reason] = true
		logIt = true
	}
	s.body = body
	s.at = s.now()
	s.flight = nil
	f.body = body
	s.mu.Unlock()
	close(f.done)
	finished = true
	if logIt {
		s.logf("[terminal/scion] unavailable: %s", reason)
	}
	return body
}

func scionAttachCheck(body []byte, bc binCheck) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil || obj == nil {
		return body
	}
	raw, err := json.Marshal(bc)
	if err != nil {
		return body
	}
	obj["bin_check"] = raw
	b, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return b
}

func (s *scionSource) fetch() ([]byte, string) {
	s.mu.Lock()
	bin := s.bin
	s.mu.Unlock()
	if bin == "" {
		if p, err := s.lookup(); err == nil && p != "" {
			bin = p
			s.mu.Lock()
			s.bin = p
			s.mu.Unlock()
		}
	}
	devkitBin := ""
	if devkitBinDirFn != nil {
		devkitBin = devkitBinDirFn()
	}
	cands := binCandidatesWith(runtime.GOOS, bin, devkitBin, "scion", true, binServiceDir("scion"))
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	out, bc, err := binReadCands(ctx, cands, "scion", scionStatusArgs, scionBinRunner(s.exec))
	if err != nil {
		reason := scionExecReason(ctx, err)
		if reason == "scion not found" {
			s.mu.Lock()
			s.bin = ""
			s.mu.Unlock()
		}
		return scionAttachCheck(scionUnavailable(reason), bc), reason
	}
	body, reason := scionParse(bytes.TrimSpace(out))
	return scionAttachCheck(body, bc), reason
}

func scionParse(out []byte) ([]byte, string) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(out, &obj) != nil || obj == nil {
		return scionUnavailable("invalid json"), "invalid json"
	}
	var schema string
	if json.Unmarshal(obj["schema"], &schema) != nil || !strings.HasPrefix(schema, scionSchemaPrefix) {
		return scionUnavailable("unexpected schema"), "unexpected schema"
	}
	body, err := json.Marshal(struct {
		Available bool            `json:"available"`
		Status    json.RawMessage `json:"status"`
	}{true, json.RawMessage(out)})
	if err != nil {
		return scionUnavailable("invalid json"), "invalid json"
	}
	return body, ""
}

func (s *scionSource) peek() ([]byte, bool) {
	s.mu.Lock()
	b := s.body
	start := !s.noBG && !s.bg && s.flight == nil && (b == nil || s.now().Sub(s.at) >= s.ttl)
	if start {
		s.bg = true
	}
	s.mu.Unlock()
	if start {
		go s.refresh()
	}
	return b, b != nil
}

func (s *scionSource) refresh() {
	defer func() {
		panicked := recover() != nil
		s.mu.Lock()
		s.bg = false
		logIt := false
		if panicked && !s.seen["scion refresh panic"] {
			s.seen["scion refresh panic"] = true
			logIt = true
		}
		s.mu.Unlock()
		if logIt {
			s.logf("[terminal/scion] unavailable: %s", "scion refresh panic")
		}
	}()
	s.get(context.Background())
}

func scionExecReason(ctx context.Context, err error) string {
	var ee *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errScionTooLarge):
		return errScionTooLarge.Error()
	case errors.As(err, &ee):
		return "scion exited " + strconv.Itoa(ee.ExitCode())
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return "scion not found"
	}
	return "scion failed"
}

func (r *Router) handleTerminalScion(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(scionStatusSource.get(req.Context()))
}

func (r *Router) registerTerminalScion() {
	r.mux.HandleFunc("GET "+scionStatusPath, r.handleTerminalScion)
}

func browserPluginScionAllowed(pluginID, method, path string) bool {
	if pluginID != scionPluginID || method != http.MethodGet || path != scionStatusPath {
		return false
	}
	return scionSeededInstallOnDisk()
}

func scionSeededInstallOnDisk() bool {
	for _, spec := range agenticPluginSpecs {
		if spec.ID != scionPluginID {
			continue
		}
		loaded, reason := pluginsLoadOne(pluginsRoot(), scionPluginID)
		if reason != "" || loaded.install.Source != "" {
			return false
		}
		shape := phostSeededShape{id: spec.ID, version: spec.Version, name: spec.Name, scope: browserPluginScopeOrdinary}
		return phostSeededShapeMatches(loaded.manifest, loaded.install, shape)
	}
	return false
}
