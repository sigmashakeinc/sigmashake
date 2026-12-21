package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

const (
	nudgeText    = "check your rig mailbox"
	maxTextSize  = 16 << 10
	senderID     = "openrig"
	maxReplyText = 4000
	maxReplies   = 50
)

func replyFooter(rig, seatID string) string {
	return fmt.Sprintf("[Answer with: bun run openrig:cli -- queue %s reply --seat %s --text \"<text>\". openrig is not a mailbox: a mailbox send to openrig fails.]", rig, seatID)
}

func resolveSeat(rig store.Rig, to string) (store.Seat, int, string) {
	for _, st := range rig.Seats {
		if to != "" && (st.ID == to || st.Address == to) {
			return st, 0, ""
		}
	}
	return store.Seat{}, http.StatusNotFound, "no seat matches " + fmt.Sprintf("%q", to)
}

type delivery struct {
	Seat        string `json:"seat"`
	Mailbox     bool   `json:"mailbox"`
	Nudge       bool   `json:"nudge"`
	NudgeStatus int    `json:"nudgeStatus,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (d delivery) ok() bool { return d.Mailbox || d.Nudge }

func runnable(st store.Seat) bool {
	return live(st.Status) && st.SessionID != "" && !st.Asleep && !st.Held
}

const errHeld = "seat is held until a Claude account resets; do not restore it"

const errAsleep = "asleep"

func (s *Server) deliver(ctx context.Context, rig store.Rig, st store.Seat, text string) delivery {
	d := delivery{Seat: st.ID}
	var errs []string
	if st.Mailbox == "" {
		st = s.refreshMailbox(ctx, rig.Name, st)
	}
	if st.Mailbox != "" && s.d.Mail != nil {
		var err error
		st, err = s.sendMailbox(ctx, rig, st, text)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			d.Mailbox = true
		}
	}
	line := nudgeText
	if !d.Mailbox {
		line = "Rig message: " + oneLine(text)
	}
	status, err := s.nudgeSeat(ctx, rig.Name, st, line)
	d.NudgeStatus = status
	if err != nil {
		errs = append(errs, err.Error())
	} else {
		d.Nudge = true
	}
	if !d.ok() {
		d.Error = strings.Join(errs, "; ")
	}
	return d
}

func (s *Server) sendMailbox(ctx context.Context, rig store.Rig, st store.Seat, text string) (store.Seat, error) {
	body := text + "\n" + replyFooter(rig.Name, st.ID)
	err := s.d.Mail.Send(ctx, senderID, st.Mailbox, "rig:"+rig.Name, body)
	if errors.Is(err, clients.ErrRecipientDead) || unknownRecipient(err) {
		old := st.Mailbox
		if st = s.refreshMailbox(ctx, rig.Name, st); st.Mailbox != old {
			err = s.d.Mail.Send(ctx, senderID, st.Mailbox, "rig:"+rig.Name, body)
		}
	}
	if unknownRecipient(err) {
		s.d.Logf("seat %s: the mailbox does not know %s; the seat session never ran its SessionStart hook", st.Address, st.Mailbox)
		s.emit("rig.event", rig.Name, st.ID, "seat mailbox is not registered: the SessionStart hook did not run in the seat cwd")
	}
	return st, err
}

func (s *Server) nudgeSeat(ctx context.Context, rig string, st store.Seat, line string) (int, error) {
	status, err := s.d.Seats.NudgeStatus(ctx, st.SessionID, line)
	s.d.Logf("nudge rig=%s seat=%s status=%d ok=%t", rig, st.ID, status, err == nil)
	return status, err
}

func oneLine(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	return brief.Truncate(t, 3900)
}

func (s *Server) refreshMailbox(ctx context.Context, rig string, st store.Seat) store.Seat {
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		return st
	}
	for _, x := range list {
		if x.ID != st.SessionID || x.AgentSessionID == "" || x.Dormant {
			continue
		}
		if mb := s.mailboxFor(ctx, x.AgentSessionID); mb != "" && mb != st.Mailbox {
			s.setSeat(rig, st.ID, func(y *store.Seat) { y.AgentSessionID, y.Mailbox = x.AgentSessionID, mb })
			st.AgentSessionID, st.Mailbox = x.AgentSessionID, mb
		}
	}
	return st
}

func (s *Server) readText(w http.ResponseWriter, r *http.Request, v any, text *string) bool {
	if !readJSON(w, r, v) {
		return false
	}
	if strings.TrimSpace(*text) == "" || len(*text) > maxTextSize {
		writeErr(w, http.StatusBadRequest, "text must have 1 to 16384 bytes")
		return false
	}
	return true
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	rig, ok := s.d.Store.Get(r.PathValue("name"))
	if !ok {
		writeErr(w, http.StatusNotFound, "rig not found")
		return
	}
	var req struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if !s.readText(w, r, &req, &req.Text) {
		return
	}
	st, code, msg := resolveSeat(rig, req.To)
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	if code, msg = sendRefusal(rig, st); code != 0 {
		writeErr(w, code, msg)
		return
	}
	d := s.deliver(r.Context(), rig, st, req.Text)
	if !d.ok() {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "no delivery path worked", "delivery": d})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": st.Address, "delivery": d})
}

func sendRefusal(rig store.Rig, st store.Seat) (int, string) {
	switch {
	case st.Host != "":
		return http.StatusConflict, "seat is a mesh task member; it takes no messages"
	case st.Held && live(st.Status):
		return http.StatusConflict, errHeld
	case st.Asleep && live(st.Status):
		return http.StatusConflict, "seat is asleep: run rig restore " + rig.Name
	case !runnable(st):
		return http.StatusConflict, "seat is not running"
	}
	return 0, ""
}

func (s *Server) handleBroadcast(w http.ResponseWriter, r *http.Request) {
	rig, ok := s.d.Store.Get(r.PathValue("name"))
	if !ok {
		writeErr(w, http.StatusNotFound, "rig not found")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if !s.readText(w, r, &req, &req.Text) {
		return
	}
	var results []delivery
	sent := false
	for _, st := range rig.Seats {
		d, listed := s.broadcastOne(r.Context(), rig, st, req.Text)
		if !listed {
			continue
		}
		sent = sent || d.ok()
		results = append(results, d)
	}
	if len(results) == 0 {
		writeErr(w, http.StatusConflict, "rig has no running seat")
		return
	}
	status := http.StatusOK
	if !sent {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{"ok": sent, "results": results})
}

func (s *Server) broadcastOne(ctx context.Context, rig store.Rig, st store.Seat, text string) (d delivery, listed bool) {
	if st.SessionID != "" && live(st.Status) {
		if st.Held {
			return delivery{Seat: st.ID, Error: errHeld}, true
		}
		if st.Asleep {
			return delivery{Seat: st.ID, Error: errAsleep}, true
		}
	}
	if !runnable(st) {
		return delivery{}, false
	}
	return s.deliver(ctx, rig, st, text), true
}

func (s *Server) newSwarm(ctx context.Context, rig store.Rig) string {
	if s.d.Mail == nil {
		return ""
	}
	host, err := s.mailHost(ctx)
	if err != nil {
		s.d.Logf("swarm: %v", err)
		return ""
	}
	out, status, err := s.d.Mail.Op(ctx, "swarm", "create", map[string]any{
		"goal": "rig:" + rig.Name + " " + rig.Goal, "created_by": "openrig", "auto_start": false,
		"max_per_host": maxPerHostLimit,
	})
	id := nested(out, "swarm", "id")
	if err != nil || status != http.StatusOK || id == "" {
		s.d.Logf("swarm create failed (HTTP %d): %v", status, err)
		return ""
	}
	claim, _, _ := s.d.Mail.Op(ctx, "swarm", "claim", map[string]any{"swarm": id, "host": host, "os": osName(), "worker": "openrig"})
	if plan := nested(claim, "task", "id"); plan != "" {
		_, _, _ = s.d.Mail.Op(ctx, "swarm", "done", map[string]any{
			"task": plan, "worker": "openrig", "ok": true, "result": fmt.Sprintf("rig %s has %d seats", rig.Name, len(rig.Seats)),
		})
	}
	return id
}

const maxPerHostLimit = 64

func nested(m map[string]any, k1, k2 string) string {
	inner, _ := m[k1].(map[string]any)
	v, _ := inner[k2].(string)
	return v
}

func (s *Server) swarmOf(ctx context.Context, name string, create bool, stale string) (string, int, string) {
	rig, ok := s.d.Store.Get(name)
	if !ok {
		return "", http.StatusNotFound, "rig not found"
	}
	if !swarmStale(rig.Swarm, stale) {
		return rig.Swarm, 0, ""
	}
	if !create {
		return "", http.StatusServiceUnavailable, "mailbox swarm is not available"
	}
	s.swarmMu.Lock()
	defer s.swarmMu.Unlock()
	if rig, ok = s.d.Store.Get(name); !ok {
		return "", http.StatusNotFound, "rig not found"
	}
	if !swarmStale(rig.Swarm, stale) {
		return rig.Swarm, 0, ""
	}
	id := s.newSwarm(ctx, rig)
	if id == "" {
		return "", http.StatusServiceUnavailable, "mailbox swarm is not available"
	}
	_, _ = s.d.Store.Update(name, func(x *store.Rig) {
		if swarmStale(x.Swarm, stale) {
			x.Swarm = id
		}
	})
	return id, 0, ""
}

func swarmStale(cur, stale string) bool {
	return cur == "" || cur == stale
}

func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	id, code, msg := s.swarmOf(r.Context(), r.PathValue("name"), false, "")
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	s.queueCall(r.Context(), w, "tasks", map[string]any{"swarm": id})
}

func (s *Server) addTask(ctx context.Context, name, swarm string, task map[string]any) (map[string]any, int, error) {
	for attempt := 0; ; attempt++ {
		task["swarm"] = swarm
		out, status, err := s.d.Mail.Op(ctx, "swarm", "task", task)
		if err != nil || status != http.StatusConflict || out["error"] != "swarm_closed" || attempt > 0 {
			if err == nil && status == http.StatusOK {
				_, _, _ = s.d.Mail.Op(ctx, "swarm", "start", map[string]any{"swarm": swarm})
			}
			return out, status, err
		}
		next, code, msg := s.swarmOf(ctx, name, true, swarm)
		if code != 0 {
			return map[string]any{"ok": false, "error": msg}, code, nil
		}
		swarm = next
	}
}

func (s *Server) queueCall(ctx context.Context, w http.ResponseWriter, op string, req map[string]any) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", op, req)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, status, out)
}

type queueReq struct {
	Op         string   `json:"op"`
	Seat       string   `json:"seat"`
	Task       string   `json:"task"`
	Title      string   `json:"title"`
	Brief      string   `json:"brief"`
	WriteScope string   `json:"write_scope"`
	After      []string `json:"after"`
	Result     string   `json:"result"`
	Reason     string   `json:"reason"`
	To         string   `json:"to"`
	Note       string   `json:"note"`
	Text       string   `json:"text"`
}

func splitTaskRef(ref string) (id, host string, ok bool) {
	id = ref
	if i := strings.LastIndex(ref, "@"); i >= 0 {
		id, host = ref[:i], strings.ToLower(ref[i+1:])
		if !validRef(host, "abcdefghijklmnopqrstuvwxyz0123456789_-", 63) {
			return "", "", false
		}
	}
	if !validRef(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:-", 128) {
		return "", "", false
	}
	return id, host, true
}

func validRef(s, set string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune(set, c) {
			return false
		}
	}
	return true
}

const blockLease = 24 * time.Hour

const claimLease = 4 * time.Hour

func (s *Server) handleQueueOp(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var q queueReq
	if !readJSON(w, r, &q) {
		return
	}
	run, known := queueOps[q.Op]
	if !known {
		writeErr(w, http.StatusBadRequest, "op must be create, claim, complete, block, heartbeat, handoff, unclaim or reply")
		return
	}
	rig, ok := s.d.Store.Get(name)
	if !ok {
		writeErr(w, http.StatusNotFound, "rig not found")
		return
	}
	taskHost, ok := s.queueSeat(w, rig, &q)
	if !ok {
		return
	}
	if q.Op == "reply" {
		run(s, &queueJob{ctx: r.Context(), w: w, rig: rig, q: q})
		return
	}
	swarm, code, msg := s.swarmOf(r.Context(), name, true, "")
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	if !s.queueTask(r.Context(), w, q, swarm, taskHost) {
		return
	}
	run(s, &queueJob{ctx: r.Context(), w: w, rig: rig, swarm: swarm, q: q})
}

type queueJob struct {
	ctx   context.Context
	w     http.ResponseWriter
	rig   store.Rig
	swarm string
	q     queueReq
}

var queueOps = map[string]func(*Server, *queueJob){
	"create":    (*Server).queueCreate,
	"claim":     (*Server).queueClaim,
	"complete":  (*Server).queueComplete,
	"block":     (*Server).queueBlock,
	"heartbeat": (*Server).queueHeartbeat,
	"handoff":   (*Server).queueHandoff,
	"unclaim":   (*Server).queueUnclaim,
	"reply":     (*Server).queueReply,
}

func (s *Server) queueSeat(w http.ResponseWriter, rig store.Rig, q *queueReq) (taskHost string, ok bool) {
	if q.Op == "create" {
		return "", true
	}
	if q.Seat == "" {
		writeErr(w, http.StatusBadRequest, "seat is required")
		return "", false
	}
	st, code, msg := resolveSeat(rig, q.Seat)
	if code != 0 {
		writeErr(w, code, msg)
		return "", false
	}
	if st.Host != "" {
		writeErr(w, http.StatusConflict, "seat is a mesh task member; it takes no queue task")
		return "", false
	}
	q.Seat = st.ID
	if q.Op == "claim" || q.Op == "reply" {
		return "", true
	}
	id, host, valid := splitTaskRef(q.Task)
	if !valid {
		writeErr(w, http.StatusBadRequest, "invalid_id")
		return "", false
	}
	q.Task = id
	return host, true
}

func (s *Server) queueTask(ctx context.Context, w http.ResponseWriter, q queueReq, swarm, taskHost string) bool {
	if q.Op == "create" || q.Op == "claim" || q.Op == "reply" {
		return true
	}
	if !strings.HasPrefix(q.Task, swarm+".") {
		writeErr(w, http.StatusBadRequest, "task is not in this rig queue")
		return false
	}
	if taskHost == "" {
		return true
	}
	mine, err := s.mailHost(ctx)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return false
	}
	if !strings.EqualFold(taskHost, mine) {
		writeErr(w, http.StatusConflict, "not_owner")
		return false
	}
	return true
}

func (s *Server) queueCreate(c *queueJob) {
	title, text := brief.Clean(c.q.Title), brief.Clean(c.q.Brief)
	if strings.TrimSpace(text) == "" {
		text = title
	}
	out, status, err := s.addTask(c.ctx, c.rig.Name, c.swarm, map[string]any{"title": title, "brief": text, "write_scope": c.q.WriteScope, "after": nonNil(c.q.After)})
	s.answerWrite(c.w, c.rig.Name, "task", out, status, err)
}

func (s *Server) queueReply(c *queueJob) {
	text := brief.Truncate(brief.Clean(c.q.Text), maxReplyText)
	if strings.TrimSpace(text) == "" {
		writeErr(c.w, http.StatusBadRequest, "text is required")
		return
	}
	var n int
	_, err := s.d.Store.Update(c.rig.Name, func(x *store.Rig) {
		x.Replies = append(x.Replies, store.Reply{Seat: c.q.Seat, Text: text, At: s.d.Now().UTC()})
		if over := len(x.Replies) - maxReplies; over > 0 {
			x.Replies = append([]store.Reply(nil), x.Replies[over:]...)
		}
		n = len(x.Replies)
	})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(c.w, http.StatusNotFound, "rig not found")
		return
	}
	if err != nil {
		s.d.Logf("reply store for %s/%s: %v", c.rig.Name, c.q.Seat, err)
		writeErr(c.w, http.StatusInternalServerError, "reply was not saved")
		return
	}
	writeJSON(c.w, http.StatusOK, map[string]any{"ok": true, "replies": n})
}

func (s *Server) queueClaim(c *queueJob) {
	host, err := s.mailHost(c.ctx)
	if err != nil {
		writeErr(c.w, http.StatusServiceUnavailable, err.Error())
		return
	}
	held, listed := s.heldTask(c.ctx, c.swarm, c.q.Seat)
	if !listed {
		writeErr(c.w, http.StatusServiceUnavailable, "task list is not available")
		return
	}
	if held != "" {
		writeJSON(c.w, http.StatusConflict, map[string]any{"ok": false, "error": "seat_holds_task", "task": held})
		return
	}
	s.queueWrite(c.ctx, c.w, c.rig.Name, "claim", map[string]any{"swarm": c.swarm, "host": host, "os": osName(), "worker": c.q.Seat, "lease_ms": claimLease.Milliseconds()})
}

func (s *Server) queueHeartbeat(c *queueJob) {
	lease := claimLease
	for _, b := range c.rig.Blocks {
		if b.Task == c.q.Task && b.Seat == c.q.Seat {
			lease = blockLease
		}
	}
	s.queueCall(c.ctx, c.w, "heartbeat", map[string]any{"task": c.q.Task, "worker": c.q.Seat, "lease_ms": lease.Milliseconds()})
}

func (s *Server) queueComplete(c *queueJob) {
	s.queueWrite(c.ctx, c.w, c.rig.Name, "done", map[string]any{"task": c.q.Task, "worker": c.q.Seat, "ok": true, "result": c.q.Result})
}

func (s *Server) queueBlock(c *queueJob) { s.block(c.ctx, c.w, c.rig, c.q) }

func (s *Server) queueUnclaim(c *queueJob) { s.unclaim(c.ctx, c.w, c.rig.Name, c.q) }

func (s *Server) queueHandoff(c *queueJob) { s.handoff(c.ctx, c.w, c.rig.Name, c.swarm, c.q) }

func (s *Server) block(ctx context.Context, w http.ResponseWriter, rig store.Rig, q queueReq) {
	name := rig.Name
	out, status, err := s.d.Mail.Op(ctx, "swarm", "heartbeat", map[string]any{
		"task": q.Task, "worker": q.Seat, "lease_ms": blockLease.Milliseconds(),
	})
	if err == nil && status == http.StatusOK {
		if out == nil {
			out = map[string]any{}
		}
		b := store.Block{Task: q.Task, Seat: q.Seat, Reason: brief.Truncate(brief.Clean(q.Reason), 500), At: s.d.Now().UTC()}
		_, _ = s.d.Store.Update(name, func(x *store.Rig) {
			kept := x.Blocks[:0]
			for _, o := range x.Blocks {
				if o.Task != q.Task {
					kept = append(kept, o)
				}
			}
			x.Blocks = append(kept, b)
		})
		out["blocked"] = true
		out["notified"] = s.noticeBlock(ctx, rig, b)
	}
	s.answerWrite(w, name, "block", out, status, err)
}

func (s *Server) noticeBlock(ctx context.Context, rig store.Rig, b store.Block) []string {
	notified := []string{}
	text := fmt.Sprintf("Seat %s blocked task %s: %s", b.Seat, b.Task, b.Reason)
	sent := map[string]bool{}
	for _, e := range rig.Edges {
		if e.Kind != spec.EscalatesTo || e.From != b.Seat || sent[e.To] {
			continue
		}
		sent[e.To] = true
		target, code, _ := resolveSeat(rig, e.To)
		if code != 0 || target.ID == b.Seat || target.Host != "" || !runnable(target) {
			continue
		}
		if s.deliver(ctx, rig, target, text).ok() {
			notified = append(notified, target.ID)
		}
	}
	return notified
}

func (s *Server) heldTask(ctx context.Context, swarm, seat string) (id string, listed bool) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", "tasks", map[string]any{"swarm": swarm})
	if err != nil || status != http.StatusOK {
		return "", false
	}
	rows, _ := out["tasks"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if row["status"] == "claimed" && row["claimed_by"] == seat {
			return fmt.Sprint(row["id"]), true
		}
	}
	return "", true
}

func (s *Server) unclaim(ctx context.Context, w http.ResponseWriter, name string, q queueReq) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", "done", map[string]any{
		"task": q.Task, "worker": q.Seat, "ok": false, "result": "unclaimed by " + q.Seat,
	})
	if err == nil && status == http.StatusOK {
		s.clearBlock(name, q.Task)
	}
	s.answerWrite(w, name, "unclaim", out, status, err)
}

func (s *Server) clearBlock(rig, task string) {
	r, ok := s.d.Store.Get(rig)
	if !ok {
		return
	}
	found := false
	for _, o := range r.Blocks {
		found = found || o.Task == task
	}
	if !found {
		return
	}
	_, _ = s.d.Store.Update(rig, func(x *store.Rig) {
		kept := x.Blocks[:0]
		for _, o := range x.Blocks {
			if o.Task != task {
				kept = append(kept, o)
			}
		}
		x.Blocks = kept
	})
}

func nonNil(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

func (s *Server) queueWrite(ctx context.Context, w http.ResponseWriter, rig, op string, req map[string]any) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", op, req)
	if err == nil && status == http.StatusOK && op == "done" && req["ok"] == true {
		s.clearBlock(rig, fmt.Sprint(req["task"]))
	}
	if err == nil && status == http.StatusOK && op == "claim" {
		if id := nested(out, "task", "id"); id != "" {
			s.clearBlock(rig, id)
		}
	}
	s.answerWrite(w, rig, op, out, status, err)
}

func (s *Server) answerWrite(w http.ResponseWriter, rig, op string, out map[string]any, status int, err error) {
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if status == http.StatusOK {
		s.emit("queue.change", rig, "", op)
	}
	writeJSON(w, status, out)
}

func (s *Server) dependents(ctx context.Context, swarm, task string) ([]string, map[string]any, int, error) {
	out, status, err := s.d.Mail.Op(ctx, "swarm", "tasks", map[string]any{"swarm": swarm})
	if err != nil || status != http.StatusOK {
		return nil, nil, status, err
	}
	var ids []string
	var orig map[string]any
	rows, _ := out["tasks"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if row["id"] == task {
			orig = row
		}
		deps, _ := row["depends_on"].([]any)
		for _, d := range deps {
			if d == task && row["status"] == "open" {
				ids = append(ids, fmt.Sprint(row["id"]))
			}
		}
	}
	return ids, orig, status, nil
}

const maxMailText = 32 << 10

const handoffCut = "[cut: the old brief did not fit in 32 KiB]"

func handoffBrief(note, old string) string {
	if strings.TrimSpace(old) == "" {
		return brief.Truncate(note, maxMailText)
	}
	if len(note)+2+len(old) <= maxMailText {
		return note + "\n\n" + old
	}
	room := maxMailText - len(note) - 3 - len(handoffCut)
	if room < 0 {
		note, room = brief.Truncate(note, maxMailText-3-len(handoffCut)), 0
	}
	return note + "\n\n" + brief.Truncate(old, room) + "\n" + handoffCut
}

func (s *Server) handoff(ctx context.Context, w http.ResponseWriter, name, swarm string, q queueReq) {
	rig, _ := s.d.Store.Get(name)
	target, ok := handoffTarget(w, rig, q.To)
	if !ok {
		return
	}
	orig, ok := s.handoffOrig(ctx, w, swarm, q.Task)
	if !ok {
		return
	}
	title, note, fbrief, fscope := handoffPlan(q, target, orig)
	done, status, err := s.d.Mail.Op(ctx, "swarm", "done", map[string]any{
		"task": q.Task, "worker": q.Seat, "ok": true, "result": "handed off to " + target.ID + ": " + note,
	})
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if status != http.StatusOK {
		writeJSON(w, status, done)
		return
	}
	s.clearBlock(name, q.Task)
	next, status, err := s.addTask(ctx, name, swarm, map[string]any{"title": title, "brief": fbrief, "write_scope": fscope, "after": []string{}})
	s.emit("queue.change", name, "", "handoff")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "completed": done, "created": nil, "error": err.Error()})
		return
	}
	resp := map[string]any{"ok": status == http.StatusOK, "completed": done, "created": next}
	if status == http.StatusOK {
		resp["delivery"] = s.deliver(ctx, rig, target, "Task handed off to you: "+title+"\n"+note)
	}
	writeJSON(w, status, resp)
}

func handoffTarget(w http.ResponseWriter, rig store.Rig, to string) (store.Seat, bool) {
	target, code, msg := resolveSeat(rig, to)
	if code != 0 {
		writeErr(w, code, msg)
		return target, false
	}
	if target.Host != "" {
		writeErr(w, http.StatusConflict, "seat is a mesh task member; it takes no handoff")
		return target, false
	}
	if target.Held && live(target.Status) {
		writeErr(w, http.StatusConflict, errHeld)
		return target, false
	}
	return target, true
}

func (s *Server) handoffOrig(ctx context.Context, w http.ResponseWriter, swarm, task string) (map[string]any, bool) {
	deps, orig, status, err := s.dependents(ctx, swarm, task)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return nil, false
	}
	if status != http.StatusOK {
		writeJSON(w, status, map[string]any{"ok": false, "error": "tasks_unavailable"})
		return nil, false
	}
	if len(deps) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok": false, "error": "has_dependents", "dependents": deps,
			"message": "other tasks wait for this task; complete it instead of a handoff",
		})
		return nil, false
	}
	return orig, true
}

func handoffPlan(q queueReq, target store.Seat, orig map[string]any) (title, note, fbrief, fscope string) {
	note = brief.Clean(q.Note)
	if strings.TrimSpace(note) == "" {
		note = "handoff from " + brief.Clean(q.Seat)
	}
	title = brief.Clean("handoff to " + target.ID + ": " + q.Task)
	var old string
	if orig != nil {
		old, _ = orig["brief"].(string)
		fscope, _ = orig["write_scope"].(string)
	}
	return title, note, handoffBrief(note, brief.Clean(old)), fscope
}
