package daemon

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	psRSSMinInterval = 5 * time.Second
	psRSSTimeout     = 2 * time.Second
)

type psRSSSampler struct {
	mu       sync.Mutex
	run      func(pid int) ([]byte, error)
	now      func() time.Time
	at       time.Time
	bytes    int64
	ok       bool
	inflight atomic.Bool
}

var defaultPSRSS = &psRSSSampler{run: runPSRSS, now: time.Now}

func (s *psRSSSampler) sample() (int64, bool) {
	s.mu.Lock()
	b, ok := s.bytes, s.ok
	stale := s.stale()
	s.mu.Unlock()
	if stale && s.inflight.CompareAndSwap(false, true) {
		go s.refresh()
	}
	return b, ok
}

func (s *psRSSSampler) stale() bool {
	return s.at.IsZero() || s.now().Sub(s.at) >= psRSSMinInterval
}

func (s *psRSSSampler) refresh() {
	defer s.inflight.Store(false)
	s.mu.Lock()
	if !s.stale() {
		s.mu.Unlock()
		return
	}
	s.at = s.now()
	s.mu.Unlock()
	b, ok := parsePSRSS(s.run(os.Getpid()))
	s.mu.Lock()
	s.bytes, s.ok = b, ok
	s.mu.Unlock()
}

func runPSRSS(pid int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), psRSSTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", "-o", "rss=", "-p", strconv.Itoa(pid))
	winhide.Hide(cmd)
	return cmd.Output()
}

func parsePSRSS(out []byte, err error) (int64, bool) {
	if err != nil {
		return 0, false
	}
	kib, perr := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if perr != nil || kib <= 0 {
		return 0, false
	}
	return kib * 1024, true
}
