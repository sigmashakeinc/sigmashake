package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	sessionOverlayMaxBytes = 256 << 10

	sessionOverlayMaxEntries = 128

	sessionOverlayStatThrottle = 200 * time.Millisecond
)

type sessionOverlayEntry struct {
	path      string
	checkedAt time.Time
	exists    bool
	mod       int64
	size      int64
	eval      evaluator
}

type sessionOverlay struct {
	mu    sync.Mutex
	cache map[string]*sessionOverlayEntry
}

func combineSessionOverlay(base, overlay *wire.EvalResult) *wire.EvalResult {
	if overlay == nil {
		return base
	}
	if base == nil {
		return overlay
	}
	if wire.Strictness(overlay.Decision) > wire.Strictness(base.Decision) {
		return overlay
	}
	return base
}

func (d *Daemon) applySessionOverlay(req *reqIn, input json.RawMessage, res *wire.EvalResult) *wire.EvalResult {
	sessionID := req.sessionID()
	if sessionID == "" {
		return res
	}
	ov, path := d.sessionOverlayFor(sessionID)
	if ov == nil {
		return res
	}
	out := res
	overlayRes, matched, err := evalWithCwd(ov, req.Tool, input, req.PID, req.Cwd, config.HookRuleWriteEnforcement())
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "daemon: session overlay eval error (%s): %v\n", path, err)
	case matched:
		out = combineSessionOverlay(res, overlayRes)
	}
	if out != nil {
		out.SessionRuleset = path
	}
	return out
}

func (d *Daemon) sessionOverlayFor(sessionID string) (evaluator, string) {
	path, ok := config.SessionRulesPath(sessionID)
	if !ok {
		return nil, ""
	}

	o := &d.sessionRules
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.refreshLocked(sessionID, path)
}

func (o *sessionOverlay) refreshLocked(sessionID, path string) (evaluator, string) {
	if o.cache == nil {
		o.cache = make(map[string]*sessionOverlayEntry)
	}

	now := time.Now()
	entry := o.cache[sessionID]
	if entry != nil && now.Sub(entry.checkedAt) < sessionOverlayStatThrottle {
		return entry.result()
	}
	if entry == nil {
		o.evictLocked()
		entry = &sessionOverlayEntry{path: path}
		o.cache[sessionID] = entry
	}
	entry.checkedAt = now
	return entry.reloadIfChanged(path)
}

func (e *sessionOverlayEntry) reloadIfChanged(path string) (evaluator, string) {
	fi, statErr := os.Stat(path)
	if statErr != nil || fi.IsDir() {
		e.exists, e.mod, e.size = false, 0, 0
		e.shutdown()
		return nil, ""
	}
	if e.exists && fi.ModTime().UnixNano() == e.mod && fi.Size() == e.size {
		return e.result()
	}
	e.exists, e.mod, e.size = true, fi.ModTime().UnixNano(), fi.Size()
	e.shutdown()
	e.eval = loadSessionOverlayEval(path, fi.Size())
	return e.result()
}

func (e *sessionOverlayEntry) result() (evaluator, string) {
	if e.eval == nil {
		return nil, ""
	}
	return e.eval, e.path
}

func (e *sessionOverlayEntry) shutdown() {
	if e.eval != nil {
		e.eval.Shutdown()
		e.eval = nil
	}
}

func (o *sessionOverlay) evictLocked() {
	if len(o.cache) < sessionOverlayMaxEntries {
		return
	}
	oldestKey := ""
	var oldest time.Time
	for key, entry := range o.cache {
		if oldestKey == "" || entry.checkedAt.Before(oldest) {
			oldestKey, oldest = key, entry.checkedAt
		}
	}
	if oldestKey != "" {
		o.cache[oldestKey].shutdown()
		delete(o.cache, oldestKey)
	}
}

func loadSessionOverlayEval(path string, size int64) evaluator {
	if size > sessionOverlayMaxBytes {
		fmt.Fprintf(os.Stderr, "daemon: session overlay %s ignored: %d bytes exceeds the %d-byte cap\n",
			path, size, sessionOverlayMaxBytes)
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: session overlay %s unreadable: %v\n", path, err)
		return nil
	}
	parsed, ok := parseSessionOverlay(path, string(data))
	if !ok {
		return nil
	}

	dbRules := make([]db.Rule, 0, len(parsed))
	meta := make([]engine.RuleMeta, 0, len(parsed))
	for _, pr := range parsed {
		if overlayRuleSkipped(path, pr) {
			continue
		}
		rule, cerr := sessionParsedRuleToDBRule(pr)
		if cerr != nil {
			fmt.Fprintf(os.Stderr, "daemon: session overlay %s: skipped rule %q: %v\n", path, pr.ID, cerr)
			continue
		}
		dbRules = append(dbRules, rule)
		meta = append(meta, sessionRuleMeta(pr))
	}
	if len(dbRules) == 0 {
		return nil
	}

	adapter := goengine.NewConfiguredGoEvalAdapter()
	if err := adapter.LoadRulesFromDB(dbRules, meta, true); err != nil {
		fmt.Fprintf(os.Stderr, "daemon: session overlay %s failed to load (ignored): %v\n", path, err)
		return nil
	}
	return adapter
}

func overlayRuleSkipped(path string, pr rules.ParsedRule) bool {
	if pr.Ambient || !pr.Enabled {
		return true
	}
	if wire.IsBuiltinBlockID(pr.ID) {
		fmt.Fprintf(os.Stderr, "daemon: session overlay %s: refused rule %q: its id uses a reserved built-in block prefix\n", path, pr.ID)
		return true
	}
	return false
}

func parseSessionOverlay(path, text string) ([]rules.ParsedRule, bool) {
	parsed, bad, whole := rules.ParseLenient(text, path, rules.HeaderVersion(text) == 2)
	for i, re := range bad {
		if whole && i == len(bad)-1 {
			fmt.Fprintf(os.Stderr, "daemon: session overlay %s unparseable (ignored): %v\n", path, re)
			return nil, false
		}
		fmt.Fprintf(os.Stderr, "daemon: session overlay %s: skipped rule %q: %v\n", path, re.RuleID, re)
	}
	return parsed, true
}

func sessionParsedRuleToDBRule(pr rules.ParsedRule) (db.Rule, error) {
	groupsJSON, err := pr.GroupsJSON()
	if err != nil {
		return db.Rule{}, err
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	rule := db.Rule{
		ID:       pr.ID,
		Priority: pr.Priority,
		Severity: pr.Severity,
		Decision: pr.Decision,
		Target:   pr.Target,
		Groups:   groupsJSON,
		Message:  pr.Message,
		Enabled:  enabled,
	}
	for _, field := range []struct {
		value string
		dst   **string
	}{
		{pr.Prompt, &rule.Prompt},
		{pr.Substitute, &rule.Substitute},
		{pr.Context, &rule.Context},
		{pr.SourceFile, &rule.SourceFile},
		{pr.Category, &rule.Category},
	} {
		if field.value != "" {
			v := field.value
			*field.dst = &v
		}
	}
	if len(pr.Tags) > 0 {
		if tagsJSON, terr := rules.MarshalStringArray(pr.Tags); terr == nil {
			rule.Tags = &tagsJSON
		}
	}
	return rule, nil
}

func sessionRuleMeta(pr rules.ParsedRule) engine.RuleMeta {
	return engine.RuleMeta{
		Message:    pr.Message,
		Substitute: sessionRawJSON(pr.Substitute),
		Run:        sessionRawJSON(pr.Run),
		Webhook:    pr.Webhook,
	}
}

func sessionRawJSON(value string) json.RawMessage {
	if value == "" {
		return nil
	}
	if json.Valid([]byte(value)) {
		return json.RawMessage(value)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return json.RawMessage(encoded)
}
