package terminal

import (
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	launchSweepMinAge             = time.Hour
	launchSweepMaxRemovalsDefault = 5000
	launchSweepInterval           = 6 * time.Hour
)

var (
	launchGuardFileRe = lazyRe(`^ssg-guard-[^/\\]+\.(sh|ps1)$`)
	launchZdotdirRe   = lazyRe(`^ssg-zdotdir-[^/\\]+-[0-9]+$`)
)

var launchSweepMaxRemovals = launchSweepMaxRemovalsDefault

var launchSweepOwned = ownedByCurrentUser

func sweepLaunchArtifacts(dir string, now time.Time, minAge time.Duration, inUse map[string]struct{}) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if removed >= launchSweepMaxRemovals {
			break
		}
		name := e.Name()
		path := filepath.Join(dir, name)
		if _, live := inUse[path]; live {
			continue
		}
		typ := e.Type()
		if !launchArtifactName(typ, name) {
			continue
		}
		if !launchArtifactStale(e, now, minAge) {
			continue
		}
		var rmErr error
		if typ.IsDir() {
			rmErr = os.RemoveAll(path)
		} else {
			rmErr = os.Remove(path)
		}
		if rmErr == nil {
			removed++
		}
	}
	return removed
}

func launchArtifactName(typ os.FileMode, name string) bool {
	switch {
	case typ.IsRegular() && launchGuardFileRe().MatchString(name):
		return true
	case typ.IsDir() && launchZdotdirRe().MatchString(name):
		return true
	}
	return false
}

func launchArtifactStale(e os.DirEntry, now time.Time, minAge time.Duration) bool {
	fi, err := e.Info()
	return err == nil && now.Sub(fi.ModTime()) >= minAge && launchSweepOwned(fi)
}

func (h *Hub) SweepStaleLaunchArtifacts() int {
	dir := filepath.Clean(os.TempDir())
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	inUse := make(map[string]struct{}, 4*len(h.sessions)+2)
	guardFiles := func(id string) {
		inUse[filepath.Join(dir, "ssg-guard-"+id+".sh")] = struct{}{}
		inUse[filepath.Join(dir, "ssg-guard-"+id+".ps1")] = struct{}{}
	}
	for id, s := range h.sessions {
		sessions = append(sessions, s)
		guardFiles(id)
	}
	h.mu.RUnlock()
	guardFiles(SharedExecSessionID)

	for _, s := range sessions {
		s.mu.Lock()
		if s.rcPath != "" {
			inUse[filepath.Clean(s.rcPath)] = struct{}{}
		}
		if s.zdotDir != "" {
			inUse[filepath.Clean(s.zdotDir)] = struct{}{}
		}
		s.mu.Unlock()
	}
	return sweepLaunchArtifacts(dir, time.Now(), launchSweepMinAge, inUse)
}

func (h *Hub) startLaunchSweepLoop(interval time.Duration) (stop func()) {
	done := make(chan struct{})
	go func() {
		pass := func() {
			defer func() { _ = recover() }()
			if n := h.SweepStaleLaunchArtifacts(); n > 0 {
				log.Printf("[terminal/guard] swept %d stale launch file(s) from %s", n, os.TempDir())
			}
		}
		pass()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				pass()
			case <-done:
				return
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
