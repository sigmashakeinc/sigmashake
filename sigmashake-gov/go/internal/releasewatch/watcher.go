package releasewatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultInterval     = 5 * time.Minute
	DefaultMaxBackoff   = 30 * time.Minute
	DefaultFetchTimeout = 5 * time.Second

	maxBodyBytes = 64 << 10
)

var versionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.-]{1,32})?$`)

type Release struct {
	Product     string
	Platform    string
	Version     string
	PrevVersion string
	DetectedAt  time.Time
}

type Source struct {
	Product  string
	Platform string
	URL      string
}

type Config struct {
	Sources   []Source
	OnRelease func(Release)
	Fetch     func(ctx context.Context, url string) ([]byte, error)
	StatePath string
	Now       func() time.Time
	After     func(d time.Duration) <-chan time.Time
	Logf      func(format string, args ...any)

	Interval     time.Duration
	MaxBackoff   time.Duration
	FetchTimeout time.Duration
}

type Watcher struct {
	cfg Config

	mu      sync.Mutex
	state   map[string]string
	failing map[string]bool
}

func DefaultSources() []Source {
	return []Source{
		{Product: "ssg", Platform: "", URL: "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/cli-latest.json"},
		{Product: "desktop", Platform: "swift", URL: "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml"},
		{Product: "desktop", Platform: "wails", URL: "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-linux-update.json"},
		{Product: "desktop", Platform: "windows", URL: "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest.json"},
	}
}

func New(cfg Config) (*Watcher, error) {
	if cfg.OnRelease == nil {
		return nil, errors.New("releasewatch: no OnRelease callback")
	}
	if len(cfg.Sources) == 0 {
		return nil, errors.New("releasewatch: no sources")
	}
	fillDefaults(&cfg)
	return &Watcher{
		cfg:     cfg,
		state:   loadState(cfg.StatePath),
		failing: map[string]bool{},
	}, nil
}

func fillDefaults(cfg *Config) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	if cfg.Logf == nil {
		cfg.Logf = func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "[releasewatch] "+format+"\n", args...)
		}
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = DefaultMaxBackoff
	}
	if cfg.MaxBackoff < cfg.Interval {
		cfg.MaxBackoff = cfg.Interval
	}
	if cfg.FetchTimeout <= 0 {
		cfg.FetchTimeout = DefaultFetchTimeout
	}
	if cfg.Fetch == nil {
		client := &http.Client{Timeout: cfg.FetchTimeout}
		cfg.Fetch = func(ctx context.Context, url string) ([]byte, error) {
			return httpFetch(ctx, client, url)
		}
	}
}

func httpFetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
}

func loadState(path string) map[string]string {
	state := map[string]string{}
	if path == "" {
		return state
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	var parsed map[string]string
	if json.Unmarshal(raw, &parsed) != nil {
		return state
	}
	for k, v := range parsed {
		if versionRe.MatchString(v) {
			state[k] = v
		}
	}
	return state
}

func (w *Watcher) saveState() error {
	if w.cfg.StatePath == "" {
		return nil
	}
	raw, err := json.Marshal(w.state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.cfg.StatePath), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(w.cfg.StatePath), ".release-watch-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, w.cfg.StatePath); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (w *Watcher) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.loop(ctx)
	}()
	var once sync.Once
	return func() {
		once.Do(cancel)
		wg.Wait()
	}
}

func (w *Watcher) loop(ctx context.Context) {
	delay := w.cfg.Interval
	for ctx.Err() == nil {
		delay = w.poll(ctx, delay)
		select {
		case <-ctx.Done():
			return
		case <-w.cfg.After(delay):
		}
	}
}

func (w *Watcher) poll(ctx context.Context, delay time.Duration) time.Duration {
	failed := 0
	for _, src := range w.cfg.Sources {
		if ctx.Err() != nil {
			return delay
		}
		if !w.pollSource(ctx, src) {
			failed++
		}
	}
	if failed == len(w.cfg.Sources) {
		next := delay * 2
		if next > w.cfg.MaxBackoff {
			next = w.cfg.MaxBackoff
		}
		return next
	}
	return w.cfg.Interval
}

func sourceKey(src Source) string {
	return src.Product + "/" + src.Platform
}

func (w *Watcher) pollSource(ctx context.Context, src Source) bool {
	key := sourceKey(src)
	version, err := w.fetchVersion(ctx, src)
	if ctx.Err() != nil {
		return true
	}
	if err != nil {
		w.noteFailure(key, err)
		return false
	}
	w.noteSuccess(key)
	w.observe(src, version)
	return true
}

func (w *Watcher) fetchVersion(ctx context.Context, src Source) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, w.cfg.FetchTimeout)
	defer cancel()
	body, err := w.cfg.Fetch(cctx, src.URL)
	if err != nil {
		return "", err
	}
	if trimmed := strings.TrimSpace(string(body)); strings.HasPrefix(trimmed, "<") {
		return appcastVersion(trimmed)
	}
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return "", fmt.Errorf("bad manifest JSON: %w", err)
	}
	if !versionRe.MatchString(m.Version) {
		return "", errors.New("bad version text")
	}
	return m.Version, nil
}

var appcastVersionRe = regexp.MustCompile(`shortVersionString(?:="|>)([^"<]+)`)

func appcastVersion(doc string) (string, error) {
	best := ""
	for _, m := range appcastVersionRe.FindAllStringSubmatch(doc, -1) {
		v := strings.TrimSpace(m[1])
		if !versionRe.MatchString(v) {
			continue
		}
		if best == "" || newer(v, best) {
			best = v
		}
	}
	if best == "" {
		return "", errors.New("bad appcast: no version")
	}
	return best, nil
}

func (w *Watcher) observe(src Source, version string) {
	key := sourceKey(src)
	w.mu.Lock()
	prev, known := w.state[key]
	if known && !newer(version, prev) {
		w.mu.Unlock()
		return
	}
	w.state[key] = version
	if err := w.saveState(); err != nil {
		w.cfg.Logf("state write failed: %v", err)
	}
	w.mu.Unlock()
	if !known {
		return
	}
	w.cfg.OnRelease(Release{
		Product:     src.Product,
		Platform:    src.Platform,
		Version:     version,
		PrevVersion: prev,
		DetectedAt:  w.cfg.Now(),
	})
}

func numericParts(v string) []int {
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	fields := strings.Split(v, ".")
	out := make([]int, len(fields))
	for i, f := range fields {
		out[i], _ = strconv.Atoi(f)
	}
	return out
}

func newer(candidate, current string) bool {
	a, b := numericParts(candidate), numericParts(current)
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func (w *Watcher) noteFailure(key string, err error) {
	w.mu.Lock()
	first := !w.failing[key]
	w.failing[key] = true
	w.mu.Unlock()
	if first {
		w.cfg.Logf("%s manifest failed (keeps the last state): %v", key, err)
	}
}

func (w *Watcher) noteSuccess(key string) {
	w.mu.Lock()
	was := w.failing[key]
	w.failing[key] = false
	w.mu.Unlock()
	if was {
		w.cfg.Logf("%s manifest recovered", key)
	}
}
