package server

import (
	"sync"
	"time"
)

const hpAuditMemoTTL = 60 * time.Second

type hpAuditMemoEntry struct {
	at  time.Time
	val any
}

type hpAuditMemo struct {
	mu      sync.Mutex
	entries map[string]hpAuditMemoEntry
	gen     uint64
}

func (m *hpAuditMemo) invalidate() {
	m.mu.Lock()
	m.entries = nil
	m.gen++
	m.mu.Unlock()
}

func hpMemoDo[T any](m *hpAuditMemo, key string, build func() (T, bool)) T {
	if m == nil {
		v, _ := build()
		return v
	}
	m.mu.Lock()
	gen := m.gen
	if e, ok := m.entries[key]; ok && hpCacheNow().Sub(e.at) < hpAuditMemoTTL {
		m.mu.Unlock()
		return e.val.(T)
	}
	m.mu.Unlock()

	v, ok := build()
	if ok {
		m.mu.Lock()
		if gen == m.gen {
			if m.entries == nil {
				m.entries = map[string]hpAuditMemoEntry{}
			}
			m.entries[key] = hpAuditMemoEntry{at: hpCacheNow(), val: v}
		}
		m.mu.Unlock()
	}
	return v
}
