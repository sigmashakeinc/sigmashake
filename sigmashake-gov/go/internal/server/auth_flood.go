package server

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"net/http"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
)

const (
	authAlertTool = "ssg.alert"

	authFloodWindow          = time.Minute
	authFloodMinRefused      = 30
	authFloodMinFingerprints = 5
	authFloodMinPeers        = 3
	authFloodMaxRefused      = 1200
	authFloodQuietRate       = 15
	authFloodQuietFor        = 5
	authFloodTickEvery       = time.Minute
	authFloodMaxPeers        = authFailAuditMaxKeys
)

const (
	floodTriggerLock        = "throttle_lock"
	floodTriggerDistributed = "distributed"
	floodTriggerVolume      = "volume"
)

type floodEvent struct {
	at    time.Time
	peer  string
	kind  string
	fp    uint64
	hasFP bool
}

type floodTransition struct {
	start    bool
	trigger  string
	refused  int
	peers    int
	kinds    map[string]int
	duration time.Duration
}

type authFloodDetector struct {
	clock    func() time.Time
	notify   func(active bool)
	after    func(d time.Duration, f func())
	timer    *time.Timer
	buf      []floodEvent
	started  time.Time
	minStart time.Time
	head     int
	n        int
	total    int
	minCount int
	quiet    int

	tickMu sync.Mutex

	mu sync.Mutex

	active bool
	armed  bool
	closed bool
}

func (d *authFloodDetector) now() time.Time {
	if d.clock != nil {
		return d.clock()
	}
	return time.Now()
}

func fpKey(fp string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(fp))
	return h.Sum64()
}

func (d *authFloodDetector) push(ev floodEvent) {
	if d.buf == nil {
		d.buf = make([]floodEvent, authFloodMaxRefused)
	}
	d.prune(ev.at)
	if d.n == len(d.buf) {
		d.buf[d.head] = floodEvent{}
		d.head = (d.head + 1) % len(d.buf)
		d.n--
	}
	d.buf[(d.head+d.n)%len(d.buf)] = ev
	d.n++
}

func (d *authFloodDetector) prune(now time.Time) {
	for d.n > 0 && now.Sub(d.buf[d.head].at) >= authFloodWindow {
		d.buf[d.head] = floodEvent{}
		d.head = (d.head + 1) % len(d.buf)
		d.n--
	}
}

func (d *authFloodDetector) distributed() bool {
	var fps [authFloodMinFingerprints]uint64
	var peers [authFloodMinPeers]string
	nf, np := 0, 0
	for i := 0; i < d.n; i++ {
		ev := d.buf[(d.head+i)%len(d.buf)]
		if ev.hasFP && nf < authFloodMinFingerprints {
			seen := false
			for _, f := range fps[:nf] {
				if f == ev.fp {
					seen = true
					break
				}
			}
			if !seen {
				fps[nf] = ev.fp
				nf++
				if nf >= authFloodMinFingerprints {
					return true
				}
			}
		}
		if np < authFloodMinPeers {
			seen := false
			for _, p := range peers[:np] {
				if p == ev.peer {
					seen = true
					break
				}
			}
			if !seen {
				peers[np] = ev.peer
				np++
				if np >= authFloodMinPeers {
					return true
				}
			}
		}
	}
	return false
}

func (d *authFloodDetector) begin(trigger string, now time.Time) *floodTransition {
	tr := &floodTransition{start: true, trigger: trigger, refused: d.n, kinds: map[string]int{}}
	peers := map[string]struct{}{}
	for i := 0; i < d.n; i++ {
		ev := d.buf[(d.head+i)%len(d.buf)]
		tr.kinds[ev.kind]++
		if len(peers) < authFloodMaxPeers {
			peers[ev.peer] = struct{}{}
		}
	}
	tr.peers = len(peers)
	for i := range d.buf {
		d.buf[i] = floodEvent{}
	}
	d.head, d.n = 0, 0
	d.active = true
	d.started = now
	d.total = tr.refused
	d.minStart = now
	d.minCount = 0
	d.quiet = 0
	return tr
}

func (d *authFloodDetector) roll(now time.Time) *floodTransition {
	if !d.active {
		return nil
	}
	minutes := int(now.Sub(d.minStart) / authFloodWindow)
	if minutes <= 0 {
		return nil
	}
	if d.minCount < authFloodQuietRate {
		d.quiet++
	} else {
		d.quiet = 0
	}
	d.quiet += minutes - 1
	d.minStart = d.minStart.Add(time.Duration(minutes) * authFloodWindow)
	d.minCount = 0
	if d.quiet < authFloodQuietFor {
		return nil
	}
	tr := &floodTransition{refused: d.total, duration: now.Sub(d.started)}
	d.active = false
	d.total, d.quiet = 0, 0
	return tr
}

func (d *authFloodDetector) note(now time.Time, peer, kind, credFP string) *floodTransition {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ended *floodTransition
	if d.active {
		if ended = d.roll(now); ended == nil {
			d.total++
			d.minCount++
			return nil
		}
	}
	ev := floodEvent{at: now, peer: peer, kind: kind}
	if credFP != "" {
		ev.fp, ev.hasFP = fpKey(credFP), true
	}
	d.push(ev)
	switch {
	case d.n >= authFloodMaxRefused:
		return d.begin(floodTriggerVolume, now)
	case d.n >= authFloodMinRefused && d.distributed():
		return d.begin(floodTriggerDistributed, now)
	}
	return ended
}

const floodKindRBACDeny = "rbac_deny"

func (d *authFloodDetector) noteDeny(now time.Time, peer, principalID string) *floodTransition {
	fp := ""
	if principalID != "" {
		fp = "rbac:" + principalID
	}
	return d.note(now, peer, floodKindRBACDeny, fp)
}

func (d *authFloodDetector) lock(now time.Time) *floodTransition {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active {
		if d.minCount < authFloodQuietRate {
			d.minCount = authFloodQuietRate
		}
		return nil
	}
	if d.buf != nil {
		d.prune(now)
	}
	return d.begin(floodTriggerLock, now)
}

func (d *authFloodDetector) tick(now time.Time) *floodTransition {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.armed = false
	d.timer = nil
	if d.closed {
		return nil
	}
	return d.roll(now)
}

func (d *authFloodDetector) stop() {
	d.mu.Lock()
	d.closed = true
	d.armed = false
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	d.mu.Unlock()
	d.tickMu.Lock()
	d.tickMu.Unlock()
}

type authFloodRow struct {
	Kind    string         `json:"kind"`
	Trigger string         `json:"trigger"`
	Refused int            `json:"refused"`
	Peers   int            `json:"peers"`
	Kinds   map[string]int `json:"kinds"`
	WindowS int            `json:"window_s"`
}

type authFloodEndRow struct {
	Kind      string `json:"kind"`
	Refused   int    `json:"refused"`
	DurationS int    `json:"duration_s"`
	WindowS   int    `json:"window_s"`
}

func (r *Router) noteAuthRefusal(req *http.Request, kind string) {
	d := &r.authFlood
	r.announceFlood(d.note(d.now(), acceptPeerHost(req.RemoteAddr), kind, presentedCredential(req)))
}

func (r *Router) noteAuthLock() {
	d := &r.authFlood
	r.announceFlood(d.lock(d.now()))
}

func (r *Router) stopAuthFlood() {
	r.authFlood.stop()
}

func (r *Router) floodTick() {
	d := &r.authFlood
	d.tickMu.Lock()
	defer d.tickMu.Unlock()
	tr := d.tick(d.now())
	r.announceFlood(tr)
	r.armFloodTick()
}

func (r *Router) armFloodTick() {
	d := &r.authFlood
	d.mu.Lock()
	if d.closed || !d.active || d.armed {
		d.mu.Unlock()
		return
	}
	d.armed = true
	after := d.after
	if after == nil {
		d.timer = time.AfterFunc(authFloodTickEvery, r.floodTick)
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	after(authFloodTickEvery, r.floodTick)
}

func (r *Router) announceFlood(tr *floodTransition) {
	if tr == nil {
		return
	}
	d := &r.authFlood
	if tr.start {
		r.writeFloodRow(authFloodRow{
			Kind: "auth_flood", Trigger: tr.trigger, Refused: tr.refused,
			Peers: tr.peers, Kinds: tr.kinds, WindowS: int(authFloodWindow / time.Second),
		})
		errlog.Warn("auth", "auth_flood_start", "trigger", tr.trigger, "refused", tr.refused, "peers", tr.peers)
		if d.notify != nil {
			d.notify(true)
		}
		r.armFloodTick()
		return
	}
	r.writeFloodRow(authFloodEndRow{
		Kind: "auth_flood_end", Refused: tr.refused,
		DurationS: int(tr.duration / time.Second), WindowS: int(authFloodWindow / time.Second),
	})
	errlog.Info("auth", "auth_flood_end", "refused", tr.refused, "duration_s", int(tr.duration/time.Second))
	if d.notify != nil {
		d.notify(false)
	}
}

func (r *Router) writeFloodRow(input any) {
	if r.db == nil {
		return
	}
	raw, _ := json.Marshal(input)
	now := time.Now()
	zero := int64(0)
	source, client := "daemon", "ssg-auth"
	entry := db.AuditEntry{
		ID: randomUUID(), Tool: authAlertTool, Input: string(raw), Decision: "log",
		Timestamp: now.Unix(), DurationNS: &zero, RulesEvaluated: &zero,
		Source: &source, Client: &client,
	}
	if err := r.db.LogAudit(context.Background(), entry); err != nil {
		acceptLogf("[auth] audit row for an auth flood alert failed: %v", err)
	}
}
