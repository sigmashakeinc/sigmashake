package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	tokenCheckEvery  = 15 * time.Second
	tokenRotateGrace = 120 * time.Second
	tokenWarnEvery   = time.Hour
	tokenLockFile    = "dashboard.token.lock"
)

var tokenMaxAge = time.Duration(config.DashTokenMaxAgeMs) * time.Millisecond

type tokenRotator struct {
	holder *tokenHolder
	home   string

	readStore  func() (config.DashTokenRecord, error)
	writeStore func(config.DashTokenRecord) error
	lockPath   string
	tick       func() (<-chan time.Time, func())
	logf       func(format string, args ...any)

	mu       sync.Mutex
	seenGen  uint64
	lastWarn time.Time

	ctl   sync.Mutex
	stopC chan struct{}
	done  chan struct{}
	unsub func()
}

func newTokenRotator(h *tokenHolder, home string) *tokenRotator {
	t := &tokenRotator{
		holder:     h,
		home:       home,
		readStore:  config.ReadDashboardToken,
		writeStore: config.WriteDashboardToken,
		lockPath:   filepath.Join(home, tokenLockFile),
		tick: func() (<-chan time.Time, func()) {
			tk := time.NewTicker(tokenCheckEvery)
			return tk.C, tk.Stop
		},
		logf: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, format+"\n", args...)
		},
	}
	if rec, err := ReadGenRecord(home); err == nil {
		t.seenGen = rec.Gen
	}
	return t
}

func rotatable(st *tokenState) bool {
	return st != nil && st.cur != "" && (st.source == tokenSourceFile || st.source == tokenSourceStore)
}

func (t *tokenRotator) start() {
	if t == nil || !rotatable(t.holder.Load()) {
		return
	}
	t.ctl.Lock()
	defer t.ctl.Unlock()
	if t.stopC != nil {
		return
	}
	ch, release := t.tick()
	t.stopC, t.done = make(chan struct{}), make(chan struct{})
	t.unsub = t.holder.OnChange(func(ev ChangeEvent) { wsrunSetKnownToken(ev.State.cur) })
	go t.loop(ch, release, t.stopC, t.done)
}

func (t *tokenRotator) loop(ch <-chan time.Time, release func(), stopC <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	defer release()
	for {
		select {
		case <-stopC:
			return
		case <-ch:
			t.check()
		}
	}
}

func (t *tokenRotator) stop() {
	if t == nil {
		return
	}
	t.ctl.Lock()
	stopC, done, unsub := t.stopC, t.done, t.unsub
	t.stopC, t.done, t.unsub = nil, nil, nil
	t.ctl.Unlock()
	if stopC == nil {
		return
	}
	close(stopC)
	<-done
	unsub()
}

func (t *tokenRotator) warn(now time.Time, format string, args ...any) {
	if !t.lastWarn.IsZero() && now.Sub(t.lastWarn) < tokenWarnEvery {
		return
	}
	t.lastWarn = now
	t.logf(format, args...)
}

func (t *tokenRotator) check() {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.holder.Load()
	if !rotatable(st) {
		return
	}
	if rec, err := ReadGenRecord(t.home); err == nil && rec.Gen > t.seenGen {
		t.adopt(st, rec)
		st = t.holder.Load()
	}
	if t.holder.now().Before(st.createdAt.Add(tokenMaxAge)) {
		return
	}
	t.rotate()
}

func (t *tokenRotator) adopt(st *tokenState, rec GenRecord) {
	tok, err := t.readStore()
	if err != nil {
		t.warn(t.holder.now(), "ssg: the owner token store could not be read for a rotation (%v); keeping the current token", err)
		return
	}
	t.seenGen = rec.Gen
	if tok.Token == "" || tok.Token == st.cur {
		return
	}
	t.swapTo(st, tok, rec)
}

func (t *tokenRotator) swapTo(st *tokenState, tok config.DashTokenRecord, rec GenRecord) {
	next := tokenState{cur: tok.Token, source: st.source}
	if tok.CreatedAt > 0 {
		next.createdAt = time.UnixMilli(tok.CreatedAt)
	}
	grace := tokenRotateGrace
	if rec.RevokePrev {
		grace = 0
	}
	t.holder.SwapEpoch(next, grace, rec.SessionsEpoch)
}

func (t *tokenRotator) rotate() {
	err := config.WithPathLock(t.lockPath, t.rotateLocked)
	if err != nil {
		t.warn(t.holder.now(), "ssg: the owner token could not be rotated (%v); keeping the current token and trying again", err)
	}
}

func (t *tokenRotator) rotateLocked() error {
	st := t.holder.Load()
	now := t.holder.now()

	if rec, err := ReadGenRecord(t.home); err == nil && rec.Gen > t.seenGen {
		t.adopt(st, rec)
		if st = t.holder.Load(); now.Before(st.createdAt.Add(tokenMaxAge)) {
			return nil
		}
	}

	cur, err := t.readStore()
	switch {
	case err == nil:
		if cur.Token != "" && cur.Token != st.cur && cur.CreatedAt > st.createdAt.UnixMilli() &&
			now.Sub(time.UnixMilli(cur.CreatedAt)) < tokenMaxAge {
			t.swapTo(st, cur, GenRecord{SessionsEpoch: t.holder.SessionsEpoch()})
			return nil
		}
	case errors.Is(err, config.ErrNoDashboardToken):
		cur = config.DashTokenRecord{}
	default:
		return err
	}

	rec := config.NewDashTokenRecord(now, cur.Instance)
	if err := t.writeStore(rec); err != nil {
		return err
	}
	gen := t.seenGen + 1
	gr := GenRecord{Gen: gen, CreatedAt: now, SessionsEpoch: t.holder.SessionsEpoch()}
	if err := WriteGenRecord(t.home, gr); err != nil {
		t.warn(now, "ssg: the owner token generation record could not be written (%v)", err)
	}
	t.seenGen = gen
	t.holder.Swap(tokenState{cur: rec.Token, source: st.source, createdAt: now}, tokenRotateGrace)
	return nil
}

var errTokenFixed = errors.New("the owner token of this serve is fixed")

func (t *tokenRotator) rotateNow() error {
	if t == nil {
		return errTokenFixed
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !rotatable(t.holder.Load()) {
		return errTokenFixed
	}
	return config.WithPathLock(t.lockPath, t.rotateNowLocked)
}

func (t *tokenRotator) rotateNowLocked() error {
	st := t.holder.Load()
	now := t.holder.now()

	instance := ""
	switch cur, err := t.readStore(); {
	case err == nil:
		instance = cur.Instance
	case errors.Is(err, config.ErrNoDashboardToken):
	default:
		return err
	}
	rec := config.NewDashTokenRecord(now, instance)
	if err := t.writeStore(rec); err != nil {
		return err
	}

	gen, epoch := t.seenGen, t.holder.SessionsEpoch()
	if disk, err := ReadGenRecord(t.home); err == nil {
		gen, epoch = max(gen, disk.Gen), max(epoch, disk.SessionsEpoch)
	}
	gen, epoch = gen+1, epoch+1
	gr := GenRecord{Gen: gen, CreatedAt: now, RevokePrev: true, SessionsEpoch: epoch}
	if err := WriteGenRecord(t.home, gr); err != nil {
		t.warn(now, "ssg: the owner token generation record could not be written (%v)", err)
	}
	t.seenGen = gen
	t.holder.SwapEpoch(tokenState{cur: rec.Token, source: st.source, createdAt: now}, 0, epoch)
	return nil
}

func detectTokenOrigin(supplied, fromEnv bool, token string) (tokenSource, time.Time) {
	if supplied || fromEnv || token == "" {
		return tokenSourceEnv, time.Time{}
	}
	rec, err := config.ReadDashboardToken()
	if err != nil || rec.Token != token {
		return tokenSourceEphemeral, time.Time{}
	}
	if rec.CreatedAt <= 0 {
		return tokenSourceFile, time.Time{}
	}
	return tokenSourceFile, time.UnixMilli(rec.CreatedAt)
}

func (r *Router) seedOwnerOrigin(src tokenSource, createdAt time.Time) {
	st := r.ownerState()
	if st == nil || st.cur == "" {
		return
	}
	r.tokens.Swap(tokenState{cur: st.cur, source: src, createdAt: createdAt}, 0)
}
