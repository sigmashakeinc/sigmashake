package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type tokenSource string

const (
	tokenSourceFile      tokenSource = "file"
	tokenSourceStore     tokenSource = "store"
	tokenSourceEnv       tokenSource = "env"
	tokenSourceEphemeral tokenSource = "ephemeral"
)

type tokenMatch int

const (
	tokenMatchNone tokenMatch = iota
	tokenMatchCur
	tokenMatchPrev
)

type tokenState struct {
	cur       string
	prev      string
	prevUntil time.Time
	createdAt time.Time
	gen       uint64
	source    tokenSource
}

func (s *tokenState) Match(candidate string, now time.Time) tokenMatch {
	if s == nil {
		return tokenMatchNone
	}
	curOK := constantTimeEquals(candidate, s.cur)
	prevOK := constantTimeEquals(candidate, s.prev) && now.Before(s.prevUntil)
	switch {
	case curOK:
		return tokenMatchCur
	case prevOK:
		return tokenMatchPrev
	default:
		return tokenMatchNone
	}
}

type pluginKeySet struct {
	Cur       browserPluginAuthKey
	Prev      browserPluginAuthKey
	PrevUntil time.Time
}

const envPluginAuthOffKey = "SSG_PLUGIN_AUTHOFF_KEY"

var authOffPluginKey = struct {
	mu        sync.Mutex
	done      bool
	key       browserPluginAuthKey
	handoff   browserPluginAuthKey
	handoffOK bool
}{}

func init() {
	takeAuthOffPluginKeyHandoff()
}

func takeAuthOffPluginKeyHandoff() {
	k, ok := takeAuthOffPluginKeyEnv()
	authOffPluginKey.mu.Lock()
	authOffPluginKey.handoff, authOffPluginKey.handoffOK = k, ok
	authOffPluginKey.mu.Unlock()
}

func authOffPluginKeyValue() browserPluginAuthKey {
	authOffPluginKey.mu.Lock()
	defer authOffPluginKey.mu.Unlock()
	if authOffPluginKey.done {
		return authOffPluginKey.key
	}
	authOffPluginKey.done = true
	if authOffPluginKey.handoffOK {
		authOffPluginKey.key = authOffPluginKey.handoff
		return authOffPluginKey.key
	}
	var k browserPluginAuthKey
	if _, err := rand.Read(k[:]); err != nil {
		return authOffPluginKey.key
	}
	authOffPluginKey.key = k
	return k
}

func takeAuthOffPluginKeyEnv() (browserPluginAuthKey, bool) {
	v := os.Getenv(envPluginAuthOffKey)
	_ = os.Unsetenv(envPluginAuthOffKey)
	var k browserPluginAuthKey
	b, err := hex.DecodeString(v)
	if err != nil || len(b) != len(k) {
		return k, false
	}
	copy(k[:], b)
	if k == (browserPluginAuthKey{}) {
		return k, false
	}
	return k, true
}

func primeAuthOffPluginKey(gateOff bool) {
	if gateOff {
		_ = authOffPluginKeyValue()
		return
	}
	_ = os.Unsetenv(envPluginAuthOffKey)
	authOffPluginKey.mu.Lock()
	authOffPluginKey.handoff, authOffPluginKey.handoffOK = browserPluginAuthKey{}, false
	authOffPluginKey.mu.Unlock()
}

func authOffPluginKeyForExec() string {
	authOffPluginKey.mu.Lock()
	defer authOffPluginKey.mu.Unlock()
	if !authOffPluginKey.done || authOffPluginKey.key == (browserPluginAuthKey{}) {
		return ""
	}
	return hex.EncodeToString(authOffPluginKey.key[:])
}

func (s *tokenState) PluginKeys() pluginKeySet {
	if s == nil {
		return pluginKeySet{}
	}
	if s.cur == "" {
		return pluginKeySet{Cur: authOffPluginKeyValue()}
	}
	ks := pluginKeySet{Cur: deriveBrowserPluginAuthKey(s.cur)}
	if s.prev != "" {
		ks.Prev = deriveBrowserPluginAuthKey(s.prev)
		ks.PrevUntil = s.prevUntil
	}
	return ks
}

type ChangeEvent struct {
	State         *tokenState
	RevokePrev    bool
	SessionsEpoch uint64
}

type tokenHolder struct {
	state atomic.Pointer[tokenState]
	epoch atomic.Uint64
	now   func() time.Time

	mu     sync.Mutex
	nextID int
	subs   []tokenSub
}

type tokenSub struct {
	id int
	fn func(ChangeEvent)
}

func newTokenHolder() *tokenHolder {
	return &tokenHolder{now: time.Now}
}

func (h *tokenHolder) Load() *tokenState {
	return h.state.Load()
}

func (h *tokenHolder) SessionsEpoch() uint64 {
	return h.epoch.Load()
}

func (h *tokenHolder) Match(candidate string, now time.Time) tokenMatch {
	return h.Load().Match(candidate, now)
}

func (h *tokenHolder) OnChange(fn func(ChangeEvent)) (unsubscribe func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	id := h.nextID
	h.subs = append(h.subs, tokenSub{id: id, fn: fn})
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, s := range h.subs {
			if s.id == id {
				h.subs = append(h.subs[:i:i], h.subs[i+1:]...)
				return
			}
		}
	}
}

func (h *tokenHolder) Swap(next tokenState, grace time.Duration) ChangeEvent {
	return h.swap(next, grace, 0, false)
}

func (h *tokenHolder) SwapEpoch(next tokenState, grace time.Duration, epoch uint64) ChangeEvent {
	return h.swap(next, grace, epoch, true)
}

func (h *tokenHolder) swap(next tokenState, grace time.Duration, epoch uint64, setEpoch bool) ChangeEvent {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	old := h.state.Load()
	var oldGen uint64
	if old != nil {
		oldGen = old.gen
	}

	revoke := grace <= 0
	next.prev, next.prevUntil = "", time.Time{}
	switch {
	case old != nil && old.cur == next.cur:
		next.prev, next.prevUntil = old.prev, old.prevUntil
		revoke = false
	case old != nil && old.cur != "" && grace > 0:
		next.prev, next.prevUntil = old.cur, now.Add(grace)
	}
	if next.gen <= oldGen {
		next.gen = oldGen + 1
	}
	if next.createdAt.IsZero() {
		next.createdAt = now
	}

	if setEpoch && epoch > h.epoch.Load() {
		h.epoch.Store(epoch)
	}
	h.state.Store(&next)

	ev := ChangeEvent{State: &next, RevokePrev: revoke, SessionsEpoch: h.epoch.Load()}
	for _, s := range h.subs {
		s.fn(ev)
	}
	return ev
}

type GenRecord struct {
	Gen           uint64    `json:"gen"`
	CreatedAt     time.Time `json:"created_at"`
	RevokePrev    bool      `json:"revoke_prev"`
	SessionsEpoch uint64    `json:"sessions_epoch"`
}

const genRecordFile = "dashboard.token.gen"

func GenRecordPath(home string) string {
	return filepath.Join(home, genRecordFile)
}

func ReadGenRecord(home string) (GenRecord, error) {
	b, err := os.ReadFile(GenRecordPath(home))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return GenRecord{}, nil
		}
		return GenRecord{}, err
	}
	var rec GenRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return GenRecord{}, err
	}
	return rec, nil
}

func WriteGenRecord(home string, rec GenRecord) error {
	rec.CreatedAt = rec.CreatedAt.UTC()
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	b = append(b, '\n')

	tmp, err := os.CreateTemp(home, genRecordFile+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, os.ErrInvalid) {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, GenRecordPath(home)); err != nil {
		cleanup()
		return err
	}
	return nil
}
