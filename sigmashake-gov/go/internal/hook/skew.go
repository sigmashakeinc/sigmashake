package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/buildinfo"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var SelfCommitUnix int64

var SelfCommitUnixFn func() int64

var (
	selfCommitOnce     sync.Once
	selfCommitResolved atomic.Int64
)

func selfCommitUnix() int64 {
	if SelfCommitUnix > 0 {
		return SelfCommitUnix
	}
	if SelfCommitUnixFn != nil {
		selfCommitOnce.Do(func() { selfCommitResolved.Store(SelfCommitUnixFn()) })
	}
	return selfCommitResolved.Load()
}

var skewLocalEval = evalLocalFallback

const (
	newerLogSuffix = ".newer"
	olderLogSuffix = ".older"
)

var skewNoted sync.Map

type skewKind int

const (
	skewNone skewKind = iota
	skewDaemonOlder
	skewDaemonNewer
)

func classifySkew(b *wire.DaemonBuild) skewKind {
	self := selfCommitUnix()
	if self <= 0 {
		return skewNone
	}
	if b == nil {
		return skewDaemonOlder
	}
	if allow, _ := buildinfo.Decide(b.CommitUnix, self); !allow {
		return skewDaemonNewer
	}
	if b.CommitUnix > 0 && b.CommitUnix < self {
		return skewDaemonOlder
	}
	if b.ImageStale && (b.Version != SelfVersion || b.CommitUnix != self) {
		return skewDaemonOlder
	}
	return skewNone
}

func skewVerdict(req *wire.Request, opts EvalOptions, res *wire.EvalResult, hard time.Time) (out *wire.EvalResult, ok bool, kind skewKind, viaLocal bool) {
	if res == nil {
		return res, false, skewNone, false
	}
	kind = classifySkew(res.DaemonBuild)
	switch kind {
	case skewDaemonNewer:
		noteSkew(opts, newerLogSuffix, res.DaemonBuild)
		return res, true, kind, false
	case skewDaemonOlder:
		logv(opts, "skew: the daemon runs an older build than this hook; evaluating in process")
		since := time.Now().Add(-daemonTimeout).Unix()
		startRefresh(opts)
		noteSkew(opts, olderLogSuffix, res.DaemonBuild)
		localOpts := opts
		localOpts.LocalFinalAuditOwner = true
		local, localOK := skewLocalEval(req, localOpts)
		if !localOK {
			if !isPermissiveDecision(res.Decision) {
				return res, true, kind, true
			}
			return nil, false, kind, true
		}
		if skewRank(local.Decision) > skewRank(res.Decision) {
			final := carryDegraded(local, res)
			skewWriteAudit(req, final, opts.evalStart)
			supersedeForeignAuditUntil(opts, req, res, since, hard)
			return final, true, kind, true
		}
		return res, true, kind, true
	}
	return res, true, kind, false
}

func skewRank(decision string) int {
	if decision == wire.Force {
		decision = wire.Block
	}
	return wire.Strictness(decision)
}

func isPermissiveDecision(decision string) bool {
	switch decision {
	case wire.Allow, wire.Log, wire.Shadow:
		return true
	}
	return false
}

func carryDegraded(local, daemon *wire.EvalResult) *wire.EvalResult {
	if !daemon.Degraded || !isPermissiveDecision(daemon.Decision) || !isPermissiveDecision(local.Decision) {
		return local
	}
	out := *local
	out.Degraded = true
	out.DegradedKnown = true
	if daemon.DegradedReason != "" {
		out.DegradedReason = daemon.DegradedReason
	}
	return &out
}

var skewWriteAudit = writeLocalSkewAudit

func writeLocalSkewAudit(req *wire.Request, res *wire.EvalResult, evalStart time.Time) {
	ctx, cancel := fallbackContext(evalStart)
	defer cancel()
	input := req.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	database, err := openBounded(ctx, config.DBPath())
	if err != nil {
		spoolLocalAudit(fallbackRandomUUID(), req, input, res)
		return
	}
	defer closeBounded(ctx, database)
	fallbackWriteAudit(ctx, database, req, input, res)
}

func EvalViaDaemonChecked(req *wire.Request, opts EvalOptions) (*wire.EvalResult, bool) {
	res, ok := EvalViaDaemon(req, opts)
	if !ok {
		return nil, false
	}
	out, ok, _, _ := skewVerdict(req, opts, res, time.Time{})
	return out, ok
}

func startRefresh(opts EvalOptions) {
	if !healSupported || os.Getenv("SSG_NO_AUTOSTART") != "" {
		return
	}
	if startDaemonLocked(opts, ownDaemonSpawnArgs(daemonRefreshArgs()), claimHealStamp) {
		logv(opts, "skew: a daemon refresh is running or was just started")
	}
}

func noteSkew(opts EvalOptions, suffix string, b *wire.DaemonBuild) {
	desc := "names no build (it is older than the build field)"
	memKey := suffix + "/none"
	if b != nil {
		memKey = suffix + "/" + b.Version + "/" + strconv.FormatInt(b.CommitUnix, 10) + "/" + b.BuildID
		desc = fmt.Sprintf("runs build %s (commit time %d)", b.Version, b.CommitUnix)
	}
	if _, seen := skewNoted.LoadOrStore(memKey, struct{}{}); seen {
		return
	}
	key := daemonPIDLine()
	if key == "" {
		key = memKey
	}
	marker := config.DaemonSocketPath() + suffix
	if raw, err := readSmallRegularFile(marker, swapMarkerMaxBytes); err == nil && strings.TrimSpace(string(raw)) == key {
		return
	}
	order, action := "newer", "The hook uses the daemon verdict."
	if suffix != newerLogSuffix {
		order, action = "older", "The hook evaluates in process. It asks the daemon to refresh."
	}
	line := fmt.Sprintf("hook: the daemon (%s) %s, which is %s than this hook (%s, commit time %d). %s",
		key, desc, order, SelfVersion, selfCommitUnix(), action)
	logv(opts, "skew: %s", line)
	if os.WriteFile(marker, []byte(key+"\n"), 0o600) != nil {
		return
	}
	logPath := config.DaemonLogPath()
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = fmt.Fprintln(f, line)
		_ = f.Close()
	}
}

func daemonPIDLine() string {
	raw, err := readSmallRegularFile(config.DaemonPIDPath(), pidFileMaxBytes)
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	return strings.TrimSpace(first)
}

func withBuild(req *wire.Request) *wire.Request {
	self := selfCommitUnix()
	if req == nil || req.ClientBuild != nil || self <= 0 {
		return req
	}
	cp := *req
	cp.ClientBuild = &wire.ClientBuild{Version: SelfVersion, CommitUnix: self}
	return &cp
}
