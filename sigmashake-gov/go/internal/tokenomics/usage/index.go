package usage

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	schemaVersion = 1
	retainDays    = 90
	indexFileName = "usage-index.json"
)

var maxSeen = 4_000_000

var errStaleIndex = errors.New("usage index is stale")

type Sum struct {
	Requests     int64   `json:"requests"`
	Input        int64   `json:"inputTokens"`
	Output       int64   `json:"outputTokens"`
	CacheRead    int64   `json:"cacheReadTokens"`
	CacheWrite5m int64   `json:"cacheWrite5mTokens"`
	CacheWrite1h int64   `json:"cacheWrite1hTokens"`
	Total        int64   `json:"totalTokens"`
	CostUSD      float64 `json:"costUSD"`
	Unpriced     int64   `json:"unpricedTokens"`
}

func (s *Sum) merge(o Sum) {
	s.Requests += o.Requests
	s.Input += o.Input
	s.Output += o.Output
	s.CacheRead += o.CacheRead
	s.CacheWrite5m += o.CacheWrite5m
	s.CacheWrite1h += o.CacheWrite1h
	s.Total += o.Total
	s.CostUSD += o.CostUSD
	s.Unpriced += o.Unpriced
}

type Rollup struct {
	Day     string `json:"day"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Project string `json:"project"`
	Role    string `json:"role"`
	Sum
}

type rollupKey struct{ day, harness, model, project, role string }

type Session struct {
	ID          string   `json:"id"`
	Harness     string   `json:"harness"`
	Project     string   `json:"project"`
	FirstAt     int64    `json:"firstAt"`
	LastAt      int64    `json:"lastAt"`
	Models      []string `json:"models"`
	PeakContext int64    `json:"peakContext"`
	Sum
}

type Cursor struct {
	Path    string      `json:"path"`
	Size    int64       `json:"size"`
	MTimeNS int64       `json:"mtimeNs"`
	Offset  int64       `json:"offset"`
	Codex   *codexState `json:"codex,omitempty"`
}

type Index struct {
	mu          sync.RWMutex
	completedAt int64
	parseErrors int64
	files       map[string]*Cursor
	rollups     map[rollupKey]*Rollup
	sessions    map[string]*Session
	seen        map[uint64]uint16
}

func newIndex() *Index {
	return &Index{
		files:    map[string]*Cursor{},
		rollups:  map[rollupKey]*Rollup{},
		sessions: map[string]*Session{},
		seen:     map[uint64]uint16{},
	}
}

func (ix *Index) addParseError() {
	ix.mu.Lock()
	ix.parseErrors++
	ix.mu.Unlock()
}

func (ix *Index) stats() (parseErrors, completedAt int64) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.parseErrors, ix.completedAt
}

func (ix *Index) add(ev event, cutoff time.Time) bool {
	if ev.at.Before(cutoff) {
		return false
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ev.key != "" {
		h := hashKey(ev.key)
		if _, dup := ix.seen[h]; dup {
			return false
		}
		ix.seen[h] = uint16(ev.at.Unix() / 86400)
	}
	model := normalizeModel(ev.model)
	cost, priced := costFor(model, ev.tok)
	s := Sum{
		Requests:     1,
		Input:        ev.tok.Input,
		Output:       ev.tok.Output,
		CacheRead:    ev.tok.CacheRead,
		CacheWrite5m: ev.tok.CacheWrite5m,
		CacheWrite1h: ev.tok.CacheWrite1h,
		Total:        ev.tok.Total(),
		CostUSD:      cost,
	}
	if !priced {
		s.Unpriced = s.Total
	}
	rk := rollupKey{ev.at.UTC().Format("2006-01-02"), ev.harness, model, ev.project, ev.role}
	r := ix.rollups[rk]
	if r == nil {
		r = &Rollup{Day: rk.day, Harness: rk.harness, Model: rk.model, Project: rk.project, Role: rk.role}
		ix.rollups[rk] = r
	}
	r.merge(s)

	sk := ev.harness + "\x00" + ev.sessionID
	ss := ix.sessions[sk]
	at := ev.at.Unix()
	if ss == nil {
		ss = &Session{ID: ev.sessionID, Harness: ev.harness, Project: ev.project, FirstAt: at, LastAt: at}
		ix.sessions[sk] = ss
	}
	ss.FirstAt = min(ss.FirstAt, at)
	ss.LastAt = max(ss.LastAt, at)
	ss.PeakContext = max(ss.PeakContext, ev.tok.Context())
	ss.addModel(model)
	ss.merge(s)
	return true
}

func (s *Session) addModel(m string) {
	i := sort.SearchStrings(s.Models, m)
	if i < len(s.Models) && s.Models[i] == m {
		return
	}
	s.Models = append(s.Models, "")
	copy(s.Models[i+1:], s.Models[i:])
	s.Models[i] = m
}

func (ix *Index) shrunk(files []fileEntry) bool {
	for _, f := range files {
		if c := ix.files[f.path]; c != nil && f.size < c.Size {
			return true
		}
	}
	return false
}

func (ix *Index) pending(files []fileEntry) []fileEntry {
	var out []fileEntry
	for _, f := range files {
		if c := ix.files[f.path]; c == nil || f.size > c.Size {
			out = append(out, f)
		}
	}
	return out
}

func (ix *Index) prune(files []fileEntry, cutoff time.Time) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	live := make(map[string]bool, len(files))
	for _, f := range files {
		live[f.path] = true
	}
	for p := range ix.files {
		if !live[p] {
			delete(ix.files, p)
		}
	}
	cutDay := cutoff.UTC().Format("2006-01-02")
	for k := range ix.rollups {
		if k.day < cutDay {
			delete(ix.rollups, k)
		}
	}
	for k, s := range ix.sessions {
		if s.LastAt < cutoff.Unix() {
			delete(ix.sessions, k)
		}
	}
	cutNum := uint16(cutoff.Unix() / 86400)
	for h, d := range ix.seen {
		if d < cutNum {
			delete(ix.seen, h)
		}
	}
	ix.capSeen(cutNum)
}

func (ix *Index) capSeen(fromDay uint16) {
	for day := fromDay; len(ix.seen) > maxSeen; day++ {
		for h, d := range ix.seen {
			if d <= day {
				delete(ix.seen, h)
			}
		}
	}
}

type diskIndex struct {
	Schema      int        `json:"schema"`
	Pricing     string     `json:"pricing"`
	CompletedAt int64      `json:"completedAt"`
	ParseErrors int64      `json:"parseErrors"`
	Files       []*Cursor  `json:"files"`
	Rollups     []*Rollup  `json:"rollups"`
	Sessions    []*Session `json:"sessions"`
	Seen        []byte     `json:"seen"`
}

func (ix *Index) save(dir string) error {
	if dir == "" {
		return nil
	}
	ix.mu.RLock()
	d := diskIndex{
		Schema:      schemaVersion,
		Pricing:     pricingRevision,
		CompletedAt: ix.completedAt,
		ParseErrors: ix.parseErrors,
		Seen:        make([]byte, 0, len(ix.seen)*10),
	}
	for _, c := range ix.files {
		d.Files = append(d.Files, c)
	}
	for _, r := range ix.rollups {
		d.Rollups = append(d.Rollups, r)
	}
	for _, s := range ix.sessions {
		d.Sessions = append(d.Sessions, s)
	}
	for h, day := range ix.seen {
		d.Seen = binary.LittleEndian.AppendUint64(d.Seen, h)
		d.Seen = binary.LittleEndian.AppendUint16(d.Seen, day)
	}
	payload, err := json.Marshal(d)
	ix.mu.RUnlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, indexFileName), payload)
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func loadIndex(dir string) (*Index, error) {
	raw, err := os.ReadFile(filepath.Join(dir, indexFileName))
	if err != nil {
		return nil, err
	}
	var d diskIndex
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("read usage index: %w", err)
	}
	if d.Schema != schemaVersion || d.Pricing != pricingRevision {
		return nil, errStaleIndex
	}
	if len(d.Seen)%10 != 0 {
		return nil, fmt.Errorf("read usage index: bad dedupe set length %d", len(d.Seen))
	}
	ix := newIndex()
	ix.completedAt = d.CompletedAt
	ix.parseErrors = d.ParseErrors
	for _, c := range d.Files {
		ix.files[c.Path] = c
	}
	for _, r := range d.Rollups {
		ix.rollups[rollupKey{r.Day, r.Harness, r.Model, r.Project, r.Role}] = r
	}
	for _, s := range d.Sessions {
		ix.sessions[s.Harness+"\x00"+s.ID] = s
	}
	for i := 0; i < len(d.Seen); i += 10 {
		ix.seen[binary.LittleEndian.Uint64(d.Seen[i:])] = binary.LittleEndian.Uint16(d.Seen[i+8:])
	}
	return ix, nil
}
