package daemon

import (
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	guardPrefixLoop   = "loop guard:"
	guardPrefixThrash = "thrash guard:"
	guardPrefixRate   = "rate limit:"
)

type liveCounters struct {
	loopGuardBlocks  atomic.Int64
	rateLimitTrips   atomic.Int64
	connectionErrors atomic.Int64
	ruleReloads      atomic.Int64
	lastRuleReloadMs atomic.Int64
	lastLoadMs       atomic.Int64
	rulesSkipped     atomic.Int64
	coveragePct      atomic.Int64
	loadReported     atomic.Bool
}

func (c *liveCounters) countGuardBlock(res *wire.EvalResult) {
	if res == nil || res.Decision != wire.Block || (res.RuleID != "" && !wire.IsBuiltinBlockID(res.RuleID)) {
		return
	}
	switch {
	case strings.HasPrefix(res.Reason, guardPrefixLoop), strings.HasPrefix(res.Reason, guardPrefixThrash):
		c.loopGuardBlocks.Add(1)
	case strings.HasPrefix(res.Reason, guardPrefixRate):
		c.rateLimitTrips.Add(1)
	}
}

func (c *liveCounters) countConnReadError(err error) {
	if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrDeadlineExceeded) {
		c.connectionErrors.Add(1)
	}
}

func (c *liveCounters) recordLoad(atStartup bool, now time.Time, rep *goengine.RuleLoadReport) {
	ms := now.UnixMilli()
	c.lastLoadMs.Store(ms)
	if !atStartup {
		c.ruleReloads.Add(1)
		c.lastRuleReloadMs.Store(ms)
	}
	if rep == nil {
		return
	}
	c.rulesSkipped.Store(int64(rep.Enabled - rep.Accepted))
	pct := 0
	if rep.Enabled > 0 {
		pct = int(math.Round(100 * float64(rep.Accepted) / float64(rep.Enabled)))
	}
	c.coveragePct.Store(int64(pct))
	c.loadReported.Store(true)
}

func (c *liveCounters) addTo(snap map[string]any) {
	snap["loop_guard_blocks"] = c.loopGuardBlocks.Load()
	snap["rate_limit_trips"] = c.rateLimitTrips.Load()
	snap["connection_errors"] = c.connectionErrors.Load()
	snap["rule_reloads"] = c.ruleReloads.Load()
	snap["last_rule_reload_at"] = c.lastRuleReloadMs.Load()
	if ms := c.lastLoadMs.Load(); ms > 0 {
		snap["last_load_at"] = ms
	}
	if c.loadReported.Load() {
		snap["rules_skipped"] = c.rulesSkipped.Load()
		snap["coverage_pct"] = c.coveragePct.Load()
	}
}
