package fleetmanage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
)

const (
	commandsKind           = "commands"
	CommandsLedgerFileName = "fleet-commands.json"
	PendingCommandFileName = "fleet-pending-command.json"
	ledgerMaxEntries       = 500
	ledgerMaxBytes         = 900 << 10
	ledgerOutputClip       = 1024
	maxCommandsPerBeat     = 10
	pendingCommandTTL      = 24 * time.Hour
)

var restartTimeout = 120 * time.Second

var startPostDelay = 5 * time.Second

var commandIDRe = regexp.MustCompile(`^cmd_[A-Za-z0-9_-]{1,64}$`)

const (
	cmdRestartDaemon      = "restart_daemon"
	cmdResyncRules        = "resync_rules"
	cmdCollectDiagnostics = "collect_diagnostics"
)

const (
	cmdAccepted  = "accepted"
	cmdSucceeded = "succeeded"
	cmdFailed    = "failed"
	cmdRejected  = "rejected"
)

func isTerminalStatus(s string) bool {
	return s == cmdSucceeded || s == cmdFailed || s == cmdRejected
}

type commandItem struct {
	ID       string            `json:"id"`
	Envelope fleetsig.Envelope `json:"envelope"`
}

type commandPayload struct {
	ID        string          `json:"id"`
	AgentID   string          `json:"agent_id"`
	Kind      string          `json:"kind"`
	Args      json.RawMessage `json:"args"`
	IssuedAt  int64           `json:"issued_at"`
	ExpiresAt int64           `json:"expires_at"`
}

type commandResult struct {
	Status        string         `json:"status"`
	StartedAt     int64          `json:"started_at,omitempty"`
	FinishedAt    int64          `json:"finished_at,omitempty"`
	ErrorCode     string         `json:"error_code,omitempty"`
	Detail        map[string]any `json:"detail,omitempty"`
	Output        string         `json:"output,omitempty"`
	ArtifactGzB64 string         `json:"artifact_gz_b64,omitempty"`
}

type ledgerEntry struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	ResultJSON json.RawMessage `json:"result_json,omitempty"`
	At         int64           `json:"at"`
	Unposted   bool            `json:"unposted,omitempty"`
}

type commandLedger struct {
	Version int           `json:"version"`
	Entries []ledgerEntry `json:"entries"`
}

func (l *commandLedger) find(id string) *ledgerEntry {
	for i := range l.Entries {
		if l.Entries[i].ID == id {
			return &l.Entries[i]
		}
	}
	return nil
}

func (l *commandLedger) put(e ledgerEntry) {
	if cur := l.find(e.ID); cur != nil {
		*cur = e
	} else {
		l.Entries = append(l.Entries, e)
	}
	for len(l.Entries) > ledgerMaxEntries {
		l.Entries = l.Entries[1:]
	}
}

func ledgerPath(dir string) string { return filepath.Join(dir, CommandsLedgerFileName) }

func loadLedger(dir string) (*commandLedger, error) {
	empty := &commandLedger{Version: 1}
	raw, err := readBounded(ledgerPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var l commandLedger
	if json.Unmarshal(raw, &l) != nil || l.Version != 1 {
		return empty, errors.New("fleetmanage: the command ledger is not valid")
	}
	return &l, nil
}

func saveLedger(dir string, l *commandLedger) error {
	l.Version = 1
	for {
		raw, err := json.Marshal(l)
		if err != nil {
			return err
		}
		if len(raw) <= ledgerMaxBytes || len(l.Entries) <= 1 {
			return writeFileAtomic(ledgerPath(dir), append(raw, '\n'), 0o700)
		}
		l.Entries = l.Entries[1:]
	}
}

func ledgerResult(res commandResult) json.RawMessage {
	res.ArtifactGzB64 = ""
	if len(res.Output) > ledgerOutputClip {
		res.Output = res.Output[:ledgerOutputClip]
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil
	}
	return raw
}

type pendingCommand struct {
	ID        string `json:"id"`
	StartedAt int64  `json:"started_at"`
}

func pendingCommandPath(dir string) string { return filepath.Join(dir, PendingCommandFileName) }

func readPendingCommand(dir string) (*pendingCommand, error) {
	raw, err := readBounded(pendingCommandPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p pendingCommand
	if json.Unmarshal(raw, &p) != nil || !commandIDRe.MatchString(p.ID) {
		return nil, errors.New("fleetmanage: the restart marker is not valid")
	}
	return &p, nil
}

func writePendingCommand(dir string, p pendingCommand) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeFileAtomic(pendingCommandPath(dir), append(raw, '\n'), 0o700)
}

func removePendingCommand(dir string) { _ = os.Remove(pendingCommandPath(dir)) }

type commandsReconciler struct {
	mu     sync.Mutex
	env    *Env
	ctx    context.Context
	now    func() time.Time
	resync func(ctx context.Context) (hash string, version, ruleCount int, err error)
	wg     sync.WaitGroup
}

func newCommandsReconciler() *commandsReconciler {
	return &commandsReconciler{now: time.Now, resync: defaultResync, ctx: context.Background()}
}

func init() { Register(newCommandsReconciler()) }

func NewCommandsReconciler() Reconciler { return newCommandsReconciler() }

func (r *commandsReconciler) Kind() string { return commandsKind }

func (r *commandsReconciler) Report() json.RawMessage { return nil }

func (r *commandsReconciler) wait() { r.wg.Wait() }

func defaultResync(ctx context.Context) (string, int, int, error) {
	m := Current()
	if m == nil {
		return "", 0, 0, errors.New("no_manager")
	}
	hash, version, err := m.ForceRulesetResync(ctx)
	count := 0
	for _, rec := range m.recs {
		if rec.Kind() != rulesetKind {
			continue
		}
		var rep struct {
			RuleCount int `json:"rule_count"`
		}
		if raw := rec.Report(); len(raw) > 0 && json.Unmarshal(raw, &rep) == nil {
			count = rep.RuleCount
		}
	}
	return hash, version, count, err
}

func resultPath(id string) string { return "/api/v1/agents/commands/" + id + "/result" }

func (r *commandsReconciler) post(ctx context.Context, env *Env, id string, body any) (settled bool) {
	if env.HTTP == nil {
		return false
	}
	code, _, err := env.HTTP.PostJSON(ctx, resultPath(id), body)
	if err != nil {
		env.logf("manage: commands: cannot post a result: %v", err)
		return false
	}
	return code/100 == 2 || (code/100 == 4 && code != 429 && code != 408)
}

func (r *commandsReconciler) postAccepted(ctx context.Context, env *Env, id string, startedAt int64) (ok, refused bool) {
	if env.HTTP == nil {
		return false, false
	}
	code, _, err := env.HTTP.PostJSON(ctx, resultPath(id), commandResult{Status: cmdAccepted, StartedAt: startedAt})
	if err != nil {
		env.logf("manage: commands: cannot post accepted: %v", err)
		return false, false
	}
	switch {
	case code/100 == 2:
		return true, false
	case code/100 == 4 && code != 429 && code != 408:
		return false, true
	}
	return false, false
}

func (r *commandsReconciler) Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = env
	led, lerr := loadLedger(env.StateDir)
	if lerr != nil {
		env.logf("manage: commands: ledger ignored: %v", lerr)
	}
	r.flushUnposted(ctx, env, led)
	if isJSONNull(desired) {
		return nil
	}
	var items []commandItem
	if err := json.Unmarshal(desired, &items); err != nil {
		return fail("bad_desired")
	}
	if len(items) > maxCommandsPerBeat {
		items = items[:maxCommandsPerBeat]
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		r.handle(ctx, env, led, it)
	}
	return nil
}

func (r *commandsReconciler) flushUnposted(ctx context.Context, env *Env, led *commandLedger) {
	changed := false
	for i := range led.Entries {
		e := &led.Entries[i]
		if !e.Unposted || !isTerminalStatus(e.Status) || !commandIDRe.MatchString(e.ID) || len(e.ResultJSON) == 0 {
			continue
		}
		if r.post(ctx, env, e.ID, e.ResultJSON) {
			e.Unposted = false
			changed = true
		}
	}
	if changed {
		r.save(env, led)
	}
}

func (r *commandsReconciler) save(env *Env, led *commandLedger) {
	if err := saveLedger(env.StateDir, led); err != nil {
		env.logf("manage: commands: cannot save the ledger: %v", err)
	}
}

func (r *commandsReconciler) finish(ctx context.Context, env *Env, led *commandLedger, id string, res commandResult) {
	res.FinishedAt = r.now().UnixMilli()
	led.put(ledgerEntry{ID: id, Status: res.Status, ResultJSON: ledgerResult(res), At: res.FinishedAt, Unposted: true})
	r.save(env, led)
	if r.post(ctx, env, id, res) {
		led.find(id).Unposted = false
		r.save(env, led)
	}
}

func (r *commandsReconciler) reject(ctx context.Context, env *Env, led *commandLedger, id, code string) {
	r.finish(ctx, env, led, id, commandResult{Status: cmdRejected, ErrorCode: code, StartedAt: r.now().UnixMilli()})
}

func (r *commandsReconciler) handle(ctx context.Context, env *Env, led *commandLedger, it commandItem) {
	if !commandIDRe.MatchString(it.ID) {
		env.logf("manage: commands: a command with a bad id was skipped")
		return
	}
	seen := led.find(it.ID)
	if seen != nil && isTerminalStatus(seen.Status) {
		r.handleRepost(ctx, env, led, it.ID, seen)
		return
	}
	p, args, code, ok := r.handleVerify(env, it)
	if !ok {
		r.reject(ctx, env, led, it.ID, code)
		return
	}
	if handleRestartUnderway(env, seen, p.Kind, it.ID) {
		return
	}
	started := r.now().UnixMilli()
	if !r.handleAccept(ctx, env, led, it.ID, p.Kind, seen, started) {
		return
	}
	switch p.Kind {
	case cmdResyncRules:
		r.runResync(ctx, env, led, it.ID, started)
	case cmdCollectDiagnostics:
		r.runDiagnostics(ctx, env, led, it.ID, started, args)
	case cmdRestartDaemon:
		r.runRestart(ctx, env, led, it.ID, started)
	}
}

func (r *commandsReconciler) handleRepost(ctx context.Context, env *Env, led *commandLedger, id string, seen *ledgerEntry) {
	if len(seen.ResultJSON) > 0 && r.post(ctx, env, id, seen.ResultJSON) && seen.Unposted {
		seen.Unposted = false
		r.save(env, led)
	}
}

func (r *commandsReconciler) handleVerify(env *Env, it commandItem) (p commandPayload, args int, code string, ok bool) {
	agentID, orgID := env.Identity()
	payload, err := env.Trust.Verify(it.Envelope, fleetsig.Expect{
		Kind: fleetsig.KindAgentCommand, OrgID: orgID, AgentID: agentID, Now: r.now(),
	})
	if err != nil {
		code := fleetsig.CodeOf(err)
		if code == "" {
			code = fleetsig.CodeBadEnvelope
		}
		return p, 0, code, false
	}
	if json.Unmarshal(payload, &p) != nil || p.ID != it.ID {
		return p, 0, fleetsig.CodeBadEnvelope, false
	}
	args, argsOK := parseCommandArgs(p.Kind, p.Args)
	switch p.Kind {
	case cmdRestartDaemon, cmdResyncRules, cmdCollectDiagnostics:
	default:
		return p, 0, "unknown_kind", false
	}
	if !argsOK {
		return p, 0, "bad_args", false
	}
	return p, args, "", true
}

func handleRestartUnderway(env *Env, seen *ledgerEntry, kind, id string) bool {
	if seen == nil || seen.Status != cmdAccepted || kind != cmdRestartDaemon {
		return false
	}
	m, _ := readPendingCommand(env.StateDir)
	return m != nil && m.ID == id
}

func (r *commandsReconciler) handleAccept(ctx context.Context, env *Env, led *commandLedger, id, kind string, seen *ledgerEntry, started int64) bool {
	if kind == cmdRestartDaemon {
		if err := writePendingCommand(env.StateDir, pendingCommand{ID: id, StartedAt: started}); err != nil {
			r.finish(ctx, env, led, id, commandResult{Status: cmdFailed, ErrorCode: "marker_write_failed", StartedAt: started})
			return false
		}
	}
	if seen != nil && seen.Status == cmdAccepted {
		return true
	}
	ok, refused := r.postAccepted(ctx, env, id, started)
	if !ok {
		if kind == cmdRestartDaemon {
			removePendingCommand(env.StateDir)
		}
		if refused {
			led.put(ledgerEntry{ID: id, Status: cmdRejected, At: started})
			r.save(env, led)
		}
		return false
	}
	led.put(ledgerEntry{ID: id, Status: cmdAccepted, At: started})
	r.save(env, led)
	return true
}

func parseCommandArgs(kind string, raw json.RawMessage) (logLines int, ok bool) {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || string(raw) == "null" {
		obj = map[string]json.RawMessage{}
	} else if err := json.Unmarshal(raw, &obj); err != nil {
		return 0, false
	}
	if kind != cmdCollectDiagnostics {
		return 0, len(obj) == 0
	}
	logLines = diagDefaultLines
	for k, v := range obj {
		if k != "log_lines" {
			return 0, false
		}
		n, err := strconv.Atoi(string(v))
		if err != nil || n < 0 || n > diagMaxLines {
			return 0, false
		}
		logLines = n
	}
	return logLines, true
}

func (r *commandsReconciler) runResync(ctx context.Context, env *Env, led *commandLedger, id string, started int64) {
	hash, version, count, err := r.resync(ctx)
	detail := map[string]any{"applied_hash": hash, "applied_version": version, "rule_count": count}
	if err != nil {
		code := err.Error()
		if len(code) > 64 {
			code = "resync_failed"
		}
		r.finish(ctx, env, led, id, commandResult{Status: cmdFailed, ErrorCode: code, StartedAt: started, Detail: detail})
		return
	}
	r.finish(ctx, env, led, id, commandResult{Status: cmdSucceeded, StartedAt: started, Detail: detail})
}

func (r *commandsReconciler) runDiagnostics(ctx context.Context, env *Env, led *commandLedger, id string, started int64, logLines int) {
	gz, lines, err := BuildDiagnostics(ctx, env, logLines)
	if err != nil {
		r.finish(ctx, env, led, id, commandResult{Status: cmdFailed, ErrorCode: err.Error(), StartedAt: started})
		return
	}
	r.finish(ctx, env, led, id, commandResult{
		Status: cmdSucceeded, StartedAt: started, ArtifactGzB64: gz,
		Detail: map[string]any{"log_lines": lines},
		Output: "diagnostics collected",
	})
}

func (r *commandsReconciler) runRestart(ctx context.Context, env *Env, led *commandLedger, id string, started int64) {
	if err := callRestart(ctx); err != nil {
		removePendingCommand(env.StateDir)
		code := "restart_failed"
		if err.Error() == "restart_unsupported" {
			code = "restart_unsupported"
		}
		r.finish(ctx, env, led, id, commandResult{Status: cmdFailed, ErrorCode: code, StartedAt: started})
		return
	}
	root := r.ctx
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		select {
		case <-time.After(restartTimeout):
		case <-root.Done():
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if m, _ := readPendingCommand(env.StateDir); m == nil || m.ID != id {
			return
		}
		removePendingCommand(env.StateDir)
		l, _ := loadLedger(env.StateDir)
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r.finish(bg, env, l, id, commandResult{Status: cmdFailed, ErrorCode: "restart_timeout", StartedAt: started})
	}()
}

func (r *commandsReconciler) Start(ctx context.Context, env *Env) {
	r.mu.Lock()
	r.env = env
	r.ctx = ctx
	r.mu.Unlock()
	m, err := readPendingCommand(env.StateDir)
	if err != nil {
		env.logf("manage: commands: restart marker ignored: %v", err)
		removePendingCommand(env.StateDir)
		return
	}
	if m == nil {
		return
	}
	if time.Since(time.UnixMilli(m.StartedAt)) > pendingCommandTTL {
		removePendingCommand(env.StateDir)
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		delay := startPostDelay
		for {
			if r.postRestartSucceeded(ctx, env, *m) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if delay < 5*time.Minute {
				delay *= 2
			}
		}
	}()
}

func (r *commandsReconciler) postRestartSucceeded(ctx context.Context, env *Env, m pendingCommand) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	led, _ := loadLedger(env.StateDir)
	if e := led.find(m.ID); e != nil && isTerminalStatus(e.Status) && !e.Unposted {
		removePendingCommand(env.StateDir)
		return true
	}
	res := commandResult{
		Status: cmdSucceeded, StartedAt: m.StartedAt, FinishedAt: r.now().UnixMilli(),
		Detail: map[string]any{"pid": os.Getpid()},
	}
	if !r.post(ctx, env, m.ID, res) {
		led.put(ledgerEntry{ID: m.ID, Status: cmdSucceeded, ResultJSON: ledgerResult(res), At: res.FinishedAt, Unposted: true})
		r.save(env, led)
		return false
	}
	led.put(ledgerEntry{ID: m.ID, Status: cmdSucceeded, ResultJSON: ledgerResult(res), At: res.FinishedAt})
	r.save(env, led)
	removePendingCommand(env.StateDir)
	return true
}

func (c FleetConfig) PublisherActive() bool {
	p := c.Publisher
	return p != nil && p.Enabled && p.RulesetID != "" && len(p.Sources) > 0
}
