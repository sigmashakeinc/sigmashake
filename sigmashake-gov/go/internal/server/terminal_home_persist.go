package server

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	terminalHomePersistVersion = 2
	terminalHomePersistMaxSize = 4 << 20
	terminalHomePersistFile    = "terminal-home.json"
)

var terminalHomePersistEnabled = !testing.Testing()

var terminalHomeSrcNames = [terminalHomeSrcCount]string{
	terminalHomeSrcSessions: "sessions",
	terminalHomeSrcTokens:   "tokens",
	terminalHomeSrcLands:    "lands",
}

type terminalHomePersistSource struct {
	At    time.Time              `json:"at"`
	Day   string                 `json:"day"`
	Since string                 `json:"since,omitempty"`
	ByDay map[string]int64       `json:"byDay"`
	Mark  *terminalHomeTokenMark `json:"mark,omitempty"`
}

type terminalHomePersisted struct {
	Version    int                                  `json:"version"`
	AuditDB    string                               `json:"auditDb"`
	TokensPath string                               `json:"tokensPath"`
	ScionDir   string                               `json:"scionDir"`
	Loc        string                               `json:"loc"`
	SavedAt    time.Time                            `json:"savedAt"`
	Sources    map[string]terminalHomePersistSource `json:"sources"`
}

var (
	terminalHomePersistMu   sync.Mutex
	terminalHomePersistBusy atomic.Int32
	terminalHomePersistLast = map[string]time.Time{}
)

func terminalHomePersistPath() string {
	if !terminalHomePersistEnabled {
		return ""
	}
	return config.Path("cache", terminalHomePersistFile)
}

func terminalHomePersistSnapshot(key terminalHomeCacheKey, locSig string, now time.Time) (terminalHomePersisted, bool) {
	c := &terminalHomeCache
	p := terminalHomePersisted{
		Version: terminalHomePersistVersion, AuditDB: key.db.FilePath(), TokensPath: key.tokensPath,
		ScionDir: key.scionDir, Loc: locSig, SavedAt: now, Sources: map[string]terminalHomePersistSource{},
	}
	if p.AuditDB == "" || !c.key.sameSources(key) {
		return p, false
	}
	for i := range c.src {
		s := c.src[i]
		if !s.set || s.val.state != terminalHomeOK {
			continue
		}
		p.Sources[terminalHomeSrcNames[i]] = terminalHomePersistSource{
			At: s.at, Day: s.day, Since: s.val.since, ByDay: s.val.byDay, Mark: s.val.mark,
		}
	}
	return p, len(p.Sources) > 0
}

func terminalHomeWritePersisted(path string, p terminalHomePersisted) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	terminalHomePersistMu.Lock()
	defer terminalHomePersistMu.Unlock()
	return terminalHomeWriteLocked(path, data)
}

func terminalHomeWritePersistedOrdered(path string, p terminalHomePersisted) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	terminalHomePersistMu.Lock()
	defer terminalHomePersistMu.Unlock()
	if last, ok := terminalHomePersistLast[path]; ok && p.SavedAt.Before(last) {
		return nil
	}
	if err := terminalHomeWriteLocked(path, data); err != nil {
		return err
	}
	terminalHomePersistLast[path] = p.SavedAt
	return nil
}

func terminalHomeRemoveLeftoverTemps(path string) {
	terminalHomePersistMu.Lock()
	defer terminalHomePersistMu.Unlock()
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".terminal-home-*.tmp"))
	if err != nil {
		return
	}
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

func terminalHomeWriteLocked(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".terminal-home-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
	}
	return werr
}

func terminalHomeReadPersisted(path string) (terminalHomePersisted, bool) {
	var p terminalHomePersisted
	f, err := os.Open(path)
	if err != nil {
		return p, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, terminalHomePersistMaxSize+1))
	if err != nil || len(data) > terminalHomePersistMaxSize {
		return p, false
	}
	if json.Unmarshal(data, &p) != nil {
		return terminalHomePersisted{}, false
	}
	return p, true
}

func (p terminalHomePersisted) matches(key terminalHomeCacheKey, locSig string) bool {
	audit := key.db.FilePath()
	return p.Version == terminalHomePersistVersion && audit != "" && p.AuditDB == audit && p.TokensPath == key.tokensPath &&
		p.ScionDir == key.scionDir && p.Loc == locSig
}

func (p terminalHomePersistSource) usable(i int) bool {
	if p.At.IsZero() || p.Day == "" || p.ByDay == nil {
		return false
	}
	return i != terminalHomeSrcTokens || p.Mark != nil
}

func (r *Router) terminalHomeLoadPersisted(now time.Time) bool {
	path := terminalHomePersistPath()
	if path == "" {
		return false
	}
	terminalHomeRemoveLeftoverTemps(path)
	p, ok := terminalHomeReadPersisted(path)
	key := r.terminalHomeKey(now)
	locSig := terminalHomeLocSig(now.Location(), now)
	if !ok || !p.matches(key, locSig) {
		return false
	}
	loaded, tokens := terminalHomeApplyPersisted(p, key)
	if tokens.Mark != nil {
		terminalHomeTokensRestore(key.tokensPath, locSig, *tokens.Mark, tokens.ByDay)
	}
	return loaded
}

func terminalHomeApplyPersisted(p terminalHomePersisted, key terminalHomeCacheKey) (bool, terminalHomePersistSource) {
	c := &terminalHomeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.src {
		if c.src[i].set {
			return false, terminalHomePersistSource{}
		}
	}
	loaded := false
	var tokens terminalHomePersistSource
	for i, name := range terminalHomeSrcNames {
		s, found := p.Sources[name]
		if !found || !s.usable(i) {
			continue
		}
		c.key = key
		c.src[i] = terminalHomeSourceCache{
			set: true, at: s.At, day: s.Day,
			val: terminalHomeSourceVal{state: terminalHomeOK, byDay: s.ByDay, since: s.Since, mark: s.Mark},
		}
		if i == terminalHomeSrcTokens {
			tokens = s
		}
		loaded = true
	}
	return loaded, tokens
}
