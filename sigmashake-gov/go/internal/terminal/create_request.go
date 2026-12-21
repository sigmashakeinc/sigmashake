package terminal

import (
	"sync"
	"time"
)

const (
	CreateRequestIDMin = 8
	CreateRequestIDMax = 128

	createRequestTTL = 2 * time.Minute
	createRequestMax = 1024
)

func ValidCreateRequestID(id string) bool {
	if len(id) < CreateRequestIDMin || len(id) > CreateRequestIDMax {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !createRequestIDByte(id[i]) {
			return false
		}
	}
	return true
}

func createRequestIDByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

type createRequestEntry struct {
	sessionID string
	bound     bool
	canceled  bool
	kept      bool
	deciding  bool
	at        time.Time
	seq       uint64
}

type createRequestBook struct {
	mu      sync.Mutex
	entries map[string]*createRequestEntry
	seq     uint64
	now     func() time.Time
}

func (b *createRequestBook) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *createRequestBook) lookupLocked(id string, now time.Time) *createRequestEntry {
	e := b.entries[id]
	if e != nil && now.Sub(e.at) >= createRequestTTL {
		delete(b.entries, id)
		return nil
	}
	return e
}

func (b *createRequestBook) insertLocked(id string, now time.Time) *createRequestEntry {
	if b.entries == nil {
		b.entries = make(map[string]*createRequestEntry)
	}
	if len(b.entries) >= createRequestMax {
		for k, e := range b.entries {
			if now.Sub(e.at) >= createRequestTTL {
				delete(b.entries, k)
			}
		}
	}
	if len(b.entries) >= createRequestMax {
		oldest, oldestSeq := "", ^uint64(0)
		for k, e := range b.entries {
			if e.seq < oldestSeq {
				oldest, oldestSeq = k, e.seq
			}
		}
		delete(b.entries, oldest)
	}
	b.seq++
	e := &createRequestEntry{at: now, seq: b.seq}
	b.entries[id] = e
	return e
}

type CreateRequestBegin int

const (
	CreateRequestStarted CreateRequestBegin = iota
	CreateRequestDuplicate
	CreateRequestCanceled
)

type CreateRequest struct {
	b  *createRequestBook
	id string
	e  *createRequestEntry
}

func (h *Hub) BeginCreateRequest(id string) (*CreateRequest, CreateRequestBegin) {
	if id == "" {
		return nil, CreateRequestStarted
	}
	b := &h.createReqs
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	if e := b.lookupLocked(id, now); e != nil {
		if e.canceled {
			return nil, CreateRequestCanceled
		}
		return nil, CreateRequestDuplicate
	}
	return &CreateRequest{b: b, id: id, e: b.insertLocked(id, now)}, CreateRequestStarted
}

func (c *CreateRequest) Bind(sessionID string) (canceled bool) {
	if c == nil {
		return false
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	c.e.sessionID = sessionID
	c.e.bound = true
	if c.e.canceled {
		return true
	}
	cur := c.b.entries[c.id]
	return cur != nil && cur != c.e && cur.canceled
}

func (c *CreateRequest) ID() string {
	if c == nil {
		return ""
	}
	return c.id
}

func (c *CreateRequest) End() {
	if c == nil {
		return
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	if !c.e.bound && !c.e.canceled && c.b.entries[c.id] == c.e {
		delete(c.b.entries, c.id)
	}
}

type CancelOutcome string

const (
	CancelEnded      CancelOutcome = "ended"
	CancelKept       CancelOutcome = "kept"
	CancelPending    CancelOutcome = "pending"
	CancelTombstoned CancelOutcome = "tombstoned"
	CancelRepeated   CancelOutcome = "repeated"
	CancelGone       CancelOutcome = "gone"
)

func (h *Hub) CancelCreateRequest(id string) (CancelOutcome, string) {
	e, sid, out := h.claimCancel(id)
	if e == nil {
		return out, ""
	}
	s := h.Get(sid)
	if s == nil {
		h.settleCancel(e, false)
		return CancelGone, ""
	}
	switch s.killIf(true) {
	case killKept:
		h.settleCancel(e, true)
		return CancelKept, ""
	case killAlready:
		h.Kill(sid)
		h.settleCancel(e, false)
		return CancelGone, ""
	}
	h.Kill(sid)
	h.settleCancel(e, false)
	return CancelEnded, sid
}

func (h *Hub) claimCancel(id string) (*createRequestEntry, string, CancelOutcome) {
	b := &h.createReqs
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	e := b.lookupLocked(id, now)
	switch {
	case e == nil:
		b.insertLocked(id, now).canceled = true
		return nil, "", CancelTombstoned
	case e.canceled, e.deciding:
		return nil, "", CancelRepeated
	case e.kept:
		return nil, "", CancelKept
	case !e.bound:
		e.canceled = true
		return nil, "", CancelPending
	}
	e.deciding = true
	return e, e.sessionID, ""
}

var createCancelSettleSeam = func() {}

func (h *Hub) settleCancel(e *createRequestEntry, kept bool) {
	createCancelSettleSeam()
	h.createReqs.mu.Lock()
	e.deciding = false
	if kept {
		e.kept = true
	} else {
		e.canceled = true
	}
	h.createReqs.mu.Unlock()
}
