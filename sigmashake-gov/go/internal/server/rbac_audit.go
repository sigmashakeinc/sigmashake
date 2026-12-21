package server

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const (
	rbacAuditQueue     = 1024
	rbacAuditWriteWait = 5 * time.Second
	rbacAuditDrainWait = 2 * time.Second
)

type rbacAuditSink struct {
	ch            chan rbacDecision
	stopCh        chan struct{}
	done          chan struct{}
	dropped       atomic.Uint64
	write         func(rbacDecision) error
	stopOnce      sync.Once
	rotatedUnsent atomic.Uint64
	lag           *healthProbe[rbacAuditLag]
	lagFn         func() rbacAuditLag
}

func newRBACAuditSink(size int, write func(rbacDecision) error) *rbacAuditSink {
	return &rbacAuditSink{
		ch:     make(chan rbacDecision, size),
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
		write:  write,
		lag:    newHealthProbe[rbacAuditLag](),
	}
}

func (s *rbacAuditSink) enqueue(d rbacDecision) {
	select {
	case s.ch <- d:
	default:
		s.dropped.Add(1)
	}
}

func (s *rbacAuditSink) store(d rbacDecision) {
	if err := s.write(d); err != nil {
		s.dropped.Add(1)
	}
}

func (s *rbacAuditSink) start() { go s.run() }

func (s *rbacAuditSink) run() {
	defer close(s.done)
	for {
		select {
		case d := <-s.ch:
			s.store(d)
		case <-s.stopCh:
			s.drain()
			return
		}
	}
}

func (s *rbacAuditSink) drain() {
	for {
		select {
		case d := <-s.ch:
			s.store(d)
		default:
			return
		}
	}
}

func (s *rbacAuditSink) stop(wait time.Duration) bool {
	s.stopOnce.Do(func() { close(s.stopCh) })
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-s.done:
		return true
	case <-timer.C:
		return false
	}
}

func rbacAuditWriter(d *db.DB) func(rbacDecision) error {
	return rbacAuditWriterFor(d, nil)
}

func rbacAuditWriterFor(d *db.DB, s *rbacAuditSink) func(rbacDecision) error {
	return func(dec rbacDecision) error {
		ctx, cancel := context.WithTimeout(context.Background(), rbacAuditWriteWait)
		defer cancel()
		var keys []string
		if s != nil {
			keys = s.lagView().keys
		}
		lost, err := d.InsertOperatorAccessTracked(ctx, db.OperatorAccess{
			TS:          dec.TS,
			PrincipalID: dec.PrincipalID,
			Role:        dec.Role,
			Method:      dec.Method,
			Pattern:     dec.Pattern,
			Class:       string(dec.Class),
			Decision:    dec.Decision,
			Remote:      dec.Remote,
		}, keys)
		if s != nil && lost > 0 {
			s.rotatedUnsent.Add(uint64(lost))
		}
		return err
	}
}

func (r *Router) startRBACAudit(d *db.DB) {
	if d == nil {
		return
	}
	s := newRBACAuditSink(rbacAuditQueue, nil)
	s.write = rbacAuditWriterFor(d, s)
	s.lagFn = func() rbacAuditLag { return rbacAuditLagRead(d, time.Now()) }
	s.lag.fill(s.lagFn)
	r.rbacSink = s
	r.rbacAudit = s.enqueue
	s.start()
}

func (r *Router) stopRBACAudit() {
	if r.rbacSink != nil {
		r.rbacSink.stop(rbacAuditDrainWait)
	}
}

func (r *Router) rbacAuditDropped() uint64 {
	if r.rbacSink == nil {
		return 0
	}
	return r.rbacSink.dropped.Load()
}

const rbacRoleCursorSuffix = "#operator_access"

type rbacRoleStream struct {
	ID        string
	CursorKey string
	Enabled   bool
	Blocked   string
}

func auditSinkEnabled(raw json.RawMessage) bool {
	var s struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.Unmarshal(raw, &s)
	return s.Enabled
}

func rbacRoleStreams(file auditLogSinksFile) []rbacRoleStream {
	ids := make(map[string]bool, len(file.Sinks))
	for _, raw := range file.Sinks {
		ids[auditSinkID(raw)] = true
	}
	out := make([]rbacRoleStream, 0, len(file.Sinks))
	for _, raw := range file.Sinks {
		id := auditSinkID(raw)
		st := rbacRoleStream{ID: id, CursorKey: id + rbacRoleCursorSuffix, Enabled: auditSinkEnabled(raw)}
		switch {
		case strings.Contains(id, "#"):
			st.Blocked = "the sink id holds '#'; rename the sink"
		case ids[st.CursorKey]:
			st.Blocked = "its cursor key is the id of the sink " + strconv.Quote(st.CursorKey) + "; rename that sink"
		}
		out = append(out, st)
	}
	return out
}

type rbacAuditLag struct {
	keys         []string
	unforwarded  int64
	oldestAgeSec int64
}

func rbacAuditLagRead(d *db.DB, now time.Time) rbacAuditLag {
	var lag rbacAuditLag
	for _, st := range rbacRoleStreams(auditLoadSinksFile()) {
		if st.Enabled && st.Blocked == "" {
			lag.keys = append(lag.keys, st.CursorKey)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthDBTimeout)
	defer cancel()
	n, oldestMS, err := d.OperatorAccessUnforwarded(ctx, lag.keys)
	if err != nil || n == 0 {
		return lag
	}
	lag.unforwarded = n
	if age := now.UnixMilli() - oldestMS; age > 0 {
		lag.oldestAgeSec = age / 1000
	}
	return lag
}

func (s *rbacAuditSink) lagView() rbacAuditLag {
	if s.lagFn == nil {
		return rbacAuditLag{}
	}
	v, _ := s.lag.read(s.lagFn, time.Now())
	return v
}

func (r *Router) rbacAuditHealthFields() map[string]any {
	out := map[string]any{
		"rbacAuditRotatedUnsent":           uint64(0),
		"rbacAuditUnforwarded":             int64(0),
		"rbacAuditOldestUnforwardedAgeSec": int64(0),
	}
	if r.rbacSink == nil {
		return out
	}
	lag := r.rbacSink.lagView()
	out["rbacAuditRotatedUnsent"] = r.rbacSink.rotatedUnsent.Load()
	out["rbacAuditUnforwarded"] = lag.unforwarded
	out["rbacAuditOldestUnforwardedAgeSec"] = lag.oldestAgeSec
	return out
}
