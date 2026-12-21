package fleetpublish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultDebounce     = 30 * time.Second
	defaultPollInterval = 5 * time.Second
	defaultBackoffMin   = time.Minute
	defaultBackoffMax   = 30 * time.Minute
)

func (o Options) withDefaults() Options {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Debounce <= 0 {
		o.Debounce = defaultDebounce
	}
	if o.PollInterval <= 0 {
		o.PollInterval = defaultPollInterval
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = defaultBackoffMin
	}
	if o.BackoffMax <= 0 {
		o.BackoffMax = defaultBackoffMax
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = o.BackoffMin
	}
	return o
}

func signature(sources []string) (string, error) {
	h := sha256.New()
	var lines []string
	for _, src := range sources {
		if err := signatureLines(src, &lines); err != nil {
			return "", errors.New("a rule source could not be read")
		}
	}
	sort.Strings(lines)
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func signatureLines(src string, lines *[]string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skip, ret := hiddenEntry(src, p, d); skip {
			return ret
		}
		if notRulesFile(d) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		*lines = append(*lines, fmt.Sprintf("%s|%d|%d", p, fi.Size(), fi.ModTime().UnixNano()))
		return nil
	})
}

func Start(ctx context.Context, opts Options) (stop func()) {
	opts = opts.withDefaults()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runLoop(ctx, opts)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

type watchState struct {
	opts             Options
	lastSig, lastErr string
	haveSig          bool
	due, retryAt     time.Time
	backoff          time.Duration
	lastHash         string
}

func runLoop(ctx context.Context, opts Options) {
	w := &watchState{opts: opts}
	tick := time.NewTicker(opts.PollInterval)
	defer tick.Stop()
	for {
		w.step(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (w *watchState) step(ctx context.Context, now time.Time) {
	sig, err := signature(w.opts.Sources)
	if err != nil {
		if err.Error() != w.lastErr {
			w.lastErr = err.Error()
			w.opts.Logf("fleet publisher: %v", err)
		}
		return
	}
	w.lastErr = ""
	w.trackSignature(sig, now)
	if w.due.IsZero() || now.Before(w.due) || now.Before(w.retryAt) {
		return
	}
	res, perr := publish(ctx, w.opts, false, w.lastHash)
	if ctx.Err() != nil {
		return
	}
	if perr == nil {
		w.lastHash, w.due, w.backoff = res.Hash, time.Time{}, 0
		if res.Published {
			w.opts.Logf("fleet publisher: published version %d (%d files)", res.Version, res.FileCount)
		}
		return
	}
	w.onPublishError(now, perr)
}

func (w *watchState) trackSignature(sig string, now time.Time) {
	switch {
	case !w.haveSig:
		w.haveSig, w.lastSig, w.due = true, sig, now
	case sig != w.lastSig:
		w.lastSig, w.due = sig, now.Add(w.opts.Debounce)
		w.retryAt, w.backoff = time.Time{}, 0
	}
}

func (w *watchState) onPublishError(now time.Time, perr error) {
	var pe *PublishError
	if !errors.As(perr, &pe) {
		pe = &PublishError{Code: "publish_failed"}
	}
	if pe.Local {
		w.due = time.Time{}
		if pe.Code == "secret_detected" {
			for _, f := range pe.Findings {
				w.opts.Logf("fleet publisher: secret_detected pattern=%s file=%s line=%d", f.Pattern, f.Path, f.Line)
			}
		}
		w.opts.Logf("fleet publisher: %s; waiting for the next change", pe.Code)
		return
	}
	switch {
	case w.backoff == 0:
		w.backoff = w.opts.BackoffMin
	default:
		w.backoff *= 2
	}
	if w.backoff > w.opts.BackoffMax {
		w.backoff = w.opts.BackoffMax
	}
	w.retryAt = now.Add(w.backoff)
	w.opts.Logf("fleet publisher: %s; retry in %s", pe.Code, w.backoff)
}

type Config struct { //goperf:ignore GP001 wire key order
	RulesetID string   `json:"ruleset_id"`
	Sources   []string `json:"sources"`
	Enabled   bool     `json:"enabled"`
	GroupID   string   `json:"group_id,omitempty"`
	Auto      bool     `json:"auto,omitempty"`
}

func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.RulesetID == "" {
		return errors.New("publisher.ruleset_id is empty")
	}
	if len(c.Sources) == 0 {
		return errors.New("publisher.sources is empty")
	}
	return nil
}

const maxConfigBytes = 1 << 20

func readConfigObject(path string) (map[string]json.RawMessage, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxConfigBytes {
		return nil, errors.New("fleet.json is not a regular file of bounded size")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	obj := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return obj, nil
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, errors.New("fleet.json is not a valid JSON object")
	}
	return obj, nil
}

func LoadConfig(path string) (cfg Config, present bool, err error) {
	obj, err := readConfigObject(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	raw, ok := obj["publisher"]
	if !ok {
		return Config{}, false, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, false, errors.New("fleet.json publisher is not valid")
	}
	return cfg, true, nil
}

func SaveConfig(path string, cfg Config) error {
	obj, err := readConfigObject(path)
	if errors.Is(err, os.ErrNotExist) {
		obj, err = map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return err
	}
	if cfg.Sources == nil {
		cfg.Sources = []string{}
	}
	enc, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	obj["publisher"] = enc
	return writeConfigObject(path, obj)
}

func ClearAutoConfig(path string) (bool, error) {
	obj, err := readConfigObject(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, ok := obj["publisher"]
	if !ok {
		return false, nil
	}
	var cfg Config
	if json.Unmarshal(raw, &cfg) != nil || !cfg.Auto {
		return false, nil
	}
	delete(obj, "publisher")
	if err := writeConfigObject(path, obj); err != nil {
		return false, err
	}
	return true, nil
}

func writeConfigObject(path string, obj map[string]json.RawMessage) error {
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fleet-json-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func StoreAutoPublisher(path, rulesDir, rulesetID, groupID, source string) bool {
	if rulesetID == "" || (source != "" && source != "user_rules") {
		return false
	}
	cfg, present, err := LoadConfig(path)
	if err != nil || (present && !cfg.Auto) {
		return false
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return false
	}
	return SaveConfig(path, Config{
		RulesetID: rulesetID,
		Sources:   []string{rulesDir},
		Enabled:   true,
		GroupID:   groupID,
		Auto:      true,
	}) == nil
}
