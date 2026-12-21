package originwatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

type Source string

const (
	SourceLocalRef Source = "local-ref"
	SourceLsRemote Source = "ls-remote"
)

const (
	DefaultLocalInterval  = 2 * time.Second
	DefaultRemoteInterval = 60 * time.Second
	DefaultMaxBackoff     = 15 * time.Minute
	DefaultGitTimeout     = 5 * time.Second

	recentMax = 32
)

type Push struct {
	SHA        string
	PrevSHA    string
	Source     Source
	DetectedAt time.Time
}

type Config struct {
	Repo   string
	OnPush func(Push)
	Git    Runner
	Now    func() time.Time
	After  func(d time.Duration) <-chan time.Time
	Logf   func(format string, args ...any)

	LocalInterval  time.Duration
	RemoteInterval time.Duration
	MaxBackoff     time.Duration
	GitTimeout     time.Duration
}

type Watcher struct {
	cfg Config

	mu      sync.Mutex
	seeded  map[Source]bool
	current string
	recent  []string
	failing map[Source]bool

	remoteDelay time.Duration
}

func New(cfg Config) (*Watcher, error) {
	if cfg.Repo == "" {
		return nil, errors.New("originwatch: no repository path")
	}
	if cfg.OnPush == nil {
		return nil, errors.New("originwatch: no OnPush callback")
	}
	if err := fillGit(&cfg); err != nil {
		return nil, err
	}
	fillClock(&cfg)
	fillTiming(&cfg)
	return &Watcher{
		cfg:         cfg,
		seeded:      map[Source]bool{},
		failing:     map[Source]bool{},
		remoteDelay: cfg.RemoteInterval,
	}, nil
}

func fillGit(cfg *Config) error {
	if cfg.Git != nil {
		return nil
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return fmt.Errorf("originwatch: git is not on PATH: %w", err)
	}
	cfg.Git = NewGitRunner(bin)
	return nil
}

func fillClock(cfg *Config) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	if cfg.Logf == nil {
		cfg.Logf = func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "[originwatch] "+format+"\n", args...)
		}
	}
}

func fillTiming(cfg *Config) {
	if cfg.LocalInterval <= 0 {
		cfg.LocalInterval = DefaultLocalInterval
	}
	if cfg.RemoteInterval <= 0 {
		cfg.RemoteInterval = DefaultRemoteInterval
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = DefaultMaxBackoff
	}
	if cfg.MaxBackoff < cfg.RemoteInterval {
		cfg.MaxBackoff = cfg.RemoteInterval
	}
	if cfg.GitTimeout <= 0 {
		cfg.GitTimeout = DefaultGitTimeout
	}
}

func (w *Watcher) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		w.loop(ctx, w.pollLocal)
	}()
	go func() {
		defer wg.Done()
		w.loop(ctx, w.pollRemote)
	}()
	var once sync.Once
	return func() {
		once.Do(cancel)
		wg.Wait()
	}
}

func (w *Watcher) loop(ctx context.Context, poll func(ctx context.Context) time.Duration) {
	for ctx.Err() == nil {
		d := poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-w.cfg.After(d):
		}
	}
}

func (w *Watcher) pollLocal(ctx context.Context) time.Duration {
	out, err := w.git(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main")
	if ctx.Err() != nil {
		return w.cfg.LocalInterval
	}
	if err != nil {
		w.noteFailure(SourceLocalRef, err)
		return w.cfg.LocalInterval
	}
	sha, ok := parseRevParse(out)
	if !ok {
		w.noteFailure(SourceLocalRef, errors.New("bad SHA in rev-parse output"))
		return w.cfg.LocalInterval
	}
	w.noteSuccess(SourceLocalRef)
	w.observe(SourceLocalRef, sha)
	return w.cfg.LocalInterval
}

func (w *Watcher) pollRemote(ctx context.Context) time.Duration {
	out, err := w.git(ctx, "ls-remote", "origin", "refs/heads/main")
	if ctx.Err() != nil {
		return w.remoteDelay
	}
	var sha string
	if err == nil {
		var ok bool
		if sha, ok = parseLsRemote(out); !ok {
			err = errors.New("no valid refs/heads/main line in ls-remote output")
		}
	}
	if err != nil {
		w.noteFailure(SourceLsRemote, err)
		w.backOff(err)
		return w.remoteDelay
	}
	w.noteSuccess(SourceLsRemote)
	w.remoteDelay = w.cfg.RemoteInterval
	w.observe(SourceLsRemote, sha)
	return w.remoteDelay
}

func (w *Watcher) backOff(err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		w.remoteDelay = w.cfg.MaxBackoff
		return
	}
	w.remoteDelay *= 2
	if w.remoteDelay > w.cfg.MaxBackoff {
		w.remoteDelay = w.cfg.MaxBackoff
	}
}

func (w *Watcher) git(ctx context.Context, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, w.cfg.GitTimeout)
	defer cancel()
	return w.cfg.Git(cctx, w.cfg.Repo, args...)
}

func (w *Watcher) observe(src Source, sha string) {
	w.mu.Lock()
	if !w.seeded[src] {
		w.seeded[src] = true
		w.remember(sha)
		if src == SourceLsRemote || w.current == "" {
			w.current = sha
		}
		w.mu.Unlock()
		return
	}
	if w.seen(sha) {
		w.mu.Unlock()
		return
	}
	push := Push{SHA: sha, PrevSHA: w.current, Source: src, DetectedAt: w.cfg.Now()}
	w.current = sha
	w.remember(sha)
	w.mu.Unlock()
	w.cfg.OnPush(push)
}

func (w *Watcher) seen(sha string) bool {
	for _, s := range w.recent {
		if s == sha {
			return true
		}
	}
	return false
}

func (w *Watcher) remember(sha string) {
	if w.seen(sha) {
		return
	}
	w.recent = append(w.recent, sha)
	if len(w.recent) > recentMax {
		w.recent = append(w.recent[:0], w.recent[len(w.recent)-recentMax:]...)
	}
}

func (w *Watcher) noteFailure(src Source, err error) {
	w.mu.Lock()
	first := !w.failing[src]
	w.failing[src] = true
	w.mu.Unlock()
	if first {
		w.cfg.Logf("%s detector failed (keeps the last state): %v", src, err)
	}
}

func (w *Watcher) noteSuccess(src Source) {
	w.mu.Lock()
	was := w.failing[src]
	w.failing[src] = false
	w.mu.Unlock()
	if was {
		w.cfg.Logf("%s detector recovered", src)
	}
}
