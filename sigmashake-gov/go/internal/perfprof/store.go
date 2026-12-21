package perfprof

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	KeepCaptures = 10
	MinFreeBytes = 512 << 20
)

var ErrDiskLow = errors.New("perfprof: not enough free disk space for a capture")

var idPattern = regexp.MustCompile(`^p-\d{8}T\d{6}-[0-9a-f]{6}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }

type Store struct {
	Dir       func() string
	FreeBytes func(dir string) (uint64, error)
	MinFree   uint64
	Keep      int
}

func (s *Store) keep() int {
	if s.Keep > 0 {
		return s.Keep
	}
	return KeepCaptures
}

func (s *Store) minFree() uint64 {
	if s.MinFree > 0 {
		return s.MinFree
	}
	return MinFreeBytes
}

func (s *Store) ensureDir() (string, error) {
	dir := s.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("perfprof: make profiles dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("perfprof: protect profiles dir: %w", err)
	}
	return dir, nil
}

func (s *Store) Preflight() error {
	dir, err := s.ensureDir()
	if err != nil {
		return err
	}
	free, err := s.FreeBytes(dir)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDiskLow, err)
	}
	if free < s.minFree() {
		return fmt.Errorf("%w: %d MiB free, %d MiB needed", ErrDiskLow, free>>20, s.minFree()>>20)
	}
	return nil
}

func (s *Store) TracePath(id string) string {
	return filepath.Join(s.Dir(), id+".trace.json")
}

func (s *Store) summaryPath(id string) string {
	return filepath.Join(s.Dir(), id+".summary.json")
}

func (s *Store) Has(id string) bool {
	if !ValidID(id) {
		return false
	}
	_, err := os.Stat(s.summaryPath(id))
	return err == nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (s *Store) Save(id string, trace, summary []byte) error {
	if !ValidID(id) {
		return fmt.Errorf("perfprof: bad capture id %q", id)
	}
	if _, err := s.ensureDir(); err != nil {
		return err
	}
	if err := writeFileAtomic(s.TracePath(id), trace); err != nil {
		return fmt.Errorf("perfprof: write trace: %w", err)
	}
	if err := writeFileAtomic(s.summaryPath(id), summary); err != nil {
		_ = os.Remove(s.TracePath(id))
		return fmt.Errorf("perfprof: write summary: %w", err)
	}
	s.prune()
	return nil
}

func (s *Store) ids() []string {
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".summary.json"):
			seen[strings.TrimSuffix(name, ".summary.json")] = true
		case strings.HasSuffix(name, ".trace.json"):
			seen[strings.TrimSuffix(name, ".trace.json")] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		if ValidID(id) {
			out = append(out, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

func (s *Store) prune() {
	ids := s.ids()
	for i, id := range ids {
		if i < s.keep() {
			continue
		}
		_ = os.Remove(s.TracePath(id))
		_ = os.Remove(s.summaryPath(id))
	}
	if entries, err := os.ReadDir(s.Dir()); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".tmp-") {
				_ = os.Remove(filepath.Join(s.Dir(), e.Name()))
			}
		}
	}
}

func (s *Store) List(max int) []Summary {
	out := []Summary{}
	for _, id := range s.ids() {
		if len(out) >= max {
			break
		}
		raw, err := os.ReadFile(s.summaryPath(id))
		if err != nil {
			continue
		}
		var sum Summary
		if json.Unmarshal(raw, &sum) != nil || sum.ID != id {
			continue
		}
		out = append(out, sum)
	}
	return out
}
