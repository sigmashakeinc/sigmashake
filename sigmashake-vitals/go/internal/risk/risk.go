package risk

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	BandWatchMin    = 30
	BandRiskMin     = 60
	BandCriticalMin = 85
)

const (
	wCPUSharePerPct = 0.8

	wRSSBaseMB = 0.015

	wRSSSwapAmpMB = 0.05

	swapInRateMaxPPS  = 20000.0
	swapOutRateMaxPPS = 20000.0

	swapOccupancyCeilingPct = 90.0

	psiMemPressureThreshold = 10.0

	psiMemFullThreshold = 5.0

	swapNudgeStartPct = 50.0
	swapNudgeDivisor  = 4.0
	swapNudgeMaxPts   = 10.0
	swapNudgeMinRSSMB = 500

	swapWarnThresholdPct = 50.0

	psiMemWarnThreshold = 30.0

	wGateHolderHotCPU = 25

	hotCPUThreshold = 60.0

	wLargeProcTree = 8

	largeProcTreeThreshold = 20

	wSustainedHighCPU = 12

	sustainedHighCPUThreshold = 200.0

	lowConfidenceCap = 59

	cpuShareMinPts = 0.5
)

const (
	FactorCPUShare      = "cpu_share"
	FactorRSS           = "rss"
	FactorGateHolderHot = "gate_holder_hot"
	FactorLargeProcTree = "large_proc_tree"
	FactorSustainedCPU  = "sustained_cpu"
)

const (
	CapClamp100      = "clamp_100"
	CapLowConfidence = "low_confidence"
)

func Score(host vmodel.Host, s vmodel.Session, gates []vmodel.Gate) vmodel.RiskScore {
	cpu, cpuPts, cpuWhy := cpuShareFactor(host, s)
	rss, rssPts, rssWhy := rssMemFactor(host, s)
	gate, gatePts, gateWhy := gateHolderFactor(host, s, gates)
	tree, treePts, treeWhy := procTreeFactor(s)
	sust, sustPts, sustWhy := sustainedCPUFactor(s)

	raw := cpuPts + rssPts + gatePts + treePts + sustPts

	var reasons []string
	for _, why := range []string{cpuWhy, rssWhy, gateWhy, treeWhy, sustWhy} {
		if why != "" {
			reasons = append(reasons, why)
		}
	}

	score, capName := clampScore(raw, s.Confidence)
	if capName == CapLowConfidence {
		reasons = append(reasons,
			fmt.Sprintf("capped at watch: confidence=%s (cannot safely escalate)", s.Confidence))
	}
	if len(reasons) == 0 {
		reasons = []string{"no significant resource pressure"}
		if s.CPUUnknown {
			reasons = []string{"no significant resource pressure (CPU not measured yet)"}
		}
	}

	return vmodel.RiskScore{
		Score:   score,
		Band:    scoreToBand(score),
		Reasons: reasons,
		Raw:     round1(raw),
		Cap:     capName,
		Factors: []vmodel.RiskFactor{cpu, rss, gate, tree, sust},
	}
}

func clampScore(raw float64, conf vmodel.Confidence) (int, string) {
	var capName string
	score := int(raw)
	if score > 100 {
		score = 100
		capName = CapClamp100
	}
	if score < 0 {
		score = 0
	}
	if conf != vmodel.ConfHigh && score > lowConfidenceCap {
		score = lowConfidenceCap
		capName = CapLowConfidence
	}
	return score, capName
}

const cpuUnknownFormula = "CPU not measured yet (no earlier sample): factor skipped"

func cpuUnknownFor(pids []int, byPID map[int]vmodel.Proc) bool {
	found := false
	for _, pid := range pids {
		p, ok := byPID[pid]
		if !ok {
			continue
		}
		if p.CPUKnown {
			return false
		}
		found = true
	}
	return found
}

func cpuShareFactor(host vmodel.Host, s vmodel.Session) (vmodel.RiskFactor, float64, string) {
	hostCapPct := float64(host.NumCPU) * 100.0
	f := vmodel.RiskFactor{
		Key: FactorCPUShare, Label: "CPU share of host", Unit: "%",
		Formula: "no session CPU or no host CPU count: adds nothing",
	}
	if s.CPUUnknown {
		f.Formula = cpuUnknownFormula
		return f, 0, ""
	}
	if hostCapPct <= 0 || s.CPUPct <= 0 {
		return f, 0, ""
	}
	sharePct := (s.CPUPct / hostCapPct) * 100.0
	contrib := sharePct * wCPUSharePerPct
	f.Value = round1(sharePct)
	if contrib <= cpuShareMinPts {
		f.Formula = fmt.Sprintf(
			"uses %.1f%% of %.0f%% host capacity × %g pts per %% = %.1f pts, not above %g pts: adds nothing",
			sharePct, hostCapPct, wCPUSharePerPct, contrib, cpuShareMinPts)
		return f, 0, ""
	}
	f.Fired = true
	f.Points = round1(contrib)
	f.Formula = fmt.Sprintf(
		"uses %.1f%% of %.0f%% host capacity × %g pts per %% (counts only above %g pts)",
		sharePct, hostCapPct, wCPUSharePerPct, cpuShareMinPts)
	why := fmt.Sprintf("CPU: session uses %.1f%% of host capacity (%.0f%% / %.0f%%)",
		sharePct, s.CPUPct, hostCapPct)
	return f, contrib, why
}

func rssMemFactor(host vmodel.Host, s vmodel.Session) (vmodel.RiskFactor, float64, string) {
	f := vmodel.RiskFactor{
		Key: FactorRSS, Label: "Resident memory", Unit: "MiB",
		Value:   round1(float64(s.RSSMB)),
		Formula: "no resident memory measured: adds nothing",
	}
	if s.RSSMB <= 0 {
		return f, 0, ""
	}
	mp := memPressureOf(host)

	rssWeight := wRSSBaseMB
	if mp.any() {
		rssWeight += wRSSSwapAmpMB
	}
	contrib := float64(s.RSSMB) * rssWeight
	nudge := 0.0
	if !mp.any() {
		nudge = swapNudgePts(host, s.RSSMB)
	}
	contrib += nudge

	f.Fired = true
	f.Points = round1(contrib)
	f.Formula = rssFormula(s.RSSMB, rssWeight, mp)
	if nudge > 0 {
		f.Formula += fmt.Sprintf(" +%.1f host swap %.1f%% full (RSS >= %d MiB)",
			nudge, host.Mem.SwapUsedPct, swapNudgeMinRSSMB)
	}

	var why string
	switch {
	case mp.any():
		why = fmt.Sprintf("RSS: %d MiB under memory pressure (%s)", s.RSSMB, mp.firedText())
	case s.RSSMB >= 500:
		why = fmt.Sprintf("RSS: %d MiB", s.RSSMB)
	}
	if nudge > 0 {
		if why == "" {
			why = fmt.Sprintf("RSS: %d MiB", s.RSSMB)
		}
		why += fmt.Sprintf("; host swap %.1f%% full", host.Mem.SwapUsedPct)
	}
	return f, contrib, why
}

func swapNudgePts(host vmodel.Host, rssMB int64) float64 {
	m := host.Mem
	if !host.Supports(vmodel.MetricSwap) || m.SwapTotalMB <= 0 ||
		m.SwapUsedPct < swapNudgeStartPct || rssMB < swapNudgeMinRSSMB {
		return 0
	}
	return math.Min(swapNudgeMaxPts, (m.SwapUsedPct-swapNudgeStartPct)/swapNudgeDivisor)
}

const (
	naPSI      = "PSI n/a on this OS"
	naSwapRate = "swap rate n/a on this OS"
	naSwap     = "swap n/a on this OS"
)

type memPressure struct {
	psi, psiFull, swapIn, swapOut, swapFull bool
	host                                    vmodel.Host
}

func memPressureOf(host vmodel.Host) memPressure {
	m := host.Mem
	psiOK := host.Supports(vmodel.MetricPSI)
	rateOK := host.Supports(vmodel.MetricSwapRate)
	swapOK := host.Supports(vmodel.MetricSwap)
	return memPressure{
		host:     host,
		psi:      psiOK && host.PSI.MemSome10 >= psiMemPressureThreshold,
		psiFull:  psiOK && host.PSI.MemFull10 >= psiMemFullThreshold,
		swapIn:   rateOK && m.SwapRateKnown && m.SwapInPPS > swapInRateMaxPPS,
		swapOut:  rateOK && m.SwapRateKnown && m.SwapOutPPS > swapOutRateMaxPPS,
		swapFull: swapOK && m.SwapTotalMB > 0 && m.SwapUsedPct >= swapOccupancyCeilingPct,
	}
}

func (m memPressure) any() bool {
	return m.psi || m.psiFull || m.swapIn || m.swapOut || m.swapFull
}

func (m memPressure) firedText() string {
	var parts []string
	if m.psi {
		parts = append(parts, fmt.Sprintf("PSI mem %.1f%% ≥ %.0f%%", m.host.PSI.MemSome10, psiMemPressureThreshold))
	}
	if m.psiFull {
		parts = append(parts, fmt.Sprintf("PSI mem full %.1f%% ≥ %.0f%%", m.host.PSI.MemFull10, psiMemFullThreshold))
	}
	if m.swapIn {
		parts = append(parts, fmt.Sprintf("swap-in %.0f pages/s > %.0f", m.host.Mem.SwapInPPS, swapInRateMaxPPS))
	}
	if m.swapOut {
		parts = append(parts, fmt.Sprintf("swap-out %.0f pages/s > %.0f", m.host.Mem.SwapOutPPS, swapOutRateMaxPPS))
	}
	if m.swapFull {
		parts = append(parts, fmt.Sprintf("swap %.1f%% full ≥ %.0f%%", m.host.Mem.SwapUsedPct, swapOccupancyCeilingPct))
	}
	return strings.Join(parts, " and ")
}

func (m memPressure) quietText() string {
	h := m.host
	psi := naPSI
	if h.Supports(vmodel.MetricPSI) {
		psi = fmt.Sprintf("PSI mem %.1f%% < %.0f%%", h.PSI.MemSome10, psiMemPressureThreshold)
	}
	rate := naSwapRate
	if h.Supports(vmodel.MetricSwapRate) {
		rate = "swap rate not measured yet"
		if h.Mem.SwapRateKnown {
			rate = fmt.Sprintf("swap-in %.0f and swap-out %.0f pages/s, not above %.0f",
				h.Mem.SwapInPPS, h.Mem.SwapOutPPS, swapInRateMaxPPS)
		}
	}
	swap := naSwap
	if h.Supports(vmodel.MetricSwap) {
		swap = fmt.Sprintf("swap %.1f%% full < %.0f%%", h.Mem.SwapUsedPct, swapOccupancyCeilingPct)
	}
	return fmt.Sprintf("%s, %s, %s", psi, rate, swap)
}

func gateHolderFactor(host vmodel.Host, s vmodel.Session, gates []vmodel.Gate) (vmodel.RiskFactor, float64, string) {
	holds := holdsGateSlot(s.PIDs, gates)
	hot := host.CPU.TotalPct >= hotCPUThreshold
	f := vmodel.RiskFactor{
		Key: FactorGateHolderHot, Label: "Holds a build-gate slot while host CPU is hot", Unit: "%",
		Value:     round1(host.CPU.TotalPct),
		Threshold: hotCPUThreshold,
	}
	holdText := "no session PID holds a build-gate slot"
	if holds {
		holdText = "a session PID holds a build-gate slot"
	}
	switch {
	case hot && holds:
		f.Fired = true
		f.Points = wGateHolderHotCPU
		f.Formula = fmt.Sprintf("%s and host CPU %.1f%% ≥ %.0f%%: adds %d pts",
			holdText, host.CPU.TotalPct, hotCPUThreshold, wGateHolderHotCPU)
		why := fmt.Sprintf("holds build-gate slot while host CPU is %.0f%% (≥ %.0f%% threshold)",
			host.CPU.TotalPct, hotCPUThreshold)
		return f, wGateHolderHotCPU, why
	case hot:
		f.Formula = fmt.Sprintf("%s (host CPU %.1f%% ≥ %.0f%%): adds nothing",
			holdText, host.CPU.TotalPct, hotCPUThreshold)
	default:
		f.Formula = fmt.Sprintf("%s and host CPU %.1f%% < %.0f%%: adds nothing",
			holdText, host.CPU.TotalPct, hotCPUThreshold)
	}
	return f, 0, ""
}

func procTreeFactor(s vmodel.Session) (vmodel.RiskFactor, float64, string) {
	f := vmodel.RiskFactor{
		Key: FactorLargeProcTree, Label: "Large process tree", Unit: "PIDs",
		Value:     round1(float64(s.ProcCount)),
		Threshold: largeProcTreeThreshold,
	}
	if s.ProcCount <= largeProcTreeThreshold {
		f.Formula = fmt.Sprintf("%d PIDs ≤ %d: adds nothing", s.ProcCount, largeProcTreeThreshold)
		return f, 0, ""
	}
	f.Fired = true
	f.Points = wLargeProcTree
	f.Formula = fmt.Sprintf("%d PIDs > %d: adds %d pts",
		s.ProcCount, largeProcTreeThreshold, wLargeProcTree)
	why := fmt.Sprintf("large process tree: %d PIDs (threshold %d)", s.ProcCount, largeProcTreeThreshold)
	return f, wLargeProcTree, why
}

func sustainedCPUFactor(s vmodel.Session) (vmodel.RiskFactor, float64, string) {
	f := vmodel.RiskFactor{
		Key: FactorSustainedCPU, Label: "Sustained high session CPU", Unit: "%",
		Value:     round1(s.CPUPct),
		Threshold: sustainedHighCPUThreshold,
	}
	if s.CPUUnknown {
		f.Value = 0
		f.Formula = cpuUnknownFormula
		return f, 0, ""
	}
	if s.CPUPct < sustainedHighCPUThreshold {
		f.Formula = fmt.Sprintf("session CPU %.1f%% < %.0f%%: adds nothing",
			s.CPUPct, sustainedHighCPUThreshold)
		return f, 0, ""
	}
	f.Fired = true
	f.Points = wSustainedHighCPU
	f.Formula = fmt.Sprintf("session CPU %.1f%% ≥ %.0f%%: adds %d pts",
		s.CPUPct, sustainedHighCPUThreshold, wSustainedHighCPU)
	why := fmt.Sprintf("session CPU %.0f%% (threshold %.0f%%)", s.CPUPct, sustainedHighCPUThreshold)
	return f, wSustainedHighCPU, why
}

func rssFormula(rssMB int64, weight float64, mp memPressure) string {
	if mp.any() {
		return fmt.Sprintf("%d MiB × %.3f pts/MiB (%.3f base + %.2f memory-pressure amplifier: %s)",
			rssMB, weight, wRSSBaseMB, wRSSSwapAmpMB, mp.firedText())
	}
	return fmt.Sprintf("%d MiB × %.3f pts/MiB (no memory-pressure signal: %s)",
		rssMB, weight, mp.quietText())
}

func round1(x float64) float64 {
	return math.Round(x*10) / 10
}

func ScoreAll(host vmodel.Host, sessions []vmodel.Session, gates []vmodel.Gate, procs []vmodel.Proc) (scored []vmodel.Session, alerts []vmodel.Alert) {
	scored = make([]vmodel.Session, len(sessions))
	copy(scored, sessions)

	procByPID := indexProcs(procs)

	for i := range scored {
		scored[i].CPUUnknown = scored[i].CPUUnknown || cpuUnknownFor(scored[i].PIDs, procByPID)
		scored[i].Risk = Score(host, scored[i], gates)
		scored[i].TopProcs = topSessionProcs(scored[i].PIDs, procByPID, topProcsLimit)
	}

	sort.Slice(scored, func(i, j int) bool {
		ri, rj := scored[i].Risk.Score, scored[j].Risk.Score
		if ri != rj {
			return ri > rj
		}
		return scored[i].SessionID < scored[j].SessionID
	})

	alerts = sessionAlerts(scored)

	hostAlert := hostPressureAlert(host, scored, gates, procs, sessionPIDSet(scored))
	if hostAlert != nil {
		alerts = append(alerts, *hostAlert)
	}

	sort.Slice(alerts, func(i, j int) bool {
		bi, bj := bandRank(alerts[i].Level), bandRank(alerts[j].Level)
		if bi != bj {
			return bi > bj
		}
		return alerts[i].Title < alerts[j].Title
	})

	return scored, alerts
}

func sessionPIDSet(sessions []vmodel.Session) map[int]bool {
	set := make(map[int]bool)
	for _, s := range sessions {
		for _, pid := range s.PIDs {
			set[pid] = true
		}
	}
	return set
}

func sessionAlerts(sessions []vmodel.Session) []vmodel.Alert {
	var alerts []vmodel.Alert
	for _, s := range sessions {
		if s.Risk.Band != vmodel.BandRisk && s.Risk.Band != vmodel.BandCritical {
			continue
		}
		alerts = append(alerts, vmodel.Alert{
			Level:     s.Risk.Band,
			Title:     fmt.Sprintf("session %s: %s (score %d)", s.SessionID, s.Risk.Band, s.Risk.Score),
			Detail:    joinReasons(s.Risk.Reasons),
			SessionID: s.SessionID,
			Actions: []string{
				"vitals can reversibly renice this session's PIDs to ease a CPU co-spike; arm with `sigmashake-vitals enforce --on`.",
			},
		})
	}
	return alerts
}

func indexProcs(procs []vmodel.Proc) map[int]vmodel.Proc {
	m := make(map[int]vmodel.Proc, len(procs))
	for _, p := range procs {
		m[p.PID] = p
	}
	return m
}

func topConsumers(procs []vmodel.Proc, sessionPIDs map[int]bool, n int) []vmodel.Consumer {
	sorted := make([]vmodel.Proc, len(procs))
	copy(sorted, procs)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].RSSMB != sorted[j].RSSMB {
			return sorted[i].RSSMB > sorted[j].RSSMB
		}
		return sorted[i].PID < sorted[j].PID
	})
	if n > len(sorted) {
		n = len(sorted)
	}
	out := make([]vmodel.Consumer, 0, n)
	for i := 0; i < n; i++ {
		p := sorted[i]
		out = append(out, vmodel.Consumer{
			PID:      p.PID,
			Comm:     p.Comm,
			RSSMB:    p.RSSMB,
			CPUPct:   p.CPUPct,
			CPUKnown: p.CPUKnown,
			Session:  sessionPIDs[p.PID],
		})
	}
	return out
}

const (
	topProcsLimit = 5

	cmdlineMaxRunes = 160

	redactMask = "***"

	secretKeyWords = `token|secret|passw(?:or)?d|pwd|api[_-]?key|auth|credential|private[_-]?key|passphrase|access[_-]?key|session[_-]?(?:key|id)|cookie`

	secretValue = `"(?:[^"\\]|\\.|\\$)*(?:"|$)|'(?:[^'\\]|\\.|\\$)*(?:'|$)|`
)

var (
	reURLUserinfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://)(?:[^\s/]+@|[^\s/@:]+:[^\s/]*[^\s/\d][^\s/]*/[^\s]*@)`)

	reQuerySecret = regexp.MustCompile(`(?i)([?&](?:[\w.\-]*signature|sig|key)=)[^\s&"']+`)

	reBearer = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"']+`)

	reSecretKV = regexp.MustCompile(`(?i)([\w.\-]*(?:` + secretKeyWords + `)[\w.\-]*["']?\s*[=:]\s*)(?:` + secretValue + `[^\s"']+)`)

	reSecretCookie = regexp.MustCompile(`(?i)(cookie["']?\s*[:=]\s*)[^"']+`)

	reAuthParams = regexp.MustCompile(`(?i)(authorization["']?\s*[=:](?:\\?\s)*(?:digest|aws4-hmac-sha256)(?:\\?\s)+)(?:[\w.\-]+=(?:"[^"]*"|[^\s,"']*)(?:,\s*)?)+`)

	reAuthHeader = regexp.MustCompile(`(?i)(authorization["']?\s*[=:](?:\\?\s)*(?:basic|digest|token|bearer|negotiate|apikey|aws4-hmac-sha256)(?:\\?\s)+)(?:` + secretValue + `[^\s"']+)`)

	reUserFlag = regexp.MustCompile(`((?:^|\s)(?:-[uU](?:\s*|=)|--(?:proxy-)?user(?:\s+|=))["']?[^\s:"']*:)[^\s"']+`)

	reSecretLongFlag = regexp.MustCompile(`(?i)((?:^|\s)--(?:pass|pw|key))(?:(=)(?:` + secretValue + `[^\s"']+)|(\s+)(?:` + secretValue + `[^\s"'\-][^\s"']*))`)

	reSecretSpace = regexp.MustCompile(`(?i)((?:^|\s)[\w.\-]*(?:` + secretKeyWords + `)[\w.\-]*\s+)(?:` + secretValue + `[^\s"'\-][^\s"']*)`)
)

func redactCmdline(cmdline string) string {
	s := strings.ReplaceAll(cmdline, "\x00", " ")
	s = reURLUserinfo.ReplaceAllString(s, "${1}"+redactMask+"@")
	s = reQuerySecret.ReplaceAllString(s, "${1}"+redactMask)
	s = reAuthParams.ReplaceAllString(s, "${1}"+redactMask)
	s = reAuthHeader.ReplaceAllString(s, "${1}"+redactMask)
	s = reUserFlag.ReplaceAllString(s, "${1}"+redactMask)
	s = reSecretLongFlag.ReplaceAllString(s, "${1}${2}${3}"+redactMask)
	s = reBearer.ReplaceAllString(s, "${1}"+redactMask)
	s = reSecretCookie.ReplaceAllString(s, "${1}"+redactMask)
	s = reSecretKV.ReplaceAllString(s, "${1}"+redactMask)
	s = reSecretSpace.ReplaceAllString(s, "${1}"+redactMask)
	return truncateRunes(s, cmdlineMaxRunes)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

func topSessionProcs(pids []int, byPID map[int]vmodel.Proc, n int) []vmodel.Proc {
	var out []vmodel.Proc
	seen := make(map[int]struct{}, len(pids))
	for _, pid := range pids {
		if _, dup := seen[pid]; dup {
			continue
		}
		seen[pid] = struct{}{}
		if p, ok := byPID[pid]; ok {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RSSMB != out[j].RSSMB {
			return out[i].RSSMB > out[j].RSSMB
		}
		return out[i].PID < out[j].PID
	})
	if len(out) > n {
		out = out[:n]
	}
	for i := range out {
		out[i].Cmdline = redactCmdline(out[i].Cmdline)
		out[i].Cwd = ""
	}
	return out
}

func scoreToBand(score int) vmodel.Band {
	switch {
	case score >= BandCriticalMin:
		return vmodel.BandCritical
	case score >= BandRiskMin:
		return vmodel.BandRisk
	case score >= BandWatchMin:
		return vmodel.BandWatch
	default:
		return vmodel.BandOK
	}
}

func holdsGateSlot(pids []int, gates []vmodel.Gate) bool {
	if len(pids) == 0 {
		return false
	}
	pidSet := make(map[int]struct{}, len(pids))
	for _, p := range pids {
		pidSet[p] = struct{}{}
	}
	for _, g := range gates {
		for _, slot := range g.Slot {
			if slot.Busy {
				if _, ok := pidSet[slot.PID]; ok {
					return true
				}
			}
		}
	}
	return false
}

func hostPressureAlert(host vmodel.Host, scored []vmodel.Session, gates []vmodel.Gate, procs []vmodel.Proc, sessionPIDs map[int]bool) *vmodel.Alert {
	psiOK := host.Supports(vmodel.MetricPSI)
	swapOK := host.Supports(vmodel.MetricSwap)
	swapCritical := swapOK && host.Mem.SwapUsedPct >= 80.0
	psiCritical := psiOK && host.PSI.MemSome10 >= 50.0

	if !swapCritical && !psiCritical {
		return nil
	}

	if anySessionCritical(scored) {
		return nil
	}

	detail := hostAlertDetail(host, swapOK, psiOK)

	consumers := topConsumers(procs, sessionPIDs, 5)

	var actions []string
	if swapCritical {
		actions = append(actions, swapHeadroomAction(host))
	}
	if action, ok := largestNonSessionAction(consumers); ok {
		actions = append(actions, action)
	}
	actions = append(actions, memoryStallAction(host, psiOK), durableFixAction(host))
	if gateSlotHeld(gates) {
		actions = append(actions,
			"A build-gate slot is held while memory is critical — defer heavy builds until pressure clears (PSU co-spike risk).")
	}

	return &vmodel.Alert{
		Level:     vmodel.BandCritical,
		Title:     "host memory pressure critical (no single session attributed)",
		Detail:    detail,
		Actions:   actions,
		Consumers: consumers,
	}
}

func anySessionCritical(sessions []vmodel.Session) bool {
	for _, s := range sessions {
		if s.Risk.Band == vmodel.BandCritical {
			return true
		}
	}
	return false
}

func swapHeadroomAction(host vmodel.Host) string {
	headroom := "earlyoom/OOM starts killing processes"
	if !isLinuxHost(host) {
		headroom = "the OS starts to refuse memory or kill processes"
	}
	return fmt.Sprintf("Swap %.1f%% full — little headroom before %s.",
		host.Mem.SwapUsedPct, headroom)
}

func largestNonSessionAction(consumers []vmodel.Consumer) (string, bool) {
	for _, c := range consumers {
		if !c.Session {
			return fmt.Sprintf("Largest consumer is %s (PID %d, %d MiB) — not a Claude session; pause or close it to recover memory.",
				c.Comm, c.PID, c.RSSMB), true
		}
	}
	return "", false
}

func memoryStallAction(host vmodel.Host, psiOK bool) string {
	switch {
	case !psiOK:
		return "Memory stall pressure (PSI) is n/a on this OS — vitals cannot tell if memory is stalling now. Only swap fullness is measured."
	case host.PSI.MemFull10 < 1.0:
		return "Memory is not actively stalling right now (PSI ~0%) — this is latent headroom risk, not an active freeze."
	default:
		return fmt.Sprintf("Memory is actively stalling (PSI mem_full10 %.1f%%) — act now.",
			host.PSI.MemFull10)
	}
}

func durableFixAction(host vmodel.Host) string {
	if isLinuxHost(host) {
		return "vitals never kills or force-frees memory (userspace, never-SIGKILL). Durable fixes: cap the VM's RAM, add an earlyoom --avoid list for claude|tmux, or grow zram — see docs/ops/power/README.md."
	}
	return "vitals never kills or force-frees memory (userspace, never-SIGKILL). Close or pause the largest consumer to recover memory."
}

func gateSlotHeld(gates []vmodel.Gate) bool {
	for _, g := range gates {
		if g.InUse > 0 {
			return true
		}
	}
	return false
}

func hostAlertDetail(host vmodel.Host, swapOK, psiOK bool) string {
	swap := naSwap
	if swapOK {
		swap = fmt.Sprintf("swap %.1f%%", host.Mem.SwapUsedPct)
	}
	psi := naPSI
	if psiOK {
		psi = fmt.Sprintf("PSI mem_some10 %.1f%%", host.PSI.MemSome10)
	}
	return swap + ", " + psi
}

func isLinuxHost(host vmodel.Host) bool {
	return host.OS == "" || host.OS == "linux"
}

func HostMemWarnTriggered(host vmodel.Host) bool {
	swapIn := host.Supports(vmodel.MetricSwap)
	psiIn := host.Supports(vmodel.MetricPSI)
	swapWarn := swapIn && host.Mem.SwapUsedPct >= swapWarnThresholdPct
	psiWarn := psiIn && host.PSI.MemSome10 >= psiMemWarnThreshold
	if !swapWarn && !psiWarn {
		return false
	}
	if (swapIn && host.Mem.SwapUsedPct >= 80.0) || (psiIn && host.PSI.MemSome10 >= 50.0) {
		return false
	}
	return true
}

func bandRank(b vmodel.Band) int {
	switch b {
	case vmodel.BandCritical:
		return 3
	case vmodel.BandRisk:
		return 2
	case vmodel.BandWatch:
		return 1
	default:
		return 0
	}
}

func joinReasons(reasons []string) string {
	if len(reasons) == 0 {
		return ""
	}
	var result strings.Builder
	for i, r := range reasons {
		if i > 0 {
			result.WriteString("; ")
		}
		result.WriteString(r)
	}
	return result.String()
}
