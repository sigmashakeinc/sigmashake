package diskauto

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	Interval   = 5 * time.Minute
	FirstDelay = time.Minute
	MaxRun     = 30 * time.Minute
	StopWait   = 5 * time.Second
	MaxRepos   = 32
)

type Spawner func(ctx context.Context, exe string, args []string) error

type Config struct {
	Home                         string
	Exe                          func() (string, error)
	Repos                        func() []string
	Holds                        func() []Hold
	Spawn                        Spawner
	Logf                         func(format string, args ...any)
	Interval, FirstDelay, MaxRun time.Duration
}

type Scheduler struct {
	cfg  Config
	wake chan struct{}

	mu      sync.Mutex
	running bool
	lastErr string
}

func New(cfg Config) *Scheduler {
	if cfg.Exe == nil {
		cfg.Exe = os.Executable
	}
	if cfg.Spawn == nil {
		cfg.Spawn = SpawnChild
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.Interval <= 0 {
		cfg.Interval = Interval
	}
	if cfg.FirstDelay <= 0 {
		cfg.FirstDelay = FirstDelay
	}
	if cfg.MaxRun <= 0 {
		cfg.MaxRun = MaxRun
	}
	return &Scheduler{cfg: cfg, wake: make(chan struct{}, 1)}
}

func (s *Scheduler) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *Scheduler) Trigger() {
	s.trigger()
}

func (s *Scheduler) trigger() bool {
	select {
	case s.wake <- struct{}{}:
		return true
	default:
		return false
	}
}

type CleanNowResult string

const (
	CleanNowStarted CleanNowResult = "started"
	CleanNowOff     CleanNowResult = "off"
	CleanNowBusy    CleanNowResult = "busy"
)

func (s *Scheduler) CleanNow() CleanNowResult {
	if !s.switchOn() {
		return CleanNowOff
	}
	if s.Running() || !s.trigger() {
		return CleanNowBusy
	}
	return CleanNowStarted
}

func (s *Scheduler) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.loop(ctx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(StopWait):
		}
	}
}

func (s *Scheduler) loop(ctx context.Context) {
	wait := s.cfg.FirstDelay
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.wake:
			timer.Stop()
		}
		s.RunOnce(ctx)
		wait = s.cfg.Interval
	}
}

func (s *Scheduler) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

func (s *Scheduler) end() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *Scheduler) logOnce(text string) {
	s.mu.Lock()
	same := s.lastErr == text
	s.lastErr = text
	s.mu.Unlock()
	if text != "" && !same {
		s.cfg.Logf("[disk-cleanup] %s", text)
	}
}

func (s *Scheduler) RunOnce(ctx context.Context) (started bool) {
	defer func() {
		if p := recover(); p != nil {
			s.cfg.Logf("[disk-cleanup] tick panic: %v", p)
		}
	}()
	if !s.switchOn() {
		return false
	}
	if !s.begin() {
		return false
	}
	defer s.end()
	exe, err := s.cfg.Exe()
	if err != nil {
		s.logOnce("cannot find the ssg binary: " + err.Error())
		return false
	}
	s.logOnce("")
	if s.cfg.Holds != nil {
		if err := WriteHolds(s.cfg.Home, s.cfg.Holds()); err != nil {
			s.logOnce("cannot save the holds file, the tick is skipped: " + err.Error())
			return false
		}
	}
	cctx, cancel := context.WithTimeout(ctx, s.cfg.MaxRun)
	defer cancel()
	s.logTickResult(ctx, cctx, s.cfg.Spawn(cctx, exe, s.tickArgs()))
	return true
}

func (s *Scheduler) switchOn() bool {
	sw, err := ReadSwitch(s.cfg.Home)
	if err != nil {
		s.logOnce("the switch file is bad, auto cleanup stays off: " + err.Error())
		return false
	}
	return sw.Enabled
}

func (s *Scheduler) tickArgs() []string {
	args := []string{"disk", "tick", "--json"}
	if s.cfg.Repos == nil {
		return args
	}
	repos := s.cfg.Repos()
	if len(repos) > MaxRepos {
		repos = repos[:MaxRepos]
	}
	for _, r := range repos {
		args = append(args, "--repo="+r)
	}
	return args
}

func (s *Scheduler) logTickResult(ctx, cctx context.Context, err error) {
	switch {
	case ctx.Err() != nil:
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		s.cfg.Logf("[disk-cleanup] the tick ran longer than %s and was stopped", s.cfg.MaxRun)
	case err != nil:
		s.cfg.Logf("[disk-cleanup] the tick failed: %v", err)
	}
}

func GitTopLevels(cwds []string, skip ...string) []string {
	skipSet := map[string]bool{}
	for _, s := range skip {
		if s != "" {
			skipSet[filepath.Clean(s)] = true
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, cwd := range cwds {
		top := gitTop(cwd)
		if top == "" || skipSet[top] || seen[top] {
			continue
		}
		seen[top] = true
		out = append(out, top)
	}
	sort.Strings(out)
	return out
}

func gitTop(dir string) string {
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	dir = filepath.Clean(dir)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
