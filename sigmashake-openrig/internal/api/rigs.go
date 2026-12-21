package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/datadir"
	"sigmashake-openrig/internal/seat"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

type Outcome struct {
	//goperf:ignore GP001 the serialized field order is fixed
	Seat       string `json:"seat"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	Relaunched bool   `json:"relaunched,omitempty"`
}

func live(st string) bool { return st == store.Starting || st == store.Ready }

const stopStep = 15 * time.Second

func (s *Server) opContext(r *http.Request, n int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), s.opLimit(n))
}

func (s *Server) opLimit(n int) time.Duration {
	return time.Duration(n)*(4*s.d.ReadyTimeout+40*time.Second) + 30*time.Second
}

func cleanupContext(ctx context.Context, n int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), time.Duration(n+1)*stopStep)
}

func sessionSeats(members []spec.Member) int {
	n := 0
	for _, m := range members {
		if m.Host == "" {
			n++
		}
	}
	return n
}

func (s *Server) capError(skip string, extra int, sessions map[string]seat.Session) string {
	total := 0
	for _, rig := range s.d.Store.List() {
		if rig.Name != skip {
			total += rigSessionCount(rig, sessions)
		}
	}
	if total+extra > s.d.MaxTotalSeats {
		return fmt.Sprintf("seat limit reached: %d live seats and %d more would pass OPENRIG_MAX_TOTAL_SEATS=%d", total, extra, s.d.MaxTotalSeats)
	}
	return ""
}

func rigSessionCount(rig store.Rig, sessions map[string]seat.Session) int {
	n := 0
	for _, st := range rig.Seats {
		if st.Host == "" {
			n += seatSessionCount(st, sessions)
		}
	}
	return n
}

func seatSessionCount(st store.Seat, sessions map[string]seat.Session) int {
	n := 0
	if st.Unreaped {
		n++
	}
	switch {
	case live(st.Status):
		n++
	case st.SessionID == "":
	case sessions == nil:
		n++
	default:
		if x, ok := sessions[st.SessionID]; ok && !x.Dormant {
			n++
		}
	}
	return n
}

func holdsSession(rig store.Rig, sessions map[string]seat.Session) bool {
	for _, st := range rig.Seats {
		if st.Host != "" {
			continue
		}
		if st.Unreaped {
			return true
		}
		if st.SessionID == "" {
			continue
		}
		if x, ok := sessions[st.SessionID]; ok && !x.Dormant {
			return true
		}
	}
	return false
}

var ownerRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (s *Server) handleUp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Spec  json.RawMessage `json:"spec"`
		Goal  string          `json:"goal"`
		Owner string          `json:"owner"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Owner != "" && !ownerRe.MatchString(req.Owner) {
		writeErr(w, http.StatusBadRequest, "owner must match [A-Za-z0-9_-]{1,128}")
		return
	}
	sp, culture, err := s.decodeUp(req.Spec, req.Goal)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := r.Context().Err(); err != nil {
		s.d.Logf("up %s: client left while waiting for the lock (%v); no seat started", sp.Name, err)
		return
	}
	old, exists := s.d.Store.Get(sp.Name)
	if !s.upAllowed(w, r, sp, old, exists) {
		return
	}
	s.cancelSwarm(r.Context(), old.Swarm)
	fresh := newRig(sp, s.d.Now())
	fresh.Owner = req.Owner
	if err := s.d.Store.Put(fresh); err != nil {
		writeErr(w, http.StatusInternalServerError, "state write failed: "+err.Error())
		return
	}
	order, _ := sp.LaunchOrder()
	ctx, cancel := s.opContext(r, len(order))
	defer cancel()
	outcomes := s.launchSeats(ctx, sp, order, r.URL.Query().Get("keep") == "1", true, culture)
	s.finishUp(ctx, sp.Name)
	cur, _ := s.d.Store.Get(sp.Name)
	writeRig(w, http.StatusCreated, cur, outcomes)
}

func (s *Server) decodeUp(raw json.RawMessage, goal string) (spec.RigSpec, string, error) {
	sp, err := spec.Decode(bytes.NewReader(raw))
	if err != nil {
		return sp, "", err
	}
	if goal != "" {
		sp.Goal = goal
	}
	if err := sp.Validate(s.d.MaxSeats); err != nil {
		return sp, "", err
	}
	culture, err := brief.ReadCulture(sp.CultureFile)
	if err != nil {
		return sp, "", err
	}
	return sp, culture, s.checkCLI(sp)
}

func (s *Server) upAllowed(w http.ResponseWriter, r *http.Request, sp spec.RigSpec, old store.Rig, exists bool) bool {
	if s.sessionsOff(r.Context()) {
		s.d.Logf("up %s: refused, %s%s", sp.Name, datadir.SessionsOffText, sessionLogPart(r.Context()))
		writeSessionsOff(w)
		return false
	}
	if exists && old.Status != "down" {
		writeErr(w, http.StatusConflict, "rig is "+old.Status+"; run down first or restore it")
		return false
	}
	sessions, lerr := s.sessionMap(r.Context())
	if err := r.Context().Err(); err != nil {
		s.d.Logf("up %s: client left during the session list; no seat started", sp.Name)
		return false
	}
	if lerr != nil {
		s.d.Logf("up %s: session list failed, the cap counts every session seat: %v", sp.Name, lerr)
	}
	if oldHoldsSessions(old, exists, lerr, sessions) {
		writeErr(w, http.StatusConflict, "rig has seats that ssg serve still holds: run rig down "+sp.Name+" first, or rig restore "+sp.Name)
		return false
	}
	if msg := s.capError(sp.Name, sessionSeats(sp.Members()), sessions); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return false
	}
	return true
}

func oldHoldsSessions(old store.Rig, exists bool, lerr error, sessions map[string]seat.Session) bool {
	return exists && !old.Down && (lerr != nil || holdsSession(old, sessions))
}

func newRig(sp spec.RigSpec, now time.Time) store.Rig {
	rig := store.Rig{
		Name: sp.Name, Goal: sp.Goal, CreatedAt: now.UTC(), Edges: sp.Edges, Spec: sp,
	}
	for _, m := range sp.Members() {
		rig.Seats = append(rig.Seats, store.Seat{ID: m.ID, Address: spec.Address(m.ID, sp.Name), Agent: m.Agent, Model: m.Model, Status: store.Starting, Host: m.Host})
	}
	return rig
}

func writeRig(w http.ResponseWriter, okStatus int, cur store.Rig, outcomes []Outcome) {
	status := okStatus
	if failed(outcomes) {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{"rig": publicRig(cur), "outcomes": outcomes})
}

const (
	scopedHint = "In a scoped worktree run: git sparse-checkout add .claude && wt widen sigmashake-openrig sigmashake-agent-os"
	rootHint   = "Use the repo root as the rig cwd."
)

func cwdHint(cwd string) string {
	f, err := os.Open(filepath.Join(cwd, "package.json"))
	if err != nil {
		return rootHint
	}
	defer f.Close()
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(&pkg) != nil {
		return rootHint
	}
	if _, ok := pkg.Scripts["openrig:cli"]; ok {
		return scopedHint
	}
	return rootHint
}

const widenHint = "The charter %s links into %s, which this worktree does not hold: run wt widen %s"

var projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func danglingProject(cwd, charter string) string {
	target, ok := linkTarget(charter)
	if !ok {
		return ""
	}
	top := topProject(cwd, target)
	if top == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Dir(target)); !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	return top
}

func linkTarget(charter string) (string, bool) {
	fi, err := os.Lstat(charter)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	target, err := os.Readlink(charter)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(charter), target)
	}
	return filepath.Clean(target), true
}

func topProject(cwd, target string) string {
	rel, err := filepath.Rel(cwd, target)
	if err != nil {
		return ""
	}
	top, _, nested := strings.Cut(filepath.ToSlash(rel), "/")
	if !nested || top == "" || top == "." || top == ".." {
		return ""
	}
	if !projectName.MatchString(top) {
		return ""
	}
	return top
}

func (s *Server) checkCLI(sp spec.RigSpec) error {
	err := s.cliProblem(sp)
	if err == nil {
		return nil
	}
	return errors.New(brief.Clean(err.Error()))
}

func (s *Server) cliProblem(sp spec.RigSpec) error {
	seenCwd, seenCharter := map[string]bool{}, map[string]bool{}
	for _, m := range sp.Members() {
		if err := s.memberProblem(sp, m, seenCwd, seenCharter); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) memberProblem(sp spec.RigSpec, m spec.Member, seenCwd, seenCharter map[string]bool) error {
	if m.Host != "" {
		return nil
	}
	cwd := cmp.Or(m.Cwd, sp.Cwd, s.d.DefaultCwd)
	if cwd == "" {
		return nil
	}
	if !seenCwd[cwd] {
		seenCwd[cwd] = true
		if !s.cliExists(filepath.Join(cwd, "sigmashake-openrig", "src", "cli.ts")) {
			return fmt.Errorf("the seat cwd %s has no sigmashake-openrig/src/cli.ts, so no seat can run the queue commands. %s", cwd, cwdHint(cwd))
		}
	}
	charter := filepath.Join(cwd, ".claude", "agents", m.Agent+".md")
	if seenCharter[charter] {
		return nil
	}
	seenCharter[charter] = true
	if s.cliExists(charter) {
		return nil
	}
	return fmt.Errorf("the charter %s of seat %s is missing or is a dangling link, so the seat cannot read it. %s", charter, m.ID, charterHint(cwd, charter))
}

func charterHint(cwd, charter string) string {
	if project := danglingProject(cwd, charter); project != "" {
		return fmt.Sprintf(widenHint, charter, project, project)
	}
	return cwdHint(cwd)
}

func failed(o []Outcome) bool {
	for _, x := range o {
		if !x.OK {
			return true
		}
	}
	return false
}

func (s *Server) finishUp(ctx context.Context, name string) {
	rig, _ := s.d.Store.Get(name)
	if rig.Status == "down" {
		return
	}
	if rig.Swarm == "" {
		s.swarmOf(ctx, name, true, "")
	}
	if s.d.Board != nil {
		if err := s.d.Board.Post(ctx, "claim", "rig:"+name+" up", "rig:"+name, []string{"rig:" + name}); err != nil {
			s.d.Logf("board claim: %v", err)
		}
	}
	s.emit("rig.up", name, "", rig.Status)
}

func (s *Server) launchSeats(ctx context.Context, sp spec.RigSpec, ids []string, keep, markDown bool, culture string) []Outcome {
	byID, pod := indexMembers(sp)
	graph := s.d.AgentOS.Context(ctx, sp.Goal)
	var out []Outcome
	var started []string
	for i, id := range ids {
		sessionID, err := s.startSeat(ctx, sp, byID[id], pod[id], brief.Input{Context: graph, ContextSource: "agent-os", Culture: culture})
		if err == nil {
			started = append(started, id)
			out = append(out, Outcome{Seat: id, OK: true})
			continue
		}
		f := launchFailure{
			sp: sp, ids: ids, started: started, id: id, host: byID[id].Host,
			sessionID: sessionID, err: err, keep: keep, markDown: markDown,
		}
		return append(out, s.failLaunch(ctx, f, i)...)
	}
	return out
}

func indexMembers(sp spec.RigSpec) (map[string]spec.Member, map[string]string) {
	byID := map[string]spec.Member{}
	pod := map[string]string{}
	for _, p := range sp.Pods {
		for _, m := range p.Members {
			byID[m.ID], pod[m.ID] = m, p.ID
		}
	}
	return byID, pod
}

type launchFailure struct {
	sp        spec.RigSpec
	ids       []string
	started   []string
	id        string
	host      string
	sessionID string
	err       error
	keep      bool
	markDown  bool
}

func (s *Server) failLaunch(ctx context.Context, f launchFailure, i int) []Outcome {
	name := f.sp.Name
	cctx, cancel := cleanupContext(ctx, len(f.ids))
	defer cancel()
	clean := !f.keep || len(f.started) == 0
	reapClean, reaped, unreaped := s.reapFailedSeat(ctx, cctx, f)
	clean = clean && reapClean
	s.setSeat(name, f.id, func(st *store.Seat) {
		st.Status, st.Error = store.Failed, f.err.Error()
		if reaped {
			st.Unreaped = unreaped
		}
	})
	out := []Outcome{{Seat: f.id, OK: false, Error: f.err.Error()}}
	out = append(out, s.markNotLaunched(name, f.ids[i+1:])...)
	if !f.keep {
		if bad := s.stopSeats(cctx, name, f.started); len(bad) > 0 {
			clean = false
		}
	}
	if clean && f.markDown {
		_, _ = s.d.Store.Update(name, func(x *store.Rig) { x.Down = true })
	}
	return out
}

func (s *Server) reapFailedSeat(ctx, cctx context.Context, f launchFailure) (clean, reaped, unreaped bool) {
	switch {
	case f.sessionID != "":
		return len(s.stopSeats(cctx, f.sp.Name, []string{f.id})) == 0, false, false
	case f.host == "":
		title := "rig:" + f.sp.Name + "/" + f.id
		unreaped = !s.cancelCreate(ctx, f.err, title)
		if !s.reapOrphan(ctx, f.sp.Name, title) {
			unreaped = true
		}
		return !unreaped, true, unreaped
	}
	return true, false, false
}

func (s *Server) markNotLaunched(rig string, rest []string) []Outcome {
	var out []Outcome
	if len(rest) > 0 {
		out = make([]Outcome, 0, len(rest))
	}
	for _, id := range rest {
		s.setSeat(rig, id, func(st *store.Seat) { st.Status, st.Error = store.Failed, "not launched: an earlier seat failed" })
		out = append(out, Outcome{Seat: id, OK: false, Error: "not launched"})
	}
	return out
}

func seatInput(sp spec.RigSpec, m spec.Member, podID string, base brief.Input) brief.Input {
	in := base
	in.Rig, in.Seat, in.Pod, in.Agent, in.Model, in.Effort, in.Goal = sp.Name, m.ID, podID, m.Agent, m.Model, m.Effort, sp.Goal
	in.TaskMode = m.Host != ""
	if m.Role != "" || m.Worktree != nil {
		in.Role = m.EffectiveRole()
	}
	for _, st := range m.Startup {
		in.Startup = append(in.Startup, st.Text)
	}
	for _, e := range sp.Edges {
		addEdge(&in, e, m.ID, sp.Name)
	}
	return in
}

func addEdge(in *brief.Input, e spec.Edge, id, rig string) {
	switch {
	case e.From == id:
		addOutEdge(in, e.Kind, spec.Address(e.To, rig))
	case e.Kind == spec.CollaboratesWith && e.To == id:
		in.Collaborators = append(in.Collaborators, spec.Address(e.From, rig))
	}
}

func addOutEdge(in *brief.Input, kind, other string) {
	switch kind {
	case spec.DelegatesTo:
		in.Delegates = append(in.Delegates, other)
	case spec.EscalatesTo:
		in.Escalates = append(in.Escalates, other)
	case spec.CanObserve:
		in.Observes = append(in.Observes, other)
	case spec.CollaboratesWith:
		in.Collaborators = append(in.Collaborators, other)
	}
}

func (s *Server) seatScope(ctx context.Context, sp spec.RigSpec, m spec.Member, in *brief.Input) (string, map[string]string, error) {
	cwd := m.Cwd
	if cwd == "" {
		cwd = sp.Cwd
	}
	if cwd == "" {
		cwd = s.d.DefaultCwd
	}
	if m.Worktree == nil {
		s.linkNodeModules(sp.Name, m, cwd)
		return cwd, nil, nil
	}
	sc, err := s.seatWorktree(ctx, sp, m)
	if err != nil {
		return "", nil, err
	}
	s.linkNodeModules(sp.Name, m, sc.Cwd)
	in.Worktree, in.Branch, in.TmpDir = sc.Cwd, sc.Branch, sc.Env["TMPDIR"]
	return sc.Cwd, sc.Env, nil
}

func modelShown(m spec.Member, launchedModel string) *bool {
	if m.Model == "" {
		return nil
	}
	applied := launchedModel == m.Model
	return &applied
}

func (s *Server) noteModelNotApplied(sp spec.RigSpec, m spec.Member) {
	s.d.Logf("seat %s: model %q was not applied by serve", spec.Address(m.ID, sp.Name), m.Model)
	s.emit("rig.event", sp.Name, m.ID, "model not applied by serve")
}

func (s *Server) noteSettingNotApplied(sp spec.RigSpec, m spec.Member, text string) {
	s.d.Logf("seat %s: %s", spec.Address(m.ID, sp.Name), text)
	s.emit("rig.event", sp.Name, m.ID, text)
}

func (s *Server) startSeat(ctx context.Context, sp spec.RigSpec, m spec.Member, podID string, base brief.Input) (string, error) {
	in := seatInput(sp, m, podID, base)
	cwd, env, err := s.seatScope(ctx, sp, m, &in)
	if err != nil {
		return "", err
	}
	prompt := brief.Build(in)
	if m.Host != "" {
		return "", s.startTask(ctx, sp.Name, m, cwd, prompt)
	}
	title := "rig:" + sp.Name + "/" + m.ID
	launched, err := s.launchSeat(ctx, title, prompt, cwd, m.Model, env)
	if err != nil {
		return "", err
	}
	sessionID := launched.ID
	shown := modelShown(m, launched.Model)
	s.setSeat(sp.Name, m.ID, func(st *store.Seat) {
		st.SessionID, st.Error, st.ModelApplied, st.Asleep = sessionID, "", shown, false
		st.Role, st.Worktree = in.Role, in.Worktree
		st.BriefFile = launched.BriefPath
	})
	if shown != nil && !*shown {
		s.noteModelNotApplied(sp, m)
	}
	if launched.PermissionMode != "auto" {
		s.noteSettingNotApplied(sp, m, "auto mode not applied by serve")
	}
	if !launched.Ultracode {
		s.noteSettingNotApplied(sp, m, "ultracode not applied by serve")
	}
	agentSID, err := s.waitReady(ctx, sessionID)
	if err != nil {
		return sessionID, err
	}
	mailbox := s.mailboxFor(ctx, agentSID)
	s.setSeat(sp.Name, m.ID, func(st *store.Seat) { st.Status, st.AgentSessionID, st.Mailbox = store.Ready, agentSID, mailbox })
	return sessionID, nil
}

func (s *Server) launchSeat(ctx context.Context, title, prompt, cwd, model string, env map[string]string) (seat.Launched, error) {
	if s.d.BriefDir == "" {
		return s.d.Seats.LaunchEnv(ctx, title, prompt, cwd, model, env)
	}
	return s.d.Seats.LaunchBrief(ctx, s.d.BriefDir, title, prompt, cwd, model, env)
}

func (s *Server) cancelCreate(ctx context.Context, launchErr error, title string) bool {
	var le *seat.LaunchError
	if !errors.As(launchErr, &le) {
		return true
	}
	if le.RequestID == "" {
		s.d.Logf("cancel create %s: serve got no requestId, nothing to cancel", title)
		return false
	}
	cctx, cancel := cleanupContext(ctx, 1)
	defer cancel()
	outcome, err := s.d.Seats.CancelCreate(cctx, le.RequestID)
	if err != nil {
		s.d.Logf("cancel create %s: %v", title, err)
		return false
	}
	if !seat.NoSessionLeft(outcome) {
		s.d.Logf("cancel create %s: outcome %q, a session can still run", title, outcome)
		return false
	}
	return true
}

func (s *Server) reapOrphan(ctx context.Context, rig, title string) bool {
	ctx, cancel := cleanupContext(ctx, 1)
	defer cancel()
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		s.d.Logf("reap orphan %s: session list failed: %v", title, err)
		return false
	}
	clean := true
	cur, _ := s.d.Store.Get(rig)
	owned := map[string]bool{}
	for _, st := range cur.Seats {
		owned[st.SessionID] = true
	}
	for _, x := range list {
		if x.Title == title && !owned[x.ID] {
			if err := s.d.Seats.Stop(ctx, x.ID); err != nil {
				s.d.Logf("stop orphan %s: %v", title, err)
				clean = false
			}
		}
	}
	return clean
}

func (s *Server) reapUnreaped(ctx context.Context, rig store.Rig) []string {
	var bad []string
	for _, st := range rig.Seats {
		if st.Host != "" || !st.Unreaped {
			continue
		}
		if !s.reapOrphan(ctx, rig.Name, "rig:"+rig.Name+"/"+st.ID) {
			bad = append(bad, st.ID)
			continue
		}
		s.setSeat(rig.Name, st.ID, func(x *store.Seat) { x.Unreaped = false })
	}
	return bad
}

func (s *Server) clearUnreaped(rig store.Rig, sessions map[string]seat.Session) store.Rig {
	owned := map[string]bool{}
	for _, st := range rig.Seats {
		owned[st.SessionID] = true
	}
	changed := false
	for _, st := range rig.Seats {
		if st.Host != "" || !st.Unreaped {
			continue
		}
		title, listed := "rig:"+rig.Name+"/"+st.ID, false
		for _, x := range sessions {
			if x.Title == title && !owned[x.ID] {
				listed = true
				break
			}
		}
		if !listed {
			s.setSeat(rig.Name, st.ID, func(x *store.Seat) { x.Unreaped = false })
			changed = true
		}
	}
	if !changed {
		return rig
	}
	cur, _ := s.d.Store.Get(rig.Name)
	return cur
}

func (s *Server) waitReady(ctx context.Context, sessionID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, s.d.ReadyTimeout)
	defer cancel()
	for {
		list, err := s.d.Seats.Sessions(ctx)
		if ctx.Err() != nil {
			return "", errors.New("session did not show in the ssg serve list in time")
		}
		if err != nil {
			return "", fmt.Errorf("readiness check failed: %w", err)
		}
		for _, x := range list {
			if x.ID != sessionID {
				continue
			}
			if x.Dormant {
				return "", errors.New("session is dormant: its shell exited right after the launch")
			}
			return x.AgentSessionID, nil
		}
		select {
		case <-ctx.Done():
			return "", errors.New("session did not show in the ssg serve list in time")
		case <-time.After(s.d.Poll):
		}
	}
}

func (s *Server) mailboxFor(ctx context.Context, agentSessionID string) string {
	if agentSessionID == "" {
		return ""
	}
	host, err := s.mailHost(ctx)
	if err != nil {
		return ""
	}
	return agentSessionID + "@" + host
}

func (s *Server) setSeat(rig, id string, fn func(*store.Seat)) {
	var status string
	_, err := s.d.Store.Update(rig, func(r *store.Rig) {
		for i := range r.Seats {
			if r.Seats[i].ID == id {
				fn(&r.Seats[i])
				normalizeSeat(&r.Seats[i])
				status = r.Seats[i].Status
			}
		}
	})
	if err != nil {
		s.d.Logf("state update for %s/%s: %v", rig, id, err)
		return
	}
	s.emit("seat.status", rig, id, status)
}

func normalizeSeat(st *store.Seat) {
	if !live(st.Status) {
		st.Asleep, st.Held = false, false
	}
	if !st.Held {
		st.HeldEnded = 0
	} else {
		st.Relaunch = false
	}
	if !st.Asleep || !refusalText(st.Error) {
		st.Relaunch = false
	}
}

const asleepNote = "asleep: run rig restore, or attach the pane; ssg serve wakes it on restart unless it was hibernated"

func (s *Server) stopSeats(ctx context.Context, rig string, ids []string) []string {
	cur, _ := s.d.Store.Get(rig)
	inList := s.listedPresence(ctx, rig)
	var bad []string
	for _, id := range ids {
		for _, st := range cur.Seats {
			if st.ID == id && !s.stopSeat(ctx, rig, st, inList) {
				bad = append(bad, id)
			}
		}
	}
	s.releaseSeatClaims(ctx, rig, withoutIDs(ids, bad), "the rig stopped the session")
	return bad
}

func (s *Server) listedPresence(ctx context.Context, rig string) func(string) bool {
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		s.d.Logf("stop in %s: session list failed, stopping by id: %v", rig, err)
		return func(string) bool { return true }
	}
	present := map[string]bool{}
	for _, x := range list {
		present[x.ID] = true
	}
	return func(id string) bool { return present[id] }
}

func withoutIDs(ids, drop []string) []string {
	var out []string
	for _, id := range ids {
		if !slices.Contains(drop, id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) stopSeat(ctx context.Context, rig string, st store.Seat, inList func(string) bool) bool {
	if !s.stopSeatSession(ctx, rig, st, inList) {
		return false
	}
	s.removeSeatBrief(rig, st)
	return true
}

func (s *Server) removeSeatBrief(rig string, st store.Seat) {
	if st.BriefFile == "" {
		return
	}
	if s.d.BriefDir == "" || filepath.Dir(st.BriefFile) != s.d.BriefDir {
		s.d.Logf("seat %s: brief file %q is outside the brief dir, not removed", st.Address, st.BriefFile)
		return
	}
	if err := seat.RemoveBrief(st.BriefFile); err != nil {
		s.d.Logf("seat %s: %v", st.Address, err)
		return
	}
	s.setSeat(rig, st.ID, func(x *store.Seat) { x.BriefFile = "" })
}

func (s *Server) stopSeatSession(ctx context.Context, rig string, st store.Seat, inList func(string) bool) bool {
	if st.Host != "" {
		s.stopHostSeat(rig, st)
		return true
	}
	if noStopNeeded(st, inList) {
		if refusalText(st.Error) {
			s.setSeat(rig, st.ID, func(x *store.Seat) { x.Error = "" })
		}
		return true
	}
	if err := s.d.Seats.Stop(ctx, st.SessionID); err != nil {
		s.d.Logf("stop %s: %v", st.Address, err)
		return false
	}
	if st.Status == store.Exited && st.Error == "" {
		return true
	}
	s.setSeat(rig, st.ID, func(x *store.Seat) {
		x.Status, x.Asleep = store.Exited, false
		if x.Error == asleepNote || refusalText(x.Error) {
			x.Error = ""
		}
	})
	return true
}

func noStopNeeded(st store.Seat, inList func(string) bool) bool {
	return st.SessionID == "" || !live(st.Status) && st.Status != store.Failed && !inList(st.SessionID)
}

func (s *Server) stopHostSeat(rig string, st store.Seat) {
	if !live(st.Status) {
		return
	}
	s.cancelTask(rig, st.ID)
	s.setSeat(rig, st.ID, func(x *store.Seat) {
		note := "stopped from the rig. The mesh task can still run on the runner."
		if strings.HasPrefix(x.Error, queuedNote) {
			note = "stopped from the rig. The mesh had not started the task."
		}
		x.Status, x.Error = store.Exited, note
	})
}

func liveSessionIDs(rig store.Rig) []string {
	var ids []string
	for _, st := range rig.Seats {
		if st.Host == "" && live(st.Status) && st.SessionID != "" {
			ids = append(ids, st.SessionID)
		}
	}
	return ids
}

func sameIDSet(a, b []string) bool {
	set := func(ids []string) map[string]bool {
		m := make(map[string]bool, len(ids))
		for _, id := range ids {
			m[id] = true
		}
		return m
	}
	x, y := set(a), set(b)
	if len(x) != len(y) {
		return false
	}
	for id := range x {
		if !y[id] {
			return false
		}
	}
	return true
}

func (s *Server) handleDown(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Snapshot bool      `json:"snapshot"`
		Expect   *[]string `json:"expect"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := r.Context().Err(); err != nil {
		s.d.Logf("down %s: client left while waiting for the lock (%v); nothing stopped", name, err)
		return
	}
	status, body := s.downLocked(r.Context(), name, req.Snapshot, req.Expect)
	writeJSON(w, status, body)
}

func (s *Server) downLocked(ctx context.Context, name string, snapshot bool, expect *[]string) (int, map[string]any) {
	rig, status, msg := s.downTarget(name, expect)
	if status != 0 {
		return status, map[string]any{"error": msg}
	}
	resp := map[string]any{}
	if snapshot {
		path, err := s.d.Store.Snapshot(name)
		if err != nil {
			return http.StatusInternalServerError, map[string]any{"error": "snapshot failed: " + err.Error()}
		}
		resp["snapshot"] = path
	}
	ids := seatIDs(rig)
	cctx, cancel := cleanupContext(ctx, len(ids))
	defer cancel()
	bad := s.stopAndReap(cctx, name, rig, ids)
	cur, _ := s.d.Store.Update(name, func(x *store.Rig) { x.Down = len(bad) == 0 })
	if s.d.Board != nil && len(bad) == 0 {
		if err := s.d.Board.Post(cctx, "done", "rig:"+name+" down", "rig:"+name, nil); err != nil {
			s.d.Logf("board done: %v", err)
		}
	}
	s.emit("rig.down", name, "", cur.Status)
	resp["rig"] = publicRig(cur)
	return downStatus(resp, bad), resp
}

func (s *Server) downTarget(name string, expect *[]string) (store.Rig, int, string) {
	rig, ok := s.d.Store.Get(name)
	if !ok {
		return rig, http.StatusNotFound, "rig not found"
	}
	if expect != nil && !sameIDSet(*expect, liveSessionIDs(rig)) {
		s.d.Logf("down %s: the live seats differ from the expected ones; nothing stopped", name)
		return rig, http.StatusConflict, "rig changed"
	}
	return rig, 0, ""
}

func seatIDs(rig store.Rig) []string {
	var ids []string
	if len(rig.Seats) > 0 {
		ids = make([]string, 0, len(rig.Seats))
	}
	for _, st := range rig.Seats {
		ids = append(ids, st.ID)
	}
	return ids
}

func (s *Server) stopAndReap(ctx context.Context, name string, rig store.Rig, ids []string) []string {
	bad := s.stopSeats(ctx, name, ids)
	for _, id := range s.reapUnreaped(ctx, rig) {
		if !slices.Contains(bad, id) {
			bad = append(bad, id)
		}
	}
	return bad
}

func downStatus(resp map[string]any, bad []string) int {
	if len(bad) == 0 {
		return http.StatusOK
	}
	resp["errors"] = []string{"ssg serve did not stop: " + strings.Join(bad, ", ")}
	return http.StatusBadGateway
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := r.Context().Err(); err != nil {
		s.d.Logf("restore %s: client left while waiting for the lock (%v); nothing started", name, err)
		return
	}
	if s.sessionsOff(r.Context()) {
		s.d.Logf("restore %s: refused, %s%s", name, datadir.SessionsOffText, sessionLogPart(r.Context()))
		writeSessionsOff(w)
		return
	}
	rig, ok := s.d.Store.Get(name)
	if !ok {
		writeErr(w, http.StatusNotFound, "rig not found")
		return
	}
	v, err := s.restoreView(r.Context(), name, rig)
	if err != nil {
		s.d.Logf("restore %s: session list failed, nothing changed: %v", name, err)
		writeErr(w, http.StatusBadGateway, listFailed)
		return
	}
	defer s.noteRevived(name, v.revived)
	if v.rig.Status == "up" && len(v.asleep) == 0 {
		writeErr(w, http.StatusConflict, "rig is already up")
		return
	}
	plan, err := s.planRestore(name, v)
	if err != nil {
		writeErr(w, http.StatusConflict, "stored spec is not usable: "+err.Error())
		return
	}
	if msg := s.restoreCapError(name, v, plan); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	_, _ = s.d.Store.Update(name, func(x *store.Rig) { x.Down = false })
	ctx, cancel := s.opContext(r, len(plan.ids))
	defer cancel()
	outcomes, launched := s.restoreRun(ctx, v, plan, r.URL.Query().Get("keep") == "1")
	s.finishUp(ctx, name)
	s.noteRelaunched(ctx, name, launched)
	cur, _ := s.d.Store.Get(name)
	writeRig(w, http.StatusOK, cur, outcomes)
}

func stuckSeat(goos string, st store.Seat, x seat.Session) bool {
	if x.Dormant {
		return false
	}
	if x.HeldForReset() || st.Held {
		return false
	}
	if x.ClaudeExited() {
		return true
	}
	return st.Asleep && !x.Recovering && refusalHolds(goos, st, x)
}

func (s *Server) noteRelaunched(ctx context.Context, rig string, launched []Outcome) {
	var notes sync.WaitGroup
	defer notes.Wait()
	for _, o := range launched {
		if !o.Relaunched {
			continue
		}
		if cur, ok := s.d.Store.Get(rig); !ok || !seatLive(cur, o.Seat) {
			continue
		}
		notes.Add(1)
		go func() {
			defer notes.Done()
			s.noteWoken(ctx, rig, o.Seat, relaunchNote)
		}()
	}
}

func seatLive(rig store.Rig, id string) bool {
	for _, st := range rig.Seats {
		if st.ID == id {
			return live(st.Status)
		}
	}
	return false
}

const restoreNotFound = "seat: restore failed: HTTP 404"

const stoppedNote = "stopped from the rig"

func relaunchHostMember(st store.Seat) bool {
	return st.Status == store.Failed || st.Status == store.Exited && strings.HasPrefix(st.Error, stoppedNote)
}

func (s *Server) sessionGone(ctx context.Context, id string, werr error) bool {
	if strings.HasPrefix(werr.Error(), restoreNotFound) {
		return true
	}
	cctx, cancel := cleanupContext(ctx, 1)
	defer cancel()
	list, err := s.d.Seats.Sessions(cctx)
	if err != nil {
		return false
	}
	for _, x := range list {
		if x.ID == id {
			return false
		}
	}
	return true
}

const wakeRefused = "wake refused by ssg serve: "

func (s *Server) wakeOrClear(ctx context.Context, rig store.Rig, ids []string, byID map[string]seat.Session) ([]Outcome, []string, map[string]bool) {
	out := []Outcome{}
	var launch, order []string
	cleared := map[string]bool{}
	var notes sync.WaitGroup
	defer notes.Wait()
	for _, id := range ids {
		st := seatByID(rig.Seats, id)
		x, present := byID[st.SessionID]
		res := s.wakeStep(ctx, rig.Name, st, x, present, &notes)
		if res.out != nil {
			out = append(out, *res.out)
		}
		if res.launch {
			launch = append(launch, id)
		}
		if res.cleared {
			cleared[id] = true
			order = append(order, id)
		}
	}
	if len(order) > 0 {
		rctx, cancel := cleanupContext(ctx, 1)
		s.releaseSeatClaims(rctx, rig.Name, order, "restore replaced the session")
		cancel()
	}
	return out, launch, cleared
}

func (s *Server) reapMarked(ctx context.Context, rig string, st store.Seat) (Outcome, bool) {
	if !st.Unreaped {
		return Outcome{}, true
	}
	if s.reapOrphan(ctx, rig, "rig:"+rig+"/"+st.ID) {
		s.setSeat(rig, st.ID, func(x *store.Seat) { x.Unreaped = false })
		return Outcome{}, true
	}
	s.d.Logf("restore %s: the orphan session of an earlier launch did not stop", st.Address)
	msg := "the old session did not stop, so no new one started: the orphan of an earlier launch still runs"
	if !refusalText(st.Error) {
		s.setSeat(rig, st.ID, func(x *store.Seat) { x.Error = msg })
	}
	return Outcome{Seat: st.ID, OK: false, Error: msg}, false
}

func (s *Server) heldForReset(ctx context.Context, id string) bool {
	cctx, cancel := cleanupContext(ctx, 1)
	defer cancel()
	list, err := s.d.Seats.Sessions(cctx)
	if err != nil {
		return false
	}
	for _, x := range list {
		if x.ID == id {
			return x.HeldForReset()
		}
	}
	return false
}

const govSnapshotInterval = 5 * time.Second

func (s *Server) heldGrace() time.Duration { return 2*govSnapshotInterval + s.d.ReadyTimeout }

func (s *Server) holdNow(st store.Seat, x seat.Session) bool {
	if x.HeldForReset() {
		return true
	}
	if !st.Held || x.Dormant {
		return false
	}
	if liveAgentReported(s.d.HostGOOS) && x.LiveAgent == "claude" {
		return false
	}
	return st.HeldEnded == 0 || s.d.Now().UnixMilli()-st.HeldEnded < s.heldGrace().Milliseconds()
}

func rowKeepsClaude(goos string, x seat.Session) bool {
	if liveAgentReported(goos) {
		return x.LiveAgent == "claude"
	}
	return !x.NoAgentResumed()
}

const listFailed = "ssg serve session list failed: nothing changed"

const recoveringNote = "serve is still recovering the session: run restore again later"

func (s *Server) reviveExited(ctx context.Context, rig string, st store.Seat, x seat.Session) store.Seat {
	s.wakeSeat(ctx, rig, st, x)
	st.Status, st.Error = store.Ready, ""
	return s.trackHeld(rig, st, x)
}

func (s *Server) trackHeld(rig string, st store.Seat, x seat.Session) store.Seat {
	held := s.holdNow(st, x)
	var ended int64
	if held && !x.HeldForReset() {
		if ended = st.HeldEnded; ended == 0 {
			ended = s.d.Now().UnixMilli()
		}
	}
	if held == st.Held && ended == st.HeldEnded {
		return st
	}
	s.setSeat(rig, st.ID, func(y *store.Seat) { y.Held, y.HeldEnded = held, ended })
	st.Held, st.HeldEnded = held, ended
	if held {
		st.Relaunch = false
	}
	return st
}

func resumeTyped(x seat.Session) bool { return x.AgentResumed != nil && *x.AgentResumed }

func (s *Server) warmingSeat(st store.Seat, x seat.Session) bool {
	return liveAgentReported(s.d.HostGOOS) && st.Host == "" && !live(st.Status) &&
		!x.Dormant && !x.Recovering && !x.ClaudeExited() && !s.holdNow(st, x) &&
		x.LiveAgent != "claude" && resumeTyped(x)
}

func (s *Server) settleWarmup(ctx context.Context, rig store.Rig, sessions map[string]seat.Session) (map[string]seat.Session, error) {
	if !s.anyWarming(rig, sessions) {
		return sessions, nil
	}
	wctx, cancel := context.WithTimeout(ctx, 2*s.d.ReadyTimeout)
	defer cancel()
	for {
		select {
		case <-wctx.Done():
			return settleEnd(ctx, sessions)
		case <-time.After(s.d.Poll):
		}
		next, err := s.sessionMap(wctx)
		if err != nil {
			return settleListError(ctx, wctx, sessions, err)
		}
		sessions = next
		if !s.anyWarming(rig, sessions) {
			return sessions, nil
		}
	}
}

func (s *Server) sessionMap(ctx context.Context) (map[string]seat.Session, error) {
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]seat.Session, len(list))
	for _, x := range list {
		byID[x.ID] = x
	}
	return byID, nil
}

func (s *Server) wake(ctx context.Context, rig string, st store.Seat) error {
	rerr := s.d.Seats.Restore(ctx, st.SessionID)
	if rerr != nil && (ctx.Err() != nil || !errors.Is(rerr, context.DeadlineExceeded)) {
		return rerr
	}
	agentSID, err := s.waitAwake(ctx, st.SessionID)
	if err != nil {
		if rerr != nil && !errors.Is(err, seat.ErrNotResumed) {
			return rerr
		}
		return err
	}
	mb := st.Mailbox
	if mb == "" {
		mb = s.mailboxFor(ctx, agentSID)
	}
	s.setSeat(rig, st.ID, func(x *store.Seat) {
		x.Status, x.Error, x.Mailbox, x.Asleep = store.Ready, "", mb, false
		if agentSID != "" {
			x.AgentSessionID = agentSID
		}
	})
	return nil
}

func (s *Server) waitAwake(ctx context.Context, sessionID string) (string, error) {
	x, err := s.pollRow(ctx, sessionID, s.d.ReadyTimeout, notDormant)
	if err != nil {
		return "", err
	}
	if x, err = s.waitRecovered(ctx, sessionID, x); err != nil {
		return "", err
	}
	x = s.waitClaudeShows(ctx, sessionID, x)
	if wakeRefusedRow(s.d.HostGOOS, x) {
		return "", seat.ErrNotResumed
	}
	return x.AgentSessionID, nil
}

func notDormant(x seat.Session) bool { return !x.Dormant }

func (s *Server) Reconcile(ctx context.Context) error {
	woken, err := s.ReconcileState(ctx)
	s.NoteWoken(ctx, woken)
	return err
}

func (s *Server) ReconcileState(ctx context.Context) ([][2]string, error) {
	if !s.opMu.TryLock() {
		return nil, nil
	}
	defer s.opMu.Unlock()
	return s.reconcileLocked(ctx)
}

func (s *Server) NoteWoken(ctx context.Context, woken [][2]string) {
	for _, w := range woken {
		s.noteWoken(ctx, w[0], w[1], wokeNote)
	}
}

func (s *Server) reconcileLocked(ctx context.Context) (woken [][2]string, _ error) {
	rigs := s.d.Store.List()
	s.failUnstarted(rigs)
	s.reconcileTasks(ctx, rigs)
	list, err := s.d.Seats.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]seat.Session{}
	for _, x := range list {
		byID[x.ID] = x
	}
	for _, rig := range s.d.Store.List() {
		for _, st := range rig.Seats {
			if w, ok := s.reconcileSeat(ctx, rig.Name, st, byID); ok {
				woken = append(woken, w)
			}
		}
	}
	return woken, nil
}

func refusalText(e string) bool {
	return strings.HasPrefix(e, wakeRefused) || e == claudeExitedNote
}

func refusalHolds(goos string, st store.Seat, x seat.Session) bool {
	if !refusalText(st.Error) {
		return false
	}
	if liveAgentReported(goos) {
		return x.LiveAgent != "claude"
	}
	return x.Recovering || x.NoAgentResumed()
}

func wasAsleep(st store.Seat) bool { return st.Asleep || st.Error == asleepNote }

func (s *Server) wakeSeat(ctx context.Context, rig string, st store.Seat, x seat.Session) {
	mb := st.Mailbox
	if mb == "" {
		mb = s.mailboxFor(ctx, x.AgentSessionID)
	}
	s.setSeat(rig, st.ID, func(y *store.Seat) {
		y.Status, y.Error, y.Mailbox = store.Ready, "", mb
		if x.AgentSessionID != "" {
			y.AgentSessionID = x.AgentSessionID
		}
	})
}

func liveAgentReported(goos string) bool { return goos == "linux" || goos == "darwin" }

var cliFileExists = osCLIFileExists

func (s *Server) cliExists(path string) bool {
	if s.d.CLIFileExists != nil {
		return s.d.CLIFileExists(path)
	}
	return cliFileExists(path)
}

func SetCLICheck(fn func(path string) bool) {
	if fn == nil {
		fn = osCLIFileExists
	}
	cliFileExists = fn
}

func osCLIFileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

const claudeExitedNote = "claude exited in the pane: run rig restore (this starts a new conversation)"

func osName() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "linux", "darwin":
		return runtime.GOOS
	}
	return "any"
}

func sessionLogPart(ctx context.Context) string {
	if id := datadir.SessionFrom(ctx); id != "" {
		return " (session " + id + ")"
	}
	return ""
}
