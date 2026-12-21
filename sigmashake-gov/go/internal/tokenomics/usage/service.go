package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	StateIdle     = "idle"
	StateIndexing = "indexing"
	StateReady    = "ready"
	StateError    = "error"
)

const (
	DefaultBytesPerSec     = 64 << 20
	DefaultMinInterval     = 30 * time.Second
	DefaultCheckpointEvery = 60 * time.Second

	MaxDays = 90

	settingsFileName = "settings.json"
)

var ErrBusy = errors.New("usage pass already running")

type Options struct {
	ClaudeRoot      string
	CodexRoot       string
	DataDir         string
	BytesPerSec     int64
	MinInterval     time.Duration
	CheckpointEvery time.Duration
	Now             func() time.Time
	Sleep           func(time.Duration)
}

func DefaultOptions(home, dataDir string) Options {
	claude := filepath.Join(home, ".claude")
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		claude = d
	}
	codex := filepath.Join(home, ".codex")
	if d := os.Getenv("CODEX_HOME"); d != "" {
		codex = d
	}
	return Options{
		ClaudeRoot:      filepath.Join(claude, "projects"),
		CodexRoot:       filepath.Join(codex, "sessions"),
		DataDir:         dataDir,
		BytesPerSec:     DefaultBytesPerSec,
		MinInterval:     DefaultMinInterval,
		CheckpointEvery: DefaultCheckpointEvery,
	}
}

type Progress struct {
	State         string `json:"state"`
	FilesDone     int64  `json:"filesDone"`
	FilesTotal    int64  `json:"filesTotal"`
	BytesDone     int64  `json:"bytesDone"`
	BytesTotal    int64  `json:"bytesTotal"`
	ParseErrors   int64  `json:"parseErrors"`
	LastIndexedAt int64  `json:"lastIndexedAt"`
	Error         string `json:"error,omitempty"`
}

type Service struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	wg     sync.WaitGroup

	mu      sync.Mutex
	idx     *Index
	prog    Progress
	running bool
	lastEnd time.Time
}

func NewService(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = time.Sleep
	}
	if opts.MinInterval <= 0 {
		opts.MinInterval = DefaultMinInterval
	}
	if opts.CheckpointEvery <= 0 {
		opts.CheckpointEvery = DefaultCheckpointEvery
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{opts: opts, ctx: ctx, cancel: cancel, idx: newIndex(), prog: Progress{State: StateIdle}}
}

func (s *Service) Close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Service) load() {
	if s.opts.DataDir == "" {
		return
	}
	ix, err := loadIndex(s.opts.DataDir)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.idx = ix
	if ix.completedAt > 0 {
		s.prog.State = StateReady
	}
	s.mu.Unlock()
}

func (s *Service) index() *Index {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.idx
}

func (s *Service) Trigger() {
	s.once.Do(s.load)
	if s.claim(true) {
		go func() {
			defer s.wg.Done()
			_ = s.pass(s.ctx)
		}()
	}
}

func (s *Service) RunOnce(ctx context.Context) error {
	s.once.Do(s.load)
	if !s.claim(false) {
		return ErrBusy
	}
	defer s.wg.Done()
	return s.pass(ctx)
}

func (s *Service) claim(requireDue bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running || s.ctx.Err() != nil {
		return false
	}
	if requireDue && !s.lastEnd.IsZero() && s.opts.Now().Sub(s.lastEnd) < s.opts.MinInterval {
		return false
	}
	s.running = true
	s.wg.Add(1)
	if _, done := s.idx.stats(); done > 0 {
		s.prog.State = StateReady
	} else {
		s.prog.State = StateIndexing
	}
	return true
}

func (s *Service) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.lastEnd = s.opts.Now()
	if err != nil {
		s.prog.State, s.prog.Error = StateError, err.Error()
		return
	}
	s.prog.State, s.prog.Error = StateReady, ""
}

func (s *Service) startProgress(files int, bytes int64, rebuild bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prog.FilesDone, s.prog.FilesTotal = 0, int64(files)
	s.prog.BytesDone, s.prog.BytesTotal = 0, bytes
	if rebuild {
		s.prog.State = StateIndexing
	}
}

func (s *Service) addBytes(n int) {
	s.mu.Lock()
	s.prog.BytesDone += int64(n)
	s.mu.Unlock()
}

func (s *Service) fileDone() {
	s.mu.Lock()
	s.prog.FilesDone++
	s.mu.Unlock()
}

func (s *Service) Progress() Progress {
	s.mu.Lock()
	p, ix := s.prog, s.idx
	s.mu.Unlock()
	p.ParseErrors, p.LastIndexedAt = ix.stats()
	return p
}

func (s *Service) pass(ctx context.Context) (err error) {
	defer func() { s.finish(err) }()
	now := s.opts.Now()
	cutoff := now.AddDate(0, 0, -retainDays)
	files := enumerate(s.opts.ClaudeRoot, s.opts.CodexRoot)
	live := s.index()
	ix := live
	if ix.shrunk(files) {
		ix = newIndex()
	}
	todo := ix.pending(files)
	var total int64
	for _, f := range todo {
		total += f.size - ix.cursor(f.path).Offset
	}
	s.startProgress(len(todo), total, ix != live)

	lim := &limiter{rate: s.opts.BytesPerSec, now: s.opts.Now, sleep: s.opts.Sleep}
	lastSave := now
	for _, f := range todo {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ierr := s.ingestFile(ctx, ix, f, lim, cutoff); ierr != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		s.fileDone()
		if t := s.opts.Now(); t.Sub(lastSave) >= s.opts.CheckpointEvery {
			_ = ix.save(s.opts.DataDir)
			lastSave = t
		}
	}
	ix.prune(files, cutoff)
	ix.mu.Lock()
	ix.completedAt = now.Unix()
	ix.mu.Unlock()
	if ix != live {
		s.mu.Lock()
		s.idx = ix
		s.mu.Unlock()
	}
	return ix.save(s.opts.DataDir)
}

type Target struct {
	Opus   int `json:"opus"`
	Sonnet int `json:"sonnet"`
	Haiku  int `json:"haiku"`
}

var DefaultTarget = Target{Opus: 30, Sonnet: 65, Haiku: 5}

func (t Target) Validate() error {
	parts := []struct {
		name string
		v    int
	}{{"opus", t.Opus}, {"sonnet", t.Sonnet}, {"haiku", t.Haiku}}
	for _, p := range parts {
		if p.v < 0 || p.v > 100 {
			return fmt.Errorf("%s must be an integer from 0 to 100", p.name)
		}
	}
	if t.Opus+t.Sonnet+t.Haiku != 100 {
		return errors.New("opus + sonnet + haiku must sum to 100")
	}
	return nil
}

func ParseTarget(body io.Reader) (Target, error) {
	var raw struct {
		Opus   *int `json:"opus"`
		Sonnet *int `json:"sonnet"`
		Haiku  *int `json:"haiku"`
	}
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return Target{}, fmt.Errorf("invalid JSON body: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Target{}, errors.New("invalid JSON body: trailing data")
	}
	if raw.Opus == nil || raw.Sonnet == nil || raw.Haiku == nil {
		return Target{}, errors.New("opus, sonnet, and haiku are all required")
	}
	t := Target{Opus: *raw.Opus, Sonnet: *raw.Sonnet, Haiku: *raw.Haiku}
	return t, t.Validate()
}

func (s *Service) Target() Target {
	if s.opts.DataDir == "" {
		return DefaultTarget
	}
	raw, err := os.ReadFile(filepath.Join(s.opts.DataDir, settingsFileName))
	if err != nil {
		return DefaultTarget
	}
	var f struct {
		Target *Target `json:"target"`
	}
	if json.Unmarshal(raw, &f) != nil || f.Target == nil || f.Target.Validate() != nil {
		return DefaultTarget
	}
	return *f.Target
}

func (s *Service) SetTarget(t Target) error {
	if err := t.Validate(); err != nil {
		return err
	}
	if s.opts.DataDir == "" {
		return errors.New("no data directory")
	}
	path := filepath.Join(s.opts.DataDir, settingsFileName)
	doc := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	enc, err := json.Marshal(t)
	if err != nil {
		return err
	}
	doc["target"] = enc
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetIndent("", "  ")
	if err := e.Encode(doc); err != nil {
		return err
	}
	if err := os.MkdirAll(s.opts.DataDir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes())
}

func (s *Service) Report(days int) Report {
	days = max(1, min(days, MaxDays))
	r := s.index().report(s.opts.Now(), days, s.Target())
	r.Index = s.Progress()
	return r
}
