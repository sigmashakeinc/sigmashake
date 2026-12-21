package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"sigmashake-openrig/internal/brief"
	"sigmashake-openrig/internal/clients"
	"sigmashake-openrig/internal/spec"
	"sigmashake-openrig/internal/store"
)

const meshRepo = "sigmashake-mono"

const meshTaskModel = "sonnet"

func taskKey(rig, member string) string { return rig + "/" + member }

func dedupKey(rig, member string, createdAt time.Time) string {
	return fmt.Sprintf("%s-%s-%d", rig, member, createdAt.UnixMilli())
}

func (s *Server) cancelTask(rig, member string) {
	s.taskMu.Lock()
	cancel := s.tasks[taskKey(rig, member)]
	delete(s.tasks, taskKey(rig, member))
	s.taskMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) endTask(rig, member string) bool {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	_, ok := s.tasks[taskKey(rig, member)]
	delete(s.tasks, taskKey(rig, member))
	return ok
}

func (s *Server) inFlight(rig, member string) bool {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	_, ok := s.tasks[taskKey(rig, member)]
	return ok
}

type lostAnswerError struct{ err error }

func (e *lostAnswerError) Error() string { return e.err.Error() }
func (e *lostAnswerError) Unwrap() error { return e.err }

const floorMarker = "physical floor"

func floorHint(text string) string {
	lower := strings.ToLower(text)
	i := strings.Index(lower, floorMarker)
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(lower[i+len(floorMarker):], " ")
	category := ""
	if strings.HasPrefix(rest, "(") {
		if j := strings.Index(rest, ")"); j > 0 {
			category, rest = rest[1:j], rest[j+1:]
		}
	}
	const screen = "the mesh screens the whole brief as one shell command and refuses "
	const remove = ": remove such words from the rig goal, culture and startup text)"
	switch category {
	case "power":
		return " (" + screen + "a power-cap word anywhere in it, such as scaling_max_freq, cpu_power_limit or nvidia-smi -pl" + remove
	case "loadbearing-delete":
		return " (" + screen + "a destructive verb together with a load-bearing ~/.sigmashake path" + remove
	case "secret-exfil":
		return " (" + screen + "a secret word together with a network word" + remove
	}
	reason := ""
	if k := strings.Index(rest, ":"); k >= 0 && len(lower) == len(text) {
		reason = strings.TrimSpace(text[len(text)-len(rest)+k+1:])
	}
	if reason == "" {
		return " (the mesh refused the brief on its physical floor: change the rig goal, culture and startup text)"
	}
	return " (the mesh refused the brief: " + brief.Truncate(brief.Clean(reason), 120) + "; change the rig goal, culture and startup text)"
}

func taskFailure(o clients.Outcome, err error) error {
	switch {
	case err != nil:
		return err
	case o.HTTP == http.StatusOK && o.Status == "deduped":
		return nil
	case o.HTTP == http.StatusOK && o.Status == "dispatched":
		if st := o.Result.Status; st != "success" && st != "partial" {
			return fmt.Errorf("mesh task ended with status %q: %s%s", st, brief.Truncate(brief.Clean(o.Result.Summary), 200), floorHint(o.Result.Summary))
		}
		return nil
	}
	why := o.Reason
	if why == "" {
		why = o.Error
	}
	return fmt.Errorf("mesh blocked or failed the task (HTTP %d, %s): %s%s", o.HTTP, o.Status, brief.Truncate(brief.Clean(why), 200), floorHint(why))
}

func (s *Server) startTask(ctx context.Context, rig string, m spec.Member, cwd, prompt string) error {
	runner, err := s.taskRunner(ctx, m.Host)
	if err != nil {
		return err
	}
	sha, err := s.pinCommit(ctx, cwd)
	if err != nil {
		return err
	}
	created := time.Now()
	if cur, ok := s.d.Store.Get(rig); ok {
		created = cur.CreatedAt
	}
	req := clients.DispatchRequest{
		Repo: meshRepo, Prompt: prompt, Requires: []string{runner.OSCap()}, GovProfile: "default", DedupKey: dedupKey(rig, m.ID, created),
	}
	req.SHA = sha
	applied := s.noteTaskModel(rig, m)
	s.setSeat(rig, m.ID, func(st *store.Seat) {
		st.Status, st.Asleep = store.Starting, false
		st.DispatchedAtMs, st.Error, st.ModelApplied = s.d.Now().UnixMilli(), "", applied
	})
	dctx, cancel := context.WithTimeout(s.life, s.d.DispatchTimeout)
	s.taskMu.Lock()
	s.tasks[taskKey(rig, m.ID)] = cancel
	s.taskMu.Unlock()
	done := make(chan error, 1)
	go func() {
		defer cancel()
		out, err := s.dispatchRetry(dctx, rig, m.ID, req)
		done <- s.finishTask(rig, m.ID, out, taskFailure(out, err))
	}()
	select {
	case fail := <-done:
		return fail
	case <-time.After(s.d.DispatchWait):
	case <-ctx.Done():
		s.cancelTask(rig, m.ID)
		return ctx.Err()
	}
	s.markRunning(rig, m.ID)
	return nil
}

func (s *Server) taskRunner(ctx context.Context, host string) (*clients.Runner, error) {
	if s.d.Mesh == nil {
		return nil, errors.New("mesh client is not set")
	}
	runners, err := s.d.Mesh.Runners(ctx)
	if err != nil {
		return nil, fmt.Errorf("mesh runner list: %w", err)
	}
	var runner *clients.Runner
	for i := range runners {
		if runners[i].Name == host {
			runner = &runners[i]
		}
	}
	switch {
	case runner == nil:
		return nil, fmt.Errorf("mesh runner %q is not known", host)
	case !runner.Dispatchable():
		return nil, fmt.Errorf("mesh runner %q is %s", host, runner.Status)
	case runner.OSCap() == "":
		return nil, fmt.Errorf("mesh runner %q has no os: capability, so the mesh cannot route a task to it by name", host)
	}
	return runner, nil
}

func (s *Server) noteTaskModel(rig string, m spec.Member) *bool {
	if m.Model == "" {
		return nil
	}
	ok := m.Model == meshTaskModel
	if !ok {
		s.d.Logf("seat %s: model %q was not applied: mesh tasks run on %s", spec.Address(m.ID, rig), m.Model, meshTaskModel)
		s.emit("rig.event", rig, m.ID, "model not applied: mesh tasks run on "+meshTaskModel)
	}
	return &ok
}

func (s *Server) finishTask(rig, member string, out clients.Outcome, fail error) error {
	if fail != nil && s.life.Err() != nil {
		if s.endTask(rig, member) {
			s.d.Logf("seat %s: the daemon stops (%v); the task can still run, so the member keeps its state", spec.Address(member, rig), fail)
		}
		return nil
	}
	var lost *lostAnswerError
	if errors.As(fail, &lost) {
		s.keepLostAnswer(rig, member, lost)
		return nil
	}
	if s.endTask(rig, member) {
		s.setSeat(rig, member, func(st *store.Seat) {
			st.TaskID = out.TaskID
			if fail != nil {
				st.Status, st.Error = store.Failed, fail.Error()
				return
			}
			st.Status, st.Error = store.Exited, ""
		})
	}
	return fail
}

func (s *Server) keepLostAnswer(rig, member string, lost *lostAnswerError) {
	if !s.endTask(rig, member) {
		return
	}
	s.d.Logf("seat %s: the mesh answer was lost (%v); the task can still run, so the member stays ready", spec.Address(member, rig), lost)
	s.emit("rig.event", rig, member, "mesh answer lost; the task can still run: its state comes from the mesh task list")
	s.setSeat(rig, member, func(st *store.Seat) {
		if st.Status == store.Starting || st.Status == store.Ready {
			st.Status, st.Error = store.Ready, ""
		}
	})
}

func (s *Server) pinCommit(ctx context.Context, cwd string) (string, error) {
	if s.d.GitHead == nil {
		return "", nil
	}
	sha := s.d.GitHead(ctx, cwd)
	if sha == "" {
		return "", nil
	}
	on, err := s.d.CommitOnOrigin(ctx, cwd, sha)
	switch {
	case err != nil:
		return "", fmt.Errorf("cannot pin HEAD %.12s of %s for a mesh task: %v", sha, cwd, err)
	case !on:
		return "", fmt.Errorf("HEAD %.12s of %s is not on origin, so a mesh peer cannot fetch it: push the commit first, or run git fetch origin if it is already pushed", sha, cwd)
	}
	return sha, nil
}

func (s *Server) markRunning(rig, member string) {
	s.setSeat(rig, member, func(st *store.Seat) {
		if st.Status == store.Starting && !strings.HasPrefix(st.Error, queuedNote) {
			st.Status = store.Ready
		}
	})
}

const queuedNote = "queued by the mesh: "

const dispatchRetryCap = 30 * time.Second

func dispatchRetryDelay(wait time.Duration, attempt int) time.Duration {
	limit := max(dispatchRetryCap, wait)
	d := wait
	for i := 0; i < attempt && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}

func (s *Server) dispatchRetry(ctx context.Context, rig, member string, req clients.DispatchRequest) (clients.Outcome, error) {
	var held *clients.Outcome
	for attempt := 0; ; attempt++ {
		r := s.sendOnce(ctx, rig, member, req, attempt)
		switch {
		case r.lost:
			return r.out, &lostAnswerError{r.err}
		case r.held():
			held = &r.out
			s.noteQueued(rig, member, r.out)
			if waitRetry(ctx, dispatchRetryDelay(s.d.DispatchWait, attempt)) {
				continue
			}
		case r.err == nil || held == nil || ctx.Err() == nil:
			return r.out, r.err
		case r.ranLong:
			return r.out, errors.New("mesh task ran past DispatchTimeout; it can still run on the runner")
		}
		return *held, heldTimeoutError(*held)
	}
}

type sendResult struct {
	out     clients.Outcome
	err     error
	lost    bool
	ranLong bool
}

func (r sendResult) held() bool { return r.err == nil && r.out.HTTP == http.StatusAccepted }

func (s *Server) sendOnce(ctx context.Context, rig, member string, req clients.DispatchRequest, attempt int) sendResult {
	var timer *time.Timer
	var ranLong atomic.Bool
	if attempt > 0 {
		timer = time.AfterFunc(s.d.DispatchWait, func() {
			ranLong.Store(true)
			s.promoteStarting(rig, member)
		})
	}
	sent := time.Now()
	out, err := s.d.Mesh.Dispatch(ctx, req)
	if timer != nil {
		timer.Stop()
	}
	lost := err != nil && ctx.Err() == nil && time.Since(sent) >= s.d.DispatchWait
	return sendResult{out: out, err: err, lost: lost, ranLong: ranLong.Load()}
}

func (s *Server) promoteStarting(rig, member string) {
	if !s.inFlight(rig, member) {
		return
	}
	s.setSeat(rig, member, func(st *store.Seat) {
		if st.Status == store.Starting {
			st.Status, st.Error = store.Ready, ""
		}
	})
}

func outcomeWhy(o clients.Outcome) string {
	if o.Reason != "" {
		return o.Reason
	}
	return o.Error
}

func (s *Server) noteQueued(rig, member string, out clients.Outcome) {
	if !s.inFlight(rig, member) {
		return
	}
	note := fmt.Sprintf("%s%s: %s", queuedNote, brief.Truncate(brief.Clean(out.Status), 40), brief.Truncate(brief.Clean(outcomeWhy(out)), 160))
	s.setSeat(rig, member, func(st *store.Seat) {
		if st.Status == store.Starting || st.Status == store.Ready {
			st.Status, st.Error = store.Starting, note
		}
	})
}

func waitRetry(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func heldTimeoutError(held clients.Outcome) error {
	return fmt.Errorf("mesh did not start the task before the launch timeout (HTTP 202, %s): %s", brief.Truncate(brief.Clean(held.Status), 40), brief.Truncate(brief.Clean(outcomeWhy(held)), 200))
}

func meshStatus(status string) (seat, errText string) {
	switch status {
	case "pending", "dispatched", "running":
		return store.Ready, ""
	case "success":
		return store.Exited, ""
	}
	if status == "" {
		return store.Failed, "mesh task has no status"
	}
	return store.Failed, "mesh task " + brief.Truncate(brief.Clean(status), 40)
}

func (s *Server) reconcileTasks(ctx context.Context, rigs []store.Rig) {
	var tasks []clients.MeshTask
	loaded := false
	for _, rig := range rigs {
		for _, st := range rig.Seats {
			if !s.awaitsTask(rig.Name, st) {
				continue
			}
			if !loaded {
				var err error
				if tasks, err = s.d.Mesh.Tasks(ctx); err != nil {
					return
				}
				loaded = true
			}
			s.applyTask(rig, st, tasks)
		}
	}
}

func (s *Server) awaitsTask(rig string, st store.Seat) bool {
	return st.Host != "" && live(st.Status) && !s.inFlight(rig, st.ID) && s.d.Mesh != nil
}

func (s *Server) applyTask(rig store.Rig, st store.Seat, tasks []clients.MeshTask) {
	found := findTask(tasks, rig, st)
	if found == nil {
		s.setSeat(rig.Name, st.ID, func(x *store.Seat) { x.Status, x.Error = store.Failed, "mesh task not found" })
		return
	}
	next, why := meshStatus(found.Status)
	s.setSeat(rig.Name, st.ID, func(x *store.Seat) {
		x.TaskID, x.Status = found.ID, next
		if next == store.Failed {
			x.Error = why
		}
	})
}

func findTask(tasks []clients.MeshTask, rig store.Rig, st store.Seat) *clients.MeshTask {
	key := dedupKey(rig.Name, st.ID, rig.CreatedAt)
	opening := brief.Opening(st.ID, rig.Name)
	var byKey, byBrief *clients.MeshTask
	for i := range tasks {
		t := &tasks[i]
		if t.Repo != meshRepo {
			continue
		}
		switch {
		case t.DedupKey == key:
			byKey = newerTask(byKey, t)
		case t.DedupKey == "" && strings.HasPrefix(t.Prompt, opening) && t.CreatedAt >= st.DispatchedAtMs-5000:
			byBrief = newerTask(byBrief, t)
		}
	}
	if byKey != nil {
		return byKey
	}
	return byBrief
}

func newerTask(cur, t *clients.MeshTask) *clients.MeshTask {
	if cur == nil || t.CreatedAt > cur.CreatedAt {
		return t
	}
	return cur
}

func (s *Server) handleMesh(w http.ResponseWriter, r *http.Request) {
	if s.d.Mesh == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "mesh client is not set"})
		return
	}
	out := map[string]any{"ok": true}
	health, err := s.d.Mesh.Health(r.Context())
	if err != nil {
		out["ok"], out["error"] = false, err.Error()
	} else {
		out["health"] = health
	}
	runners, err := s.d.Mesh.Runners(r.Context())
	if err != nil {
		out["ok"], out["error"] = false, err.Error()
	} else {
		ready := 0
		for _, x := range runners {
			if x.Dispatchable() {
				ready++
			}
		}
		out["runners"], out["ready"], out["total"] = runners, ready, len(runners)
	}
	status := http.StatusOK
	if out["ok"] != true {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, out)
}

func (s *Server) handleCICD(w http.ResponseWriter, r *http.Request) {
	if s.d.CICD == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "cicd client is not set"})
		return
	}
	state, err := s.d.CICD.State(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	out := map[string]any{"versions": state["versions"]}
	if active, ok := state["active"].(map[string]any); ok {
		sum := map[string]any{}
		for _, k := range []string{"releaseId", "version", "phase", "conclusion", "done", "startedAt", "finishedAt"} {
			sum[k] = active[k]
		}
		out["active"] = sum
	}
	healthy := false
	if lc, ok := state["lifecycle"].(map[string]any); ok {
		healthy, _ = lc["healthy"].(bool)
		sum := map[string]any{"healthy": healthy, "localState": lc["localState"], "storeReachable": lc["storeReachable"]}
		if p, ok := lc["problems"].([]any); ok {
			sum["problems"] = len(p)
		}
		out["lifecycle"] = sum
	}
	out["ok"] = healthy
	status := http.StatusOK
	if !healthy {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, out)
}
