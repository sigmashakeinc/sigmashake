package emergency

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	ledgerTTL        = 26 * time.Hour
	ledgerPerSession = 64
	ledgerSessions   = 512
)

type typedEntry struct {
	hash string
	at   int64
}

type Ledger struct {
	mu        sync.Mutex
	now       func() time.Time
	typed     map[string][]typedEntry
	skipFirst map[string]bool
	dirty     bool
}

func NewLedger(now func() time.Time) *Ledger {
	return &Ledger{now: now, typed: map[string][]typedEntry{}, skipFirst: map[string]bool{}}
}

func (l *Ledger) Note(sid, text string) {
	if sid == "" || strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) == "" {
		return
	}
	hashes := append([]string{TextHash(text)}, MatchLineHashes(text)...)
	l.mu.Lock()
	defer l.mu.Unlock()
	nowMs := l.now().UnixMilli()
	for _, h := range hashes {
		l.noteHashLocked(sid, h, nowMs)
	}
	l.pruneLocked()
	l.dirty = true
}

func (l *Ledger) noteHashLocked(sid, h string, nowMs int64) {
	list := l.typed[sid]
	for i := range list {
		if list[i].hash == h {
			list[i].at = nowMs
			return
		}
	}
	list = append(list, typedEntry{hash: h, at: nowMs})
	if len(list) > ledgerPerSession {
		list = list[len(list)-ledgerPerSession:]
	}
	l.typed[sid] = list
}

func (l *Ledger) NoteSpawn(sid, prompt string) {
	if sid == "" {
		return
	}
	l.Note(sid, prompt)
	l.mu.Lock()
	l.skipFirst[sid] = true
	l.dirty = true
	l.mu.Unlock()
}

func (l *Ledger) TookFirst(sid string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.skipFirst[sid] {
		return false
	}
	delete(l.skipFirst, sid)
	l.dirty = true
	return true
}

func (l *Ledger) Seen(sid, hash string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := l.now().Add(-ledgerTTL).UnixMilli()
	for _, e := range l.typed[sid] {
		if e.hash == hash && e.at >= cut {
			return true
		}
	}
	return false
}

func (l *Ledger) SeenMatchLines(sid string, hashes []string) bool {
	if len(hashes) == 0 {
		return false
	}
	for _, h := range hashes {
		if !l.Seen(sid, h) {
			return false
		}
	}
	return true
}

func (l *Ledger) Forget(sid string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, a := l.typed[sid]
	b := l.skipFirst[sid]
	delete(l.typed, sid)
	delete(l.skipFirst, sid)
	if a || b {
		l.dirty = true
	}
}

func (l *Ledger) pruneLocked() {
	cut := l.now().Add(-ledgerTTL).UnixMilli()
	for sid, list := range l.typed {
		kept := list[:0]
		for _, e := range list {
			if e.at >= cut {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(l.typed, sid)
			continue
		}
		l.typed[sid] = kept
	}
	if len(l.typed) <= ledgerSessions {
		return
	}
	newest := func(sid string) int64 {
		list := l.typed[sid]
		return list[len(list)-1].at
	}
	sids := make([]string, 0, len(l.typed))
	for sid := range l.typed {
		sids = append(sids, sid)
	}
	sort.Slice(sids, func(i, j int) bool {
		a, b := newest(sids[i]), newest(sids[j])
		if a != b {
			return a < b
		}
		return sids[i] < sids[j]
	})
	for _, sid := range sids[:len(sids)-ledgerSessions] {
		delete(l.typed, sid)
	}
}

func (l *Ledger) export() (typed []StateTyped, skipFirst []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	for sid, list := range l.typed {
		for _, e := range list {
			typed = append(typed, StateTyped{ID: sid, Hash: e.hash, At: e.at})
		}
	}
	sort.Slice(typed, func(i, j int) bool {
		if typed[i].ID != typed[j].ID {
			return typed[i].ID < typed[j].ID
		}
		return typed[i].At < typed[j].At
	})
	for sid := range l.skipFirst {
		skipFirst = append(skipFirst, sid)
	}
	sort.Strings(skipFirst)
	l.dirty = false
	return typed, skipFirst
}

func (l *Ledger) restore(typed []StateTyped, skipFirst []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.typed = map[string][]typedEntry{}
	l.skipFirst = map[string]bool{}
	for _, row := range typed {
		if row.ID == "" || row.Hash == "" {
			continue
		}
		l.typed[row.ID] = append(l.typed[row.ID], typedEntry{hash: row.Hash, at: row.At})
	}
	for _, sid := range skipFirst {
		if sid != "" {
			l.skipFirst[sid] = true
		}
	}
	l.pruneLocked()
	l.dirty = false
}

func (l *Ledger) isDirty() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dirty
}
