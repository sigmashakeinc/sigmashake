package terminal

import (
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
)

const claudeExhaustedUtil = 99.5

type ClaudeAccountCandidate struct {
	Account  ClaudeAccount
	SignedIn bool
	Usage    ccusage.Detail
	Email    string
}

const ClaudeExhaustedUtil = claudeExhaustedUtil

type claudeWindow struct {
	util   float64
	resets int64
	always bool
}

func claudeWindows(d ccusage.Detail) []claudeWindow {
	var out []claudeWindow
	add := func(u *float64, resets int64, always bool) {
		if u != nil {
			out = append(out, claudeWindow{*u, resets, always})
		}
	}
	add(d.FiveHourUtil, d.FiveHourResetsAt, true)
	add(d.SevenDayUtil, d.SevenDayResetsAt, true)
	add(d.SevenDayOpusUtil, d.SevenDayOpusResetsAt, false)
	add(d.SevenDaySonnetUtil, d.SevenDaySonnetResetsAt, false)
	for i := range d.Limits {
		l := &d.Limits[i]
		add(&l.Percent, l.ResetsAt, false)
	}
	return out
}

func ClaudeUsageExhausted(d ccusage.Detail) (until time.Time, exhausted bool) {
	if !d.Known {
		return time.Time{}, false
	}
	var latest int64
	for _, w := range claudeWindows(d) {
		if w.util < claudeExhaustedUtil {
			continue
		}
		exhausted = true
		if w.resets > latest {
			latest = w.resets
		}
	}
	if latest > 0 {
		until = time.UnixMilli(latest)
	}
	return until, exhausted
}

func claudeUsageGate(d ccusage.Detail, now time.Time) (until time.Time, gated bool) {
	until, exhausted := ClaudeUsageExhausted(d)
	if !exhausted {
		return time.Time{}, false
	}
	if until.IsZero() || until.After(now) {
		return until, true
	}
	return time.Time{}, false
}

const (
	claudeMarkReal     = "real"
	claudeMarkFallback = "fallback"
)

func claudeMarkIsFallback(a ClaudeAccount) bool {
	switch a.ExhaustedKind {
	case claudeMarkFallback:
		return true
	case claudeMarkReal:
		return false
	}
	return a.LastLimitAt != 0 && a.ExhaustedUntil-a.LastLimitAt == claudeExhaustedFallback.Milliseconds()
}

func claudeMarkStale(a ClaudeAccount, d ccusage.Detail) bool {
	_, known := claudeUsageScore(d)
	_, exhausted := ClaudeUsageExhausted(d)
	if !known || exhausted {
		return false
	}
	if claudeMarkIsFallback(a) {
		return true
	}
	if d.FiveHourResetsAt <= 0 {
		return true
	}
	return d.LimitsReported && !d.Stale && d.FetchedAt > a.LastLimitAt && d.FiveHourUtil != nil
}

func ClaudeMarkStale(a ClaudeAccount, d ccusage.Detail) bool { return claudeMarkStale(a, d) }

func claudeUsageScore(d ccusage.Detail) (score float64, known bool) {
	if !d.Known {
		return 0, false
	}
	for _, w := range claudeWindows(d) {
		if !w.always && w.util < claudeExhaustedUtil {
			continue
		}
		if !known || w.util > score {
			score = w.util
		}
		known = true
	}
	return score, known
}

func claudeAccountLess(a, b ClaudeAccount) bool {
	if a.Order != b.Order {
		return a.Order < b.Order
	}
	return a.ID < b.ID
}

const claudeRotationMinLeft = 25

const (
	claudeTierUsable = iota
	claudeTierRest
)

type claudeSelectKey struct {
	tier   int
	weekly int64
	reset  int64
	score  float64
	last   bool
	idle   bool
	known  bool
}

func claudeWeeklyReset(d ccusage.Detail, now time.Time) int64 {
	nowMs := now.UnixMilli()
	if d.SevenDayResetsAt > nowMs {
		return d.SevenDayResetsAt
	}
	var best int64
	for _, resets := range claudeOpenWeeklyResets(d) {
		if resets > nowMs && (best == 0 || resets < best) {
			best = resets
		}
	}
	return best
}

func claudeOpenWeeklyResets(d ccusage.Detail) []int64 {
	var out []int64
	for _, w := range []struct {
		util   *float64
		resets int64
	}{{d.SevenDayOpusUtil, d.SevenDayOpusResetsAt}, {d.SevenDaySonnetUtil, d.SevenDaySonnetResetsAt}} {
		if w.util != nil && *w.util < claudeExhaustedUtil {
			out = append(out, w.resets)
		}
	}
	for _, l := range d.Limits {
		if l.Group == "weekly" && l.Percent < claudeExhaustedUtil {
			out = append(out, l.ResetsAt)
		}
	}
	return out
}

func claudeWeeklyResetMin(d ccusage.Detail, now time.Time) int64 {
	if ms := claudeWeeklyReset(d, now); ms > 0 {
		return (ms + 30000) / 60000
	}
	return 0
}

func claudeKeyOf(c ClaudeAccountCandidate, now time.Time) claudeSelectKey {
	score, known := claudeUsageScore(c.Usage)
	if !known {
		return claudeSelectKey{tier: claudeTierRest}
	}
	d := c.Usage
	key := claudeSelectKey{tier: claudeTierUsable, weekly: claudeWeeklyResetMin(d, now)}
	switch {
	case d.FiveHourResetsAt <= now.UnixMilli():
		key.idle = true
		return key
	case d.FiveHourUtil != nil && *d.FiveHourUtil <= 100-claudeRotationMinLeft:
		key.reset = d.FiveHourResetsAt
		return key
	}
	return claudeSelectKey{tier: claudeTierRest, score: score, known: true}
}

func claudeKeyCmp(a, b claudeSelectKey) int {
	switch {
	case a.last != b.last:
		return claudeCmpFirst(!a.last)
	case a.tier != b.tier:
		return a.tier - b.tier
	case a.tier == claudeTierUsable:
		return claudeUsableCmp(a, b)
	case a.known != b.known:
		return claudeCmpFirst(a.known)
	case a.score != b.score:
		return claudeCmpFirst(a.score < b.score)
	}
	return 0
}

func claudeUsableCmp(a, b claudeSelectKey) int {
	switch {
	case (a.weekly == 0) != (b.weekly == 0):
		return claudeCmpFirst(a.weekly != 0)
	case a.weekly != b.weekly:
		return claudeCmpFirst(a.weekly < b.weekly)
	case a.idle != b.idle:
		return claudeCmpFirst(!a.idle)
	case a.reset != b.reset:
		return claudeCmpFirst(a.reset < b.reset)
	}
	return 0
}

func claudeCmpFirst(aFirst bool) int {
	if aFirst {
		return -1
	}
	return 1
}

func SelectClaudeAccount(cands []ClaudeAccountCandidate, now time.Time, exclude []string) (ClaudeAccount, bool) {
	return SelectClaudeAccountPrefer(cands, now, exclude, "")
}

func SelectClaudeAccountPrefer(cands []ClaudeAccountCandidate, now time.Time, exclude []string, preferID string) (ClaudeAccount, bool) {
	return selectClaudeAccount(cands, now, exclude, preferID, nil)
}

func claudeSelectable(c ClaudeAccountCandidate, now time.Time) bool {
	if !c.Account.Enabled || !c.SignedIn {
		return false
	}
	if c.Account.ExhaustedUntil > now.UnixMilli() && !claudeMarkStale(c.Account, c.Usage) {
		return false
	}
	_, gated := claudeUsageGate(c.Usage, now)
	return !gated
}

func selectClaudeAccount(cands []ClaudeAccountCandidate, now time.Time, exclude []string, preferID string, load map[string]int) (ClaudeAccount, bool) {
	skip := make(map[string]struct{}, len(exclude))
	for _, id := range exclude {
		skip[id] = struct{}{}
	}
	var (
		best    ClaudeAccount
		bestKey claudeSelectKey
		found   bool
	)
	for _, c := range cands {
		if _, ok := skip[c.Account.ID]; ok || !claudeSelectable(c, now) {
			continue
		}
		key := claudeKeyOf(c, now)
		key.last = c.Account.LastResort
		if !found || claudeCandidateBetter(c.Account, key, best, bestKey, preferID, load) {
			best, bestKey, found = c.Account, key, true
		}
	}
	return best, found
}

type ClaudeNextPick struct {
	ID              string
	WeeklyResetsAt  int64
	WeeklyPct       *float64
	SessionResetsAt int64
	SessionPct      *float64
	Reason          string
}

func NextClaudeAccount(cands []ClaudeAccountCandidate, now time.Time, load map[string]int) (ClaudeNextPick, bool) {
	best, ok := selectClaudeAccount(cands, now, nil, "", load)
	if !ok {
		return ClaudeNextPick{}, false
	}
	selectable := 0
	var d ccusage.Detail
	for _, c := range cands {
		if claudeSelectable(c, now) {
			selectable++
		}
		if c.Account.ID == best.ID {
			d = c.Usage
		}
	}
	key := claudeKeyOf(ClaudeAccountCandidate{Usage: d}, now)
	reason := "weekly resets soonest"
	switch {
	case key.tier != claudeTierUsable:
		reason = "no account has 5-hour room; least used"
	case selectable == 1:
		reason = "only usable account"
	case key.weekly == 0:
		reason = "weekly reset unknown"
	}
	return ClaudeNextPick{
		ID: best.ID, WeeklyResetsAt: claudeWeeklyReset(d, now), WeeklyPct: d.SevenDayUtil,
		SessionResetsAt: max(d.FiveHourResetsAt, 0), SessionPct: d.FiveHourUtil, Reason: reason,
	}, true
}

func claudeCandidateBetter(c ClaudeAccount, key claudeSelectKey, best ClaudeAccount, bestKey claudeSelectKey, preferID string, load map[string]int) bool {
	switch cmp := claudeKeyCmp(key, bestKey); {
	case cmp != 0:
		return cmp < 0
	case load != nil && load[c.ID] != load[best.ID]:
		return load[c.ID] < load[best.ID]
	case preferID != "" && (c.ID == preferID) != (best.ID == preferID):
		return c.ID == preferID
	}
	return claudeAccountLess(c, best)
}

func EarliestClaudeReset(cands []ClaudeAccountCandidate, now time.Time) (accountID string, at time.Time, ok bool) {
	var best ClaudeAccount
	for _, c := range cands {
		if !c.Account.Enabled || !c.SignedIn {
			continue
		}
		t, has := claudeResetAt(c, now)
		if !has {
			continue
		}
		if !ok || t.Before(at) || (t.Equal(at) && claudeAccountLess(c.Account, best)) {
			best, at, ok = c.Account, t, true
		}
	}
	return best.ID, at, ok
}

func claudeResetAt(c ClaudeAccountCandidate, now time.Time) (t time.Time, has bool) {
	if c.Account.ExhaustedUntil > now.UnixMilli() {
		return time.UnixMilli(c.Account.ExhaustedUntil), true
	}
	if until, gated := claudeUsageGate(c.Usage, now); gated && !until.IsZero() {
		return until, true
	}
	return time.Time{}, false
}

type ShellFamily int

const (
	ShellPOSIX ShellFamily = iota
	ShellPowerShell
	ShellFish
)

func ShellFamilyFor(shellPref, goos string) ShellFamily {
	if goos == "windows" {
		return ShellPowerShell
	}
	base := strings.ToLower(shellPref)
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".exe")
	if base == "pwsh" || base == "powershell" {
		return ShellPowerShell
	}
	return ShellPOSIX
}

func RunningShellFamily(shellPref, goos string) ShellFamily {
	if goos == "windows" {
		return ShellFamilyFor(shellPref, goos)
	}
	return ShellPOSIX
}

const powerShellQuoteChars = "'\u2018\u2019\u201a\u201b"

func QuoteForShell(f ShellFamily, s string) string {
	if f == ShellPowerShell {
		var b strings.Builder
		b.Grow(len(s) + 2)
		b.WriteByte('\'')
		for _, r := range s {
			b.WriteRune(r)
			if strings.ContainsRune(powerShellQuoteChars, r) {
				b.WriteRune(r)
			}
		}
		b.WriteByte('\'')
		return b.String()
	}
	if f == ShellFish {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `'\''`).Replace(s) + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func ClaudeAccountCommand(f ShellFamily, configDir, cmd string) string {
	if f == ShellPowerShell {
		if configDir == "" {
			return "Remove-Item Env:CLAUDE_CONFIG_DIR -ErrorAction SilentlyContinue; " + cmd
		}
		return "$env:CLAUDE_CONFIG_DIR=" + QuoteForShell(f, configDir) + "; " + cmd
	}
	if configDir == "" {
		return cmd
	}
	return "CLAUDE_CONFIG_DIR=" + QuoteForShell(f, configDir) + " " + cmd
}

func ClaudeLoginCommand(f ShellFamily, a ClaudeAccount) string {
	return ClaudeAccountCommand(f, a.ConfigDir, "claude auth login")
}
