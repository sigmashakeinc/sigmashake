package dashauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

const (
	DefaultTimeout = 3 * time.Second

	CapPoP = "pop1"

	maxOutput = 64 << 10
)

var (
	ErrNoToken          = errors.New("dashauth: no dashboard token")
	ErrStoreUnavailable = fmt.Errorf("%w: token_store_unavailable", ErrNoToken)
)

type Snapshot struct {
	Token       string
	Caps        []string
	AuthEnabled bool
	Legacy      bool
	FromFile    bool
}

func (s Snapshot) HasCap(name string) bool { return slices.Contains(s.Caps, name) }

func (s Snapshot) PoP() bool { return s.HasCap(CapPoP) }

type Config struct {
	BinaryPath func() (string, error)
	FileToken  func() string
	Timeout    time.Duration
}

type TokenSource struct {
	cfg Config
	mu  sync.Mutex
	got *Snapshot
}

func NewTokenSource(cfg Config) *TokenSource {
	if cfg.BinaryPath == nil {
		cfg.BinaryPath = daemon.ResolveSsgBinary
	}
	if cfg.FileToken == nil {
		cfg.FileToken = daemon.ReadDashboardToken
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	return &TokenSource{cfg: cfg}
}

func (t *TokenSource) Invalidate() {
	t.mu.Lock()
	t.got = nil
	t.mu.Unlock()
}

func (t *TokenSource) Get(ctx context.Context) (Snapshot, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.got != nil {
		return *t.got, nil
	}
	snap, err := t.read(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if snap.Token != "" {
		c := snap
		t.got = &c
	}
	return snap, nil
}

type tokenReply struct {
	Token       *string  `json:"token"`
	AuthEnabled *bool    `json:"auth_enabled"`
	Caps        []string `json:"caps"`
	Error       string   `json:"error"`
}

func (t *TokenSource) read(ctx context.Context) (Snapshot, error) {
	if ctx.Err() != nil {
		return Snapshot{}, fmt.Errorf("%w: ssg timed out", ErrNoToken)
	}
	bin, err := t.cfg.BinaryPath()
	if err != nil || bin == "" {
		return t.fromFile()
	}
	ctx, cancel := context.WithTimeout(ctx, t.cfg.Timeout)
	defer cancel()

	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "dashboard", "token", "--json")
	cmd.Stdout = &limitedWriter{w: &out, n: maxOutput}
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return Snapshot{}, fmt.Errorf("%w: ssg timed out", ErrNoToken)
		}
		return t.fromFile()
	}
	waitErr := cmd.Wait()

	var reply tokenReply
	parsed := json.Unmarshal(out.Bytes(), &reply) == nil
	if parsed && reply.Error == "token_store_unavailable" {
		return Snapshot{}, ErrStoreUnavailable
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return Snapshot{}, fmt.Errorf("%w: ssg timed out", ErrNoToken)
		}
		return Snapshot{}, fmt.Errorf("%w: ssg failed", ErrNoToken)
	}
	if !parsed || reply.Error != "" {
		return Snapshot{}, fmt.Errorf("%w: unreadable ssg reply", ErrNoToken)
	}

	snap := Snapshot{AuthEnabled: reply.AuthEnabled == nil || *reply.AuthEnabled, Caps: reply.Caps, Legacy: reply.Caps == nil}
	if !snap.AuthEnabled {
		return snap, nil
	}
	if reply.Token == nil || *reply.Token == "" {
		return Snapshot{}, fmt.Errorf("%w: ssg has no token yet", ErrNoToken)
	}
	snap.Token = *reply.Token
	return snap, nil
}

func (t *TokenSource) fromFile() (Snapshot, error) {
	tok := t.cfg.FileToken()
	if tok == "" {
		return Snapshot{}, fmt.Errorf("%w: ssg did not start and the token file is empty", ErrNoToken)
	}
	return Snapshot{Token: tok, AuthEnabled: true, Legacy: true, FromFile: true}, nil
}

type limitedWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if room := l.n - l.w.Len(); room > 0 {
		if len(p) > room {
			l.w.Write(p[:room])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}
