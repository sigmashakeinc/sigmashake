package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sseHeartbeatInterval = 15 * time.Second

	sseHeartbeatEventInterval = 1500 * time.Millisecond

	sseHeartbeatFrame = "event: heartbeat\ndata:\n\n"
)

type sseMsg struct {
	seq     uint64
	event   string
	payload []byte
}

type sseClient struct {
	ch           chan sseMsg
	eventsSent   atomic.Uint64
	droppedTotal atomic.Uint64
	connectedAt  time.Time
}

type SSEHub struct {
	mu          sync.RWMutex
	clients     map[*sseClient]struct{}
	seq         atomic.Uint64
	lastConnect atomic.Int64
	ring        []sseMsg
	ringBytes   int
	base        uint64
	lastOfKind  map[sseKind]uint64
}

const (
	sseReplayRing     = 512
	sseReplayMaxBytes = 4 << 20
)

func newSSEHub() *SSEHub {
	h := &SSEHub{
		clients:    make(map[*sseClient]struct{}),
		lastOfKind: make(map[sseKind]uint64),
	}
	h.base = uint64(time.Now().UnixMicro())
	h.seq.Store(h.base)
	return h
}

func (h *SSEHub) Broadcast(event string, payload any) {
	data := []byte("{}")
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			data = b
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	msg := sseMsg{seq: h.seq.Add(1), event: event, payload: data}
	h.lastOfKind[sseKindOf(event)] = msg.seq
	h.ring = append(h.ring, msg)
	h.ringBytes += len(msg.payload)
	for len(h.ring) > 1 && (len(h.ring) > sseReplayRing || h.ringBytes > sseReplayMaxBytes) {
		h.ringBytes -= len(h.ring[0].payload)
		h.ring[0] = sseMsg{}
		h.ring = h.ring[1:]
	}
	for c := range h.clients {
		select {
		case c.ch <- msg:
			c.eventsSent.Add(1)
		default:
			c.droppedTotal.Add(1)
		}
	}
}

func (h *SSEHub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *SSEHub) ClientStats() []map[string]any {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]map[string]any, 0, len(h.clients))
	for c := range h.clients {
		out = append(out, map[string]any{
			"events_sent":   c.eventsSent.Load(),
			"dropped_total": c.droppedTotal.Load(),
			"connected_at":  c.connectedAt.UnixMilli(),
		})
	}
	return out
}

func (h *SSEHub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		close(c.ch)
	}
	h.clients = make(map[*sseClient]struct{})
}

func (h *SSEHub) LastConnectAt() time.Time {
	ns := h.lastConnect.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (h *SSEHub) register(c *sseClient) {
	h.registerReplay(c, 0, false)
}

func (h *SSEHub) registerReplay(c *sseClient, lastID uint64, hasLast bool) (replay []sseMsg, resync bool) {
	return h.registerReplayFor(c, lastID, hasLast, nil)
}

func (h *SSEHub) registerReplayFor(c *sseClient, lastID uint64, hasLast bool, canSee func(sseKind) bool) (replay []sseMsg, resync bool) {
	h.lastConnect.Store(time.Now().UnixNano())
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c] = struct{}{}
	if !hasLast {
		return nil, false
	}
	cur := h.seq.Load()
	switch {
	case lastID == cur:
		return nil, false
	case lastID > cur:
		return nil, true
	case len(h.ring) == 0 || h.ring[0].seq > lastID+1:
		return nil, h.lostVisibleFrame(lastID, canSee)
	}
	for _, m := range h.ring {
		if m.seq > lastID {
			replay = append(replay, m)
		}
	}
	return replay, false
}

func (h *SSEHub) lostVisibleFrame(lastID uint64, canSee func(sseKind) bool) bool {
	if canSee == nil || lastID < h.base {
		return true
	}
	for kind, seq := range h.lastOfKind {
		if seq > lastID && canSee(kind) {
			return true
		}
	}
	return false
}

func sseCanSee(role string) func(sseKind) bool {
	return func(kind sseKind) bool { return sseKindVisible(kind, role) }
}

func parseLastEventID(r *http.Request) (uint64, bool) {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("last_event_id")
	}
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (h *SSEHub) unregister(c *sseClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *SSEHub) handleSSE(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	sseWriteStreamHeaders(w)

	c := &sseClient{
		ch:          make(chan sseMsg, 256),
		connectedAt: time.Now(),
	}
	role := roleFromContext(r.Context())
	lastID, hasLast := parseLastEventID(r)
	replay, resync := h.registerReplayFor(c, lastID, hasLast, sseCanSee(role))
	defer h.unregister(c)

	_, _ = fmt.Fprint(w, ": connected\n\n")
	if resync {
		_ = writeSSEFrame(w, sseMsg{seq: h.seq.Load(), event: "resync", payload: []byte(`{"reason":"last-event-id out of range"}`)})
	}
	if sseWriteReplay(w, replay, role) != nil {
		return
	}
	fl.Flush()

	ticker := time.NewTicker(sseHeartbeatInterval)
	defer ticker.Stop()
	beat := time.NewTicker(sseHeartbeatEventInterval)
	defer beat.Stop()

	sseServeLoop(r.Context(), w, fl, c, beat, ticker, role)
}

func sseWriteStreamHeaders(w http.ResponseWriter) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
}

func sseWriteReplay(w http.ResponseWriter, replay []sseMsg, role string) error {
	for _, m := range replay {
		if sseSkipFrame(m, role) {
			continue
		}
		if err := writeSSEFrame(w, m); err != nil {
			return err
		}
	}
	return nil
}

func sseServeLoop(ctx context.Context, w http.ResponseWriter, fl http.Flusher, c *sseClient, beat, ticker *time.Ticker, role string) {
	for {
		select {
		case <-ctx.Done():
			return

		case <-beat.C:
			if !sseWriteFlush(w, fl, sseHeartbeatFrame) {
				return
			}

		case <-ticker.C:
			if !sseWriteFlush(w, fl, ": ping\n\n") {
				return
			}

		case msg, open := <-c.ch:
			if !open {
				return
			}
			if !sseRelayFrame(w, fl, msg, role) {
				return
			}
		}
	}
}

func sseWriteFlush(w http.ResponseWriter, fl http.Flusher, frame string) bool {
	if _, err := fmt.Fprint(w, frame); err != nil {
		return false
	}
	fl.Flush()
	return true
}

func sseRelayFrame(w http.ResponseWriter, fl http.Flusher, msg sseMsg, role string) bool {
	if sseSkipFrame(msg, role) {
		return true
	}
	if err := writeSSEFrame(w, msg); err != nil {
		return false
	}
	fl.Flush()
	return true
}

func sseSkipFrame(msg sseMsg, role string) bool {
	return sseSkipRole(msg, role)
}

func sseSkipRole(msg sseMsg, role string) bool {
	if role == roleOwner {
		return false
	}
	return !roleAllows(role, sseKindOf(msg.event).class)
}

func (h *SSEHub) handleSSEStats(w http.ResponseWriter, r *http.Request) {
	stats := h.ClientStats()
	totalSent := uint64(0)
	for _, s := range stats {
		if v, ok := s["events_sent"].(uint64); ok {
			totalSent += v
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"clientCount":     len(stats),
		"totalEventsSent": totalSent,
		"clients":         stats,
	})
}

func writeSSEFrame(w http.ResponseWriter, msg sseMsg) error {
	payload := msg.payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	_, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", msg.seq, msg.event, payload)
	return err
}
