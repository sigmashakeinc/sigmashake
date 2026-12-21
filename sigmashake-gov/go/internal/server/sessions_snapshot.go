package server

import (
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	sessionsSnapshotFreshFor = 2 * time.Second

	sessionsSnapshotMaxStale = 10 * time.Second

	sessionsSnapshotLoadTimeout = 60 * time.Second
)

type snapshotFlight[T any] struct {
	done chan struct{}
	load func(context.Context) (T, error)
	gen  uint64
	val  T
	err  error
}

type snapshotSlot[T any] struct {
	mu     sync.Mutex
	val    T
	at     time.Time
	have   bool
	flight *snapshotFlight[T]
	next   *snapshotFlight[T]
	gen    uint64
	now    func() time.Time
	loads  atomic.Int64
}

func (s *snapshotSlot[T]) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *snapshotSlot[T]) setClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func (s *snapshotSlot[T]) startLocked(load func(context.Context) (T, error)) *snapshotFlight[T] {
	if s.flight == nil {
		f := &snapshotFlight[T]{done: make(chan struct{}), load: load, gen: s.gen}
		s.flight = f
		go s.run(f)
		return f
	}
	if s.flight.gen == s.gen {
		return s.flight
	}
	if s.next == nil {
		s.next = &snapshotFlight[T]{done: make(chan struct{}), load: load}
	}
	return s.next
}

func (s *snapshotSlot[T]) run(f *snapshotFlight[T]) {
	load := f.load
	s.loads.Add(1)
	ctx, cancel := context.WithTimeout(context.Background(), sessionsSnapshotLoadTimeout)
	defer cancel()

	var val T
	var err error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				err = fmt.Errorf("snapshot load panic: %v", rec)
			}
		}()
		val, err = load(ctx)
	}()

	s.mu.Lock()
	if err == nil && f.gen == s.gen {
		s.val, s.at, s.have = val, s.clock(), true
	}
	s.flight = nil
	if n := s.next; n != nil {
		s.next = nil
		n.gen = s.gen
		s.flight = n
		go s.run(n)
	}
	f.val, f.err = val, err
	s.mu.Unlock()
	close(f.done)
}

func (s *snapshotSlot[T]) invalidate() {
	var zero T
	s.mu.Lock()
	s.gen++
	s.have = false
	s.at = time.Time{}
	s.val = zero
	s.mu.Unlock()
}

func (s *snapshotSlot[T]) get(ctx context.Context, load func(context.Context) (T, error)) (T, error) {
	s.mu.Lock()
	if s.have {
		age := s.clock().Sub(s.at)
		if age < sessionsSnapshotFreshFor {
			v := s.val
			s.mu.Unlock()
			return v, nil
		}
		if age < sessionsSnapshotMaxStale {
			s.startLocked(load)
			v := s.val
			s.mu.Unlock()
			return v, nil
		}
	}
	f := s.startLocked(load)
	s.mu.Unlock()

	var zero T
	select {
	case <-f.done:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	if f.err != nil {
		return zero, f.err
	}
	return f.val, nil
}

type dbSnapshots struct {
	sessions snapshotSlot[*sessionsSnapshotData]
	projects snapshotSlot[map[string]projectsJSONSessionInfo]
}

func (d *dbSnapshots) invalidate() {
	d.sessions.invalidate()
	d.projects.invalidate()
}

var dbSnapshotsMap sync.Map

func snapshotsFor(sqlDB *sql.DB) *dbSnapshots {
	key := weak.Make(sqlDB)
	if v, ok := dbSnapshotsMap.Load(key); ok {
		return v.(*dbSnapshots)
	}
	v, loaded := dbSnapshotsMap.LoadOrStore(key, &dbSnapshots{})
	if !loaded {
		runtime.AddCleanup(sqlDB, func(k weak.Pointer[sql.DB]) { dbSnapshotsMap.Delete(k) }, key)
	}
	return v.(*dbSnapshots)
}

type sessionsSnapshotEntry struct {
	client     string
	sessionID  sql.NullString
	started    int64
	ended      int64
	evals      int64
	allowed    int64
	blocked    int64
	asked      int64
	forced     int64
	topTool    string
	hasTopTool bool
	topRule    string
	hasTopRule bool
	closed     bool
}

type sessionsSnapshotData struct {
	entries []sessionsSnapshotEntry
	byEnded []int
}

type sessionGroupKey struct {
	client   string
	sidValid bool
	sid      string
}

type sessionGroupAcc struct {
	started   int64
	ended     int64
	evals     int64
	allowed   int64
	blocked   int64
	asked     int64
	forced    int64
	closed    bool
	toolHits  map[string]int64
	ruleHits  map[string]int64
	sawRowTS  bool
	sessionID sql.NullString
}

const sessionsSnapshotQuery = `
	SELECT client, session_id, tool, decision, rule_id,
	       COUNT(*), MIN(timestamp), MAX(timestamp)
	FROM audit_log
	WHERE client IS NOT NULL AND client != ''
	GROUP BY client, session_id, tool, decision, rule_id`

func sessionsSnapshotLoad(ctx context.Context, sqlDB *sql.DB) (*sessionsSnapshotData, error) {
	rows, err := sqlDB.QueryContext(ctx, sessionsSnapshotQuery)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	groups, err := scanSessionGroups(rows)
	if err != nil {
		return nil, err
	}
	keys := sortedSessionGroupKeys(groups)
	entries := buildSessionEntries(keys, groups)
	return &sessionsSnapshotData{entries: entries, byEnded: byEndedIndex(entries)}, nil
}

func (g *sessionGroupAcc) addTimes(minTS, maxTS int64) {
	if !g.sawRowTS || minTS < g.started {
		g.started = minTS
	}
	if !g.sawRowTS || maxTS > g.ended {
		g.ended = maxTS
	}
	g.sawRowTS = true
}

func (g *sessionGroupAcc) addDecision(decision string, cnt int64) {
	switch decision {
	case "allow":
		g.allowed += cnt
	case "block":
		g.blocked += cnt
	case "ask":
		g.asked += cnt
	case "force":
		g.forced += cnt
	}
}

func (g *sessionGroupAcc) add(tool, decision string, ruleID sql.NullString, cnt, minTS, maxTS int64) {
	g.addTimes(minTS, maxTS)
	if tool == "__session" {
		if decision == "close" {
			g.closed = true
		}
		return
	}
	g.evals += cnt
	g.addDecision(decision, cnt)
	g.toolHits[tool] += cnt
	if ruleID.Valid && ruleID.String != "" && !wire.IsBuiltinBlockID(ruleID.String) {
		g.ruleHits[ruleID.String] += cnt
	}
}

func scanSessionGroups(rows *sql.Rows) (map[sessionGroupKey]*sessionGroupAcc, error) {
	groups := map[sessionGroupKey]*sessionGroupAcc{}
	for rows.Next() {
		var client, tool, decision string
		var sid, ruleID sql.NullString
		var cnt, minTS, maxTS int64
		if err := rows.Scan(&client, &sid, &tool, &decision, &ruleID, &cnt, &minTS, &maxTS); err != nil {
			continue
		}
		key := sessionGroupKey{client: client, sidValid: sid.Valid, sid: sid.String}
		g := groups[key]
		if g == nil {
			g = &sessionGroupAcc{
				toolHits:  map[string]int64{},
				ruleHits:  map[string]int64{},
				sessionID: sid,
			}
			groups[key] = g
		}
		g.add(tool, decision, ruleID, cnt, minTS, maxTS)
	}
	return groups, rows.Err()
}

func sortedSessionGroupKeys(groups map[sessionGroupKey]*sessionGroupAcc) []sessionGroupKey {
	keys := make([]sessionGroupKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.client != b.client {
			return a.client < b.client
		}
		if a.sidValid != b.sidValid {
			return !a.sidValid
		}
		return a.sid < b.sid
	})
	return keys
}

func buildSessionEntries(keys []sessionGroupKey, groups map[sessionGroupKey]*sessionGroupAcc) []sessionsSnapshotEntry {
	mergedKey := func(k sessionGroupKey) string { return k.client + "::" + k.sid }
	bestTool := map[string]int64{}
	bestRule := map[string]int64{}
	topTool := map[string]string{}
	topRule := map[string]string{}
	closed := map[string]struct{}{}
	for _, k := range keys {
		g := groups[k]
		mk := mergedKey(k)
		if g.closed {
			closed[mk] = struct{}{}
		}
		pickTop(g.toolHits, mk, bestTool, topTool)
		pickTop(g.ruleHits, mk, bestRule, topRule)
	}

	entries := make([]sessionsSnapshotEntry, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		mk := mergedKey(k)
		e := sessionsSnapshotEntry{
			client:    k.client,
			sessionID: g.sessionID,
			started:   g.started,
			ended:     g.ended,
			evals:     g.evals,
			allowed:   g.allowed,
			blocked:   g.blocked,
			asked:     g.asked,
			forced:    g.forced,
		}
		_, e.closed = closed[mk]
		e.topTool, e.hasTopTool = topTool[mk]
		e.topRule, e.hasTopRule = topRule[mk]
		entries = append(entries, e)
	}
	return entries
}

func byEndedIndex(entries []sessionsSnapshotEntry) []int {
	idx := make([]int, len(entries))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return entries[idx[i]].ended > entries[idx[j]].ended })
	return idx
}

func pickTop(hits map[string]int64, mk string, best map[string]int64, top map[string]string) {
	if len(hits) == 0 {
		return
	}
	names := make([]string, 0, len(hits))
	for n := range hits {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		h := hits[n]
		if prev, ok := best[mk]; !ok || h > prev {
			best[mk] = h
			top[mk] = n
		}
	}
}

func getSessionsSnapshot(ctx context.Context, sqlDB, readDB *sql.DB) (*sessionsSnapshotData, error) {
	return snapshotsFor(sqlDB).sessions.get(ctx, func(lctx context.Context) (*sessionsSnapshotData, error) {
		return sessionsSnapshotLoad(lctx, readDB)
	})
}

func getSessionProjectsSnapshot(ctx context.Context, sqlDB, readDB *sql.DB) map[string]projectsJSONSessionInfo {
	m, err := snapshotsFor(sqlDB).projects.get(ctx, func(lctx context.Context) (map[string]projectsJSONSessionInfo, error) {
		return projectsJSONLoadSessionProjectsCtx(lctx, readDB)
	})
	if err != nil || m == nil {
		return map[string]projectsJSONSessionInfo{}
	}
	return m
}
