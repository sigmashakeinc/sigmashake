package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/store"
)

const DefaultAutoDownGrace = 15 * time.Minute

const DefaultAutoDownStale = 2 * time.Hour

const (
	adDone  = "done"
	adStale = "stale"
)

const autoDownRetry = time.Hour

const autoDownReadTimeout = 10 * time.Second

var queueFinal = map[string]bool{"done": true, "failed": true, "cancelled": true}

type queueView struct {
	work     int
	open     bool
	newest   time.Time
	touched  time.Time
	openTask string
}

type autoDownLook struct {
	q    queueView
	mode string
	key  time.Time
}

const minMailboxMs = 1e12

func msTime(raw any) time.Time {
	if ms, ok := raw.(float64); ok && ms >= minMailboxMs {
		return time.UnixMilli(int64(ms))
	}
	return time.Time{}
}

type autoDownMemo struct{ newest, at time.Time }

func readQueue(rows []any) (queueView, error) {
	var v queueView
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		status, _ := row["status"].(string)
		if !ok || status == "" {
			return queueView{}, fmt.Errorf("task row has no status")
		}
		if row["kind"] == "plan" {
			v.touched = laterOf(v.touched, msTime(row["updated_at"]))
			continue
		}
		t := msTime(row["updated_at"])
		if t.IsZero() {
			return queueView{}, fmt.Errorf("task row has no update time")
		}
		v.work++
		if !queueFinal[status] {
			if !v.open {
				id, _ := row["id"].(string)
				v.openTask = id + " " + status
			}
			v.open = true
		}
		v.newest = laterOf(v.newest, t)
	}
	v.touched = laterOf(v.touched, v.newest)
	return v, nil
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (s *Server) autoDownGrace() time.Duration {
	if s.d.AutoDownGrace > 0 {
		return s.d.AutoDownGrace
	}
	return DefaultAutoDownGrace
}

func (s *Server) autoDownStale() time.Duration {
	if s.d.AutoDownStale > 0 {
		return s.d.AutoDownStale
	}
	return DefaultAutoDownStale
}

func (s *Server) readRigQueue(ctx context.Context, swarm string) (queueView, error) {
	ctx, cancel := context.WithTimeout(ctx, autoDownReadTimeout)
	defer cancel()
	out, status, err := s.d.Mail.Op(ctx, "swarm", "tasks", map[string]any{"swarm": swarm})
	if err != nil {
		return queueView{}, err
	}
	if status != http.StatusOK {
		return queueView{}, fmt.Errorf("mailbox answered HTTP %d", status)
	}
	rows, ok := out["tasks"].([]any)
	if !ok {
		return queueView{}, fmt.Errorf("mailbox answer has no task list")
	}
	v, err := readQueue(rows)
	if sw, ok := out["swarm"].(map[string]any); ok {
		v.touched = laterOf(laterOf(v.touched, msTime(sw["created_at"])), msTime(sw["updated_at"]))
	}
	return v, err
}

func autoDownSkip(rig store.Rig) string {
	switch {
	case rig.Status == "partial":
		return "rig is partial"
	case rig.Status != "up":
		return "rig is " + rig.Status
	case !rig.Spec.AutoDownOn():
		return "auto_down: false"
	case rig.Swarm == "":
		return "rig has no swarm"
	case len(rig.Blocks) > 0:
		return "a seat block is recorded"
	}
	for _, st := range rig.Seats {
		if st.Status == store.Starting {
			return "seat " + st.ID + " is starting"
		}
	}
	return ""
}

func autoDownCandidate(rig store.Rig) bool { return autoDownSkip(rig) == "" }

func (s *Server) AutoDown(ctx context.Context) {
	if s.d.Mail == nil {
		return
	}
	listed := map[string]bool{}
	for _, rig := range s.d.Store.List() {
		if why := autoDownSkip(rig); why != "" {
			s.autoDownForget(rig.Name)
			if rig.Status == "up" || rig.Status == "partial" {
				listed[rig.Name] = true
				s.keepReason(rig.Name, "%s", why)
			}
			continue
		}
		listed[rig.Name] = true
		if look, due := s.autoDownDue(ctx, rig); due {
			s.autoDownClose(ctx, rig, look)
		}
	}
	s.keepPrune(listed)
}

func (s *Server) autoDownDue(ctx context.Context, rig store.Rig) (autoDownLook, bool) {
	v, err := s.readRigQueue(ctx, rig.Swarm)
	if err != nil {
		s.warnAutoDown(rig.Name, "read", "queue read failed, rig kept: %v", err)
		return autoDownLook{}, false
	}
	s.clearAutoDownWarn(rig.Name, "read")
	now := s.d.Now()
	if v.work > 0 && !v.open {
		if now.Sub(v.newest) < s.autoDownGrace() {
			s.keepReason(rig.Name, "queue changed less than %s ago", s.autoDownGrace())
			return autoDownLook{}, false
		}
		return autoDownLook{v, adDone, v.newest}, !s.autoDownBacked(rig.Name, v.newest)
	}
	if v.touched.IsZero() {
		s.keepReason(rig.Name, "queue has no time")
		return autoDownLook{}, false
	}
	if now.Sub(v.touched) < s.autoDownStale() {
		s.keepReason(rig.Name, "%s, stale close after %s idle", staleWhat(v), s.autoDownStale())
		return autoDownLook{}, false
	}
	return autoDownLook{v, adStale, v.touched}, !s.autoDownBacked(rig.Name, v.touched)
}

func staleWhat(v queueView) string {
	if v.work == 0 {
		return "no work task"
	}
	return "task " + v.openTask
}

func (s *Server) autoDownClose(ctx context.Context, listed store.Rig, look autoDownLook) {
	if !s.opMu.TryLock() {
		return
	}
	defer s.opMu.Unlock()
	rig, ok := s.d.Store.Get(listed.Name)
	if !ok || rig.Swarm != listed.Swarm || !autoDownCandidate(rig) {
		return
	}
	quiet, stale := s.autoDownGrace(), look.mode == adStale
	if stale {
		quiet = s.autoDownStale()
	}
	if why, detail := s.seatsBusy(ctx, rig, quiet, stale); why != "" {
		s.keepWhy(rig.Name, why, detail)
		return
	}
	if !s.queueStill(ctx, rig, look) {
		return
	}
	reason, status := adDone, "queue drained"
	if stale {
		reason, status = adStale, "queue idle"
		s.d.Logf("auto-down %s: stale: %s, queue quiet for %s, seats quiet, closing the rig", rig.Name, staleWhat(look.q), s.d.Now().Sub(look.key).Round(time.Second))
	} else {
		s.d.Logf("auto-down %s: %d tasks done, queue quiet for %s, closing the rig", rig.Name, look.q.work, s.d.Now().Sub(look.key).Round(time.Second))
	}
	code, body := s.downLocked(ctx, rig.Name, true, nil)
	if code != http.StatusOK {
		s.autoDownFail(rig.Name, look.key, code, body)
		return
	}
	s.autoDownForget(rig.Name)
	s.adMu.Lock()
	delete(s.autoDownKept, rig.Name)
	s.adMu.Unlock()
	s.hub.publish(Event{Type: "rig.autodown", Rig: rig.Name, Status: status, Reason: reason, At: s.d.Now().UTC()})
}

func (s *Server) queueStill(ctx context.Context, rig store.Rig, first autoDownLook) bool {
	v, err := s.readRigQueue(ctx, rig.Swarm)
	if err != nil {
		s.warnAutoDown(rig.Name, "reread", "queue read under the lock failed, rig kept: %v", err)
		return false
	}
	s.clearAutoDownWarn(rig.Name, "reread")
	if first.mode == adStale {
		return (v.open || v.work == 0) && v.touched.Equal(first.key) && s.d.Now().Sub(v.touched) >= s.autoDownStale()
	}
	return v.work > 0 && !v.open && v.newest.Equal(first.key)
}

func (s *Server) seatsBusy(ctx context.Context, rig store.Rig, quiet time.Duration, guardOwner bool) (string, string) {
	if why := s.meshBusy(rig); why != "" {
		return why, ""
	}
	panes, why := liveSessionSeats(rig)
	if why != "" {
		return why, ""
	}
	guardOwner = guardOwner && rig.Owner != ""
	if len(panes) == 0 && !guardOwner {
		return "", ""
	}
	states, err := s.d.Seats.HookStates(ctx)
	if err != nil {
		return "seat state read failed", err.Error()
	}
	if why := s.panesBusy(states, panes, quiet); why != "" {
		return why, ""
	}
	if guardOwner {
		return s.ownerBusy(states, rig.Owner), ""
	}
	return "", ""
}

func (s *Server) panesBusy(states map[string]seat.HookState, panes []store.Seat, quiet time.Duration) string {
	for _, st := range panes {
		if h, ok := states[st.SessionID]; !ok || !h.QuietFor(s.d.Now(), quiet) {
			return "seat " + st.ID + " is not quiet"
		}
	}
	return ""
}

func (s *Server) ownerBusy(states map[string]seat.HookState, owner string) string {
	if h, ok := states[owner]; ok && !h.QuietFor(s.d.Now(), s.autoDownGrace()) {
		return "owner " + owner + " busy"
	}
	return ""
}

func (s *Server) keepReason(rig, format string, a ...any) {
	s.keepWhy(rig, fmt.Sprintf(format, a...), "")
}

func (s *Server) keepWhy(rig, why, detail string) {
	s.adMu.Lock()
	same := s.autoDownKept[rig] == why
	if s.autoDownKept == nil {
		s.autoDownKept = map[string]string{}
	}
	s.autoDownKept[rig] = why
	s.adMu.Unlock()
	if same {
		return
	}
	if detail != "" {
		why += ": " + detail
	}
	s.d.Logf("auto-down %s: rig kept: %s", rig, why)
}

func (s *Server) keepPrune(listed map[string]bool) {
	s.adMu.Lock()
	defer s.adMu.Unlock()
	for rig := range s.autoDownKept {
		if !listed[rig] {
			delete(s.autoDownKept, rig)
		}
	}
}

func (s *Server) meshBusy(rig store.Rig) string {
	for _, st := range rig.Seats {
		if st.Host != "" && (live(st.Status) || s.inFlight(rig.Name, st.ID)) {
			return "mesh member " + st.ID + " runs"
		}
	}
	return ""
}

func liveSessionSeats(rig store.Rig) ([]store.Seat, string) {
	var panes []store.Seat
	for _, st := range rig.Seats {
		if st.Host != "" || !live(st.Status) || st.Asleep {
			continue
		}
		if st.Held || st.SessionID == "" {
			return nil, "seat " + st.ID + " has no pane to check"
		}
		panes = append(panes, st)
	}
	return panes, ""
}

func (s *Server) autoDownBacked(rig string, newest time.Time) bool {
	s.adMu.Lock()
	defer s.adMu.Unlock()
	m, ok := s.autoDownFailed[rig]
	return ok && m.newest.Equal(newest) && s.d.Now().Sub(m.at) < autoDownRetry
}

func (s *Server) autoDownFail(rig string, newest time.Time, status int, body map[string]any) {
	s.adMu.Lock()
	if s.autoDownFailed == nil {
		s.autoDownFailed = map[string]autoDownMemo{}
	}
	s.autoDownFailed[rig] = autoDownMemo{newest: newest, at: s.d.Now()}
	s.adMu.Unlock()
	s.warnAutoDown(rig, "down", "down failed (HTTP %d): %v; no new try until the queue changes or %s pass", status, body["error"], autoDownRetry)
}

func (s *Server) autoDownForget(rig string) {
	s.adMu.Lock()
	defer s.adMu.Unlock()
	delete(s.autoDownFailed, rig)
	for _, kind := range []string{"read", "reread", "down"} {
		delete(s.autoDownWarned, rig+"/"+kind)
	}
}

func (s *Server) clearAutoDownWarn(rig, kind string) {
	s.adMu.Lock()
	defer s.adMu.Unlock()
	delete(s.autoDownWarned, rig+"/"+kind)
}

func (s *Server) warnAutoDown(rig, kind, format string, a ...any) {
	key := rig + "/" + kind
	s.adMu.Lock()
	seen := s.autoDownWarned[key]
	if s.autoDownWarned == nil {
		s.autoDownWarned = map[string]bool{}
	}
	s.autoDownWarned[key] = true
	s.adMu.Unlock()
	if !seen {
		s.d.Logf("auto-down %s: "+format, append([]any{rig}, a...)...)
	}
}
