package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type Event struct {
	Type   string    `json:"type"`
	Rig    string    `json:"rig"`
	Seat   string    `json:"seat,omitempty"`
	Status string    `json:"status,omitempty"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

type hub struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func newHub() *hub { return &hub{subs: map[chan Event]struct{}{}} }

const (
	maxStreams         = 64
	streamWriteTimeout = 10 * time.Second
)

func (h *hub) subscribe() (chan Event, func(), bool) {
	ch := make(chan Event, 32)
	h.mu.Lock()
	if len(h.subs) >= maxStreams {
		h.mu.Unlock()
		return nil, nil, false
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}, true
}

func (h *hub) publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (s *Server) emit(typ, rig, seat, status string) {
	s.hub.publish(Event{Type: typ, Rig: rig, Seat: seat, Status: status, At: s.d.Now().UTC()})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	ch, cancel, ok := s.hub.subscribe()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "too many event streams")
		return
	}
	defer cancel()
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	arm := func() { _ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout)) }
	arm()
	fmt.Fprint(w, ": ok\n\n")
	if rc.Flush() != nil {
		return
	}
	beat := time.NewTicker(s.d.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case <-beat.C:
			fmt.Fprint(w, ": beat\n\n")
		case e := <-ch:
			raw, _ := json.Marshal(e)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, raw)
		}
		arm()
		if rc.Flush() != nil {
			return
		}
	}
}
