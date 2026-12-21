package server

import (
	"fmt"
	"path/filepath"
	"strings"
)

type hpFactInfo struct {
	Text string
	OK   bool
	Ssg  bool
}

var hpMcpCaps = map[string]bool{"mcp-tool-governance": true, "mcp-server-allowlist": true}

type hpColumn struct {
	hid     string
	loc     hpLocation
	version string
	detail  string

	baseC hpFactInfo
	capC  map[string]hpFactInfo

	rHook hpFactInfo
	rMCP  hpFactInfo
	capR  map[string]hpFactInfo
	rKind map[string]string

	extra map[string]string

	aFn, sFn func(c *hpCtx) hpFactInfo

	projectSkipped bool
	skippedWhy     string
}

func newHPColumn(hid string, det hpDetection) *hpColumn {
	return &hpColumn{
		hid:   hid,
		loc:   det.Loc,
		capC:  map[string]hpFactInfo{},
		capR:  map[string]hpFactInfo{},
		rKind: map[string]string{},
		extra: map[string]string{},
	}
}

func (col *hpColumn) cFor(capID string) hpFactInfo {
	if c, ok := col.capC[capID]; ok {
		return c
	}
	return col.baseC
}

func (col *hpColumn) rFor(capID string) hpFactInfo {
	if r, ok := col.capR[capID]; ok {
		return r
	}
	kind := "hook"
	if hpMcpCaps[capID] {
		kind = "mcp"
	}
	if k, ok := col.rKind[capID]; ok {
		kind = k
	}
	if kind == "mcp" {
		return col.rMCP
	}
	return col.rHook
}

func (c *hpCtx) projectFile(col *hpColumn, rel ...string) (body, path string) {
	if c.Root == "" {
		col.projectSkipped = true
		if col.skippedWhy == "" {
			col.skippedWhy = c.RootErr
		}
		return "", ""
	}
	path = filepath.Join(c.Root, filepath.Join(rel...))
	return hpReadFile(path), path
}

func (c *hpCtx) mcpFact() hpMCPResult {
	if c.mcp != nil {
		return *c.mcp
	}
	var r hpMCPResult
	if hpMCPHandshake != nil {
		r = hpMCPHandshake(c)
	} else {
		r = hpMCPResult{Reason: "MCP handshake probe is not available in this build"}
	}
	c.mcp = &r
	return r
}

type hpMCPResult struct {
	OK     bool
	Detail string
	Reason string
	Ms     int64
}

var hpMCPHandshake func(c *hpCtx) hpMCPResult

func hpEnginePayloadFor(capID string) string {
	if hpMcpCaps[capID] {
		return "mcp-evaluate"
	}
	return "bash-risky"
}

func hpEngineFactInfo(e hpEResult) (hpFactInfo, *int64) {
	if !e.OK {
		return hpFactInfo{Text: e.Reason}, nil
	}
	ms := e.Ms
	return hpFactInfo{OK: true, Text: fmt.Sprintf("the in-process engine governed a fixed risky call (decision=%s, rule %s, %d ms; ruleset of this serve)", e.Decision, hpOrNone(e.RuleID), e.Ms)}, &ms
}

func hpMCPFactInfo(m hpMCPResult) hpFactInfo {
	if m.OK {
		return hpFactInfo{OK: true, Text: m.Detail}
	}
	return hpFactInfo{Text: m.Reason}
}

func (col *hpColumn) attrFact(c *hpCtx, session bool) hpFactInfo {
	switch {
	case session && col.sFn != nil:
		return col.sFn(c)
	case !session && col.aFn != nil:
		return col.aFn(c)
	}
	return hpAttrFactInfo(col.hid, c.attrFor(col.hid), session)
}

func (col *hpColumn) factInfo(c *hpCtx, capID string, bit hpFacts) (hpFactInfo, *int64) {
	switch bit {
	case hpFactC:
		return col.cFor(capID), nil
	case hpFactR:
		return col.rFor(capID), nil
	case hpFactM:
		return hpMCPFactInfo(c.mcpFact()), nil
	case hpFactE:
		return hpEngineFactInfo(c.engine(hpEnginePayloadFor(capID)))
	case hpFactA:
		return col.attrFact(c, false), nil
	case hpFactS:
		return col.attrFact(c, true), nil
	}
	return hpFactInfo{}, nil
}

func (col *hpColumn) factsFor(c *hpCtx, capID string, vars hpFacts) (hpFacts, map[hpFacts]hpFactInfo, *int64) {
	infos := map[hpFacts]hpFactInfo{}
	var have hpFacts
	var dur *int64
	for _, o := range hpFactOrder {
		if vars&o.bit == 0 {
			continue
		}
		in, d := col.factInfo(c, capID, o.bit)
		infos[o.bit] = in
		if in.OK {
			have |= o.bit
		}
		if d != nil {
			dur = d
		}
	}
	return have, infos, dur
}

func hpOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func hpAttrFactInfo(hid string, a hpAuditAttr, session bool) hpFactInfo {
	label := hpHarnessLabel(hid)
	stale := ""
	if a.Stale {
		stale = fmt.Sprintf(" (the audit query timed out; this is the last good read, %d s old)", a.StaleAgeSec)
	}
	origin := a.Proof == "adapter-origin"
	switch {
	case !a.A:
		return hpFactInfo{Text: a.Reason}
	case session:
		return hpAttrSessionFact(hid, label, a, origin, stale)
	case origin:
		return hpFactInfo{OK: true, Text: fmt.Sprintf("%d hook-source audit rows in 7 d (%d distinct session ids) labelled %s record the %s hook adapter as their origin (proof: adapter origin recorded by the hook); last row %d",
			a.OriginRows, a.Distinct, strings.Join(hpClientSet(hid), "/"), label, a.LastTs) + stale}
	}
	txt := fmt.Sprintf("%d hook-source audit rows in 7 d labelled %s, joined to a %s transcript by session id (proof: transcript join); last row %d",
		a.Rows, strings.Join(hpClientSet(hid), "/"), label, a.LastTs)
	if a.MarkerRows > 0 {
		txt += fmt.Sprintf("; %d rows carry the codex-hook@1 marker", a.MarkerRows)
	}
	return hpFactInfo{OK: true, Text: txt + stale}
}

func hpAttrSessionFact(hid, label string, a hpAuditAttr, origin bool, stale string) hpFactInfo {
	switch {
	case !a.S && hid == "opencode":
		return hpFactInfo{Text: "hook audit rows record the " + label + " hook adapter as their origin, but the sessionID field of the " + label + " plugin payload is UNVERIFIED on the web, so no source proves its session id"}
	case !a.S:
		return hpFactInfo{Text: "hook audit rows record the " + label + " hook adapter as their origin, but no source proves the session id of " + label + " on this host"}
	case origin:
		return hpFactInfo{OK: true, Text: fmt.Sprintf("%d audit rows (%d distinct session ids) of the %s hook adapter carry a session id from the hook payload (adapter origin recorded by the hook)", a.OriginRows, a.Distinct, label) + stale}
	}
	return hpFactInfo{OK: a.S, Text: fmt.Sprintf("a hook audit row's session id names a %s transcript on this host (%d joined of the most recent session ids)", label, a.JoinedSessions) + stale}
}

var hpFactWord = map[hpFacts]string{
	hpFactC: "config", hpFactR: "wiring", hpFactM: "mcp handshake",
	hpFactE: "engine", hpFactA: "audit", hpFactS: "session",
}

func hpDeriveStatus(declared string, holds, projectSkipped bool, missing hpFacts) string {
	if holds {
		return declared
	}
	if projectSkipped && missing&(hpFactC|hpFactR) != 0 {
		return "unknown"
	}
	if declared == "none" {
		return "none"
	}
	return "partial"
}

type hpStructuralGapSpec struct{ gap, need hpFacts }

var hpStructuralGapCells = map[string]hpStructuralGapSpec{
	"tool-call-audit@generic-mcp":    {gap: hpFactA, need: hpFactR | hpFactE},
	"decision-telemetry@generic-mcp": {gap: hpFactA, need: hpFactR | hpFactE},
	"session-scoping@generic-mcp":    {gap: hpFactA | hpFactS, need: hpFactR | hpFactE},
	"agent-attribution@generic-mcp":  {gap: hpFactA, need: hpFactR | hpFactE},
}

func (g hpStructuralGapSpec) covers(missing hpFacts) bool {
	return missing != 0 && missing&^g.gap == 0
}

func hpStructuralGapCredit(c *hpCtx, col *hpColumn, capID string, missing hpFacts) (credited bool, note string) {
	spec, ok := hpStructuralGapCells[capID+"@"+col.hid]
	if !ok {
		return false, ""
	}
	have, infos, _ := col.factsFor(c, capID, spec.need)
	seen, absent := hpSplitFacts(hpEvidenceInput{vars: spec.need, have: have, infos: infos})
	needOK := have&spec.need == spec.need
	switch {
	case !needOK:
		return false, "The structural gap is NOT credited because the SSG side does not work. Not observed " + strings.Join(absent, "; ") + "."
	case !spec.covers(missing):
		return false, "The structural gap is NOT credited because a fact outside the gap is missing (" + hpFactNames(missing&^spec.gap) + ")."
	}
	return true, "The structural gap is credited because the SSG side works: " + strings.Join(seen, "; ") + "."
}

func hpFactNames(set hpFacts) string {
	var words []string
	for _, o := range hpFactOrder {
		if set&o.bit != 0 {
			words = append(words, hpFactWord[o.bit])
		}
	}
	return strings.Join(words, ", ")
}

func (p *hpProbe) markUnwired(capID, hid string) {
	if p.ssgUnwired[capID] == nil {
		p.ssgUnwired[capID] = map[string]bool{}
	}
	p.ssgUnwired[capID][hid] = true
}

func hpEmitColumn(c *hpCtx, col *hpColumn) {
	for _, entry := range hpCatalog {
		hpEmitCell(c, col, entry)
	}
}

func hpEmitCell(c *hpCtx, col *hpColumn, entry hpCatalogEntry) {
	key := entry.id + "@" + col.hid
	spec, ok := hpCellSpecs[key]
	declared := entry.support[col.hid]
	if !ok || spec.Owner != c.slice || declared == "not-applicable" {
		return
	}
	expr := hpCellExprs[key]
	if expr == nil {
		c.p.violations = append(c.p.violations, key+": the owner table form does not parse")
		return
	}
	vars := expr.vars()
	have, infos, dur := col.factsFor(c, entry.id, vars)
	holds := expr.eval(have)
	status := hpDeriveStatus(declared, holds, col.projectSkipped, expr.missing(have))
	hOwned := entry.gapOwner[col.hid] == "harness"
	gapNote := ""
	if hOwned && !holds {
		var credited bool
		credited, gapNote = hpStructuralGapCredit(c, col, entry.id, expr.missing(have))
		if !credited {
			c.p.markUnwired(entry.id, col.hid)
		}
	}
	ev := hpCellEvidence(col, entry, hpEvidenceInput{declared: declared, status: status, holds: holds, hOwned: hOwned, need: spec.FullNeeds, vars: vars, have: have, infos: infos, gapNote: gapNote})
	c.Set(entry.id, col.hid, status, ev, have, dur)
}

type hpEvidenceInput struct {
	infos            map[hpFacts]hpFactInfo
	declared, status string
	need             string
	gapNote          string
	vars, have       hpFacts
	holds, hOwned    bool
}

func hpSplitFacts(in hpEvidenceInput) (seen, absent []string) {
	for _, o := range hpFactOrder {
		if in.vars&o.bit == 0 {
			continue
		}
		line := hpFactWord[o.bit] + ": " + in.infos[o.bit].Text
		if in.have&o.bit != 0 {
			seen = append(seen, line)
		} else {
			absent = append(absent, line)
		}
	}
	return seen, absent
}

func hpCellEvidence(col *hpColumn, entry hpCatalogEntry, in hpEvidenceInput) string {
	label := hpHarnessLabel(col.hid)
	if col.version != "" {
		label += " " + col.version
	}
	if in.status == "unknown" {
		why := col.skippedWhy
		if why == "" {
			why = "no workspace root"
		}
		return fmt.Sprintf("%s: %s. The project file that proves this cell cannot be read, so the cell is unknown, never full and never n/a.", label, why)
	}
	seen, absent := hpSplitFacts(in)
	var sb strings.Builder
	sb.WriteString(label + ": ")
	if len(seen) > 0 {
		sb.WriteString("observed " + strings.Join(seen, "; ") + ". ")
	}
	if len(absent) > 0 {
		sb.WriteString("Not observed " + strings.Join(absent, "; ") + ". ")
	}
	if x := col.extra[entry.id]; x != "" {
		sb.WriteString(x + " ")
	}
	if !in.holds {
		fmt.Fprintf(&sb, "Held below the catalog claim (%s) until the full form %s holds on this host. ", in.declared, in.need)
	}
	if in.gapNote != "" {
		sb.WriteString(in.gapNote + " ")
	}
	if in.hOwned {
		fmt.Fprintf(&sb, "Limit per vendor docs (%s, %s), not probe-proven.", hpHarnessDocs(col.hid), hpOrNone(col.version))
	}
	return strings.TrimSpace(sb.String())
}

func hpHarnessDocs(hid string) string {
	for _, h := range hpHarnessCols {
		if h.ID == hid {
			return h.DocsURL
		}
	}
	return ""
}
