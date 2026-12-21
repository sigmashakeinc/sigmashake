package emergency

import (
	"sort"
	"sync"
	"time"
)

const (
	MaxHonored  = 2
	IdleEnd     = 2 * time.Hour
	ignoredKeep = 26 * time.Hour
)

type Info struct {
	Live     bool
	Activity time.Time
}

type Emergency struct {
	ID     string
	Since  time.Time
	Reason string
	Key    string
}

type Tracker struct {
	mu      sync.Mutex
	now     func() time.Time
	ledger  *Ledger
	active  map[string]*Emergency
	pending map[string]*Emergency
	ignored map[string]map[string]int64
	infos   map[string]Info
	dirty   bool
}

func NewTracker(now func() time.Time, ledger *Ledger) *Tracker {
	if ledger == nil {
		ledger = NewLedger(now)
	}
	return &Tracker{
		now:     now,
		ledger:  ledger,
		active:  map[string]*Emergency{},
		pending: map[string]*Emergency{},
		ignored: map[string]map[string]int64{},
		infos:   map[string]Info{},
	}
}

func (t *Tracker) Ledger() *Ledger { return t.ledger }

func (t *Tracker) Observe(id string, prompts []Prompt) {
	if id == "" {
		return
	}
	for _, p := range prompts {
		t.observeOne(id, p)
	}
	t.dropPending(id)
}

func (t *Tracker) dropPending(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending[id] != nil {
		delete(t.pending, id)
		t.dirty = true
	}
}

func (t *Tracker) observeOne(id string, p Prompt) {
	if t.isIgnored(id, p.Key) {
		return
	}
	if t.govTyped(id, p) {
		t.ignore(id, p.Key)
		return
	}
	if !p.Match {
		return
	}
	t.startLocking(id, p)
}

func (t *Tracker) govTyped(id string, p Prompt) bool {
	return t.ledger.TookFirst(id) ||
		t.ledger.Seen(id, p.Hash) ||
		t.ledger.SeenMatchLines(id, p.MatchLines)
}

func (t *Tracker) startLocking(id string, p Prompt) {
	t.mu.Lock()
	defer t.mu.Unlock()
	restored := t.pending[id] != nil && t.pending[id].Key == p.Key
	if t.active[id] != nil || t.tooOldLocked(id, p, restored) {
		if restored {
			delete(t.pending, id)
		}
		t.ignoreLocked(id, p.Key)
		return
	}
	if restored {
		delete(t.pending, id)
	}
	t.active[id] = &Emergency{ID: id, Since: p.At, Reason: p.Reason, Key: p.Key}
	t.dirty = true
}

func (t *Tracker) tooOldLocked(id string, p Prompt, restored bool) bool {
	if !restored {
		return t.now().Sub(p.At) > IdleEnd
	}
	info, seen := t.infos[id]
	return seen && t.now().Sub(info.Activity) > IdleEnd
}

func (t *Tracker) isIgnored(id, key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.ignored[id][key]
	return ok
}

func (t *Tracker) ignore(id, key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ignoreLocked(id, key)
}

func (t *Tracker) ignoreLocked(id, key string) {
	if t.ignored[id] == nil {
		t.ignored[id] = map[string]int64{}
	}
	t.ignored[id][key] = t.now().UnixMilli()
	t.dirty = true
}

func (t *Tracker) Sweep(infos map[string]Info) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.infos = infos
	t.sweepActiveLocked(now, infos)
	for id := range t.pending {
		if _, ok := infos[id]; !ok {
			delete(t.pending, id)
			t.dirty = true
		}
	}
	t.sweepIgnoredLocked(now, infos)
}

func (t *Tracker) sweepActiveLocked(now time.Time, infos map[string]Info) {
	for id, e := range t.active {
		info, ok := infos[id]
		switch {
		case !ok:
			delete(t.active, id)
			t.dirty = true
		case now.Sub(info.Activity) > IdleEnd:
			t.ignoreLocked(id, e.Key)
			delete(t.active, id)
			t.dirty = true
		}
	}
}

func (t *Tracker) sweepIgnoredLocked(now time.Time, infos map[string]Info) {
	cut := now.Add(-ignoredKeep).UnixMilli()
	for id, keys := range t.ignored {
		if _, ok := infos[id]; !ok {
			delete(t.ignored, id)
			t.ledger.Forget(id)
			t.dirty = true
			continue
		}
		for k, at := range keys {
			if at < cut {
				delete(keys, k)
				t.dirty = true
			}
		}
		if len(keys) == 0 {
			delete(t.ignored, id)
		}
	}
}

func (t *Tracker) Honored() []Emergency {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.honoredLocked()
}

func (t *Tracker) honoredLocked() []Emergency {
	var all []Emergency
	for id, e := range t.active {
		if t.infos[id].Live {
			all = append(all, *e)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Since.Equal(all[j].Since) {
			return all[i].Since.Before(all[j].Since)
		}
		return all[i].ID < all[j].ID
	})
	if len(all) > MaxHonored {
		all = all[:MaxHonored]
	}
	return all
}

func (t *Tracker) End(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.honoredLocked() {
		if e.ID == id {
			t.ignoreLocked(id, e.Key)
			delete(t.active, id)
			t.dirty = true
			return true
		}
	}
	return false
}

func (t *Tracker) Dirty() bool {
	t.mu.Lock()
	dirty := t.dirty
	t.mu.Unlock()
	return dirty || t.ledger.isDirty()
}
