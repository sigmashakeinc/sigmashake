package cli

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/flow"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	wfDefaultWorkflowsDir = ".sigmashake/workflows"
	wfDefaultTimeoutSecs  = 300
	wfMaxTimeoutSecs      = 3600
	wfStdioTailBytes      = 4 * 1024
	wfRunsMaxRows         = 10000
	wfSigtermGraceMs      = 3000
)

var wfNameRE = lazyRe(`^[a-z0-9][a-z0-9-]{0,39}$`)

var wfOnFailValues = map[string]bool{"deny": true, "ask": true, "warn": true}

var wfRunOnValues = map[string]bool{"mac": true, "win": true, "linux": true}

var (
	wfErrRunExit2  = errors.New("workflow run failed (exit 2)")
	wfErrRunExit3  = errors.New("workflow run paused (exit 3)")
	wfErrRunExit96 = errors.New("workflow run deferred (exit 96)")
)

const wfExitDeferred = 96

const wfExitTempFail = 75

func wfIsDeferralExit(exitCode int) bool {
	return exitCode == wfExitDeferred || exitCode == wfExitTempFail
}

const wfSkipDeferredMarker = "[[SKIP_DEFERRED]] blocked_by="

func wfLogErr(msg string)  { fmt.Fprintf(os.Stderr, "[ssg:error] %s\n", msg) }
func wfLogInfo(msg string) { fmt.Fprintf(os.Stderr, "[ssg:info] %s\n", msg) }

type wfGate struct {
	id               string
	mustPass         string
	mustPassEval     string
	mustPassGoverned string
	dependsOn        []string
	routeOnPass      []string
	routeOnFail      []string
	timeoutSeconds   int
	onFail           string
	description      string
	memoPaths        []string
	memoIgnore       []string
	memoTTLHours     int
	runOn            string
}

type wfWorkflow struct {
	name        string
	description string
	gates       []wfGate
	order       []string
}

type wfParseError struct {
	message string
	line    int
}

type wfTOMLDoc struct {
	top   map[string]any
	gates []map[string]any
}

func wfParseTOML(body string) (*wfTOMLDoc, *wfParseError) {
	doc := &wfTOMLDoc{top: map[string]any{}}
	var cur map[string]any
	lines := strings.Split(body, "\n")
	for i, raw := range lines {
		lineNo := i + 1
		line := wfStripComment(raw)
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "[") {
			if line == "[[gate]]" {
				g := map[string]any{}
				doc.gates = append(doc.gates, g)
				cur = doc.gates[len(doc.gates)-1]
				continue
			}
			return nil, wfTOMLHeaderError(line, lineNo)
		}

		key, val, perr := wfParseTOMLKeyValue(line, lineNo)
		if perr != nil {
			return nil, perr
		}
		if cur == nil {
			doc.top[key] = val
		} else {
			cur[key] = val
		}
	}
	return doc, nil
}

func wfTOMLHeaderError(line string, lineNo int) *wfParseError {
	if strings.HasPrefix(line, "[[") {
		return &wfParseError{
			message: fmt.Sprintf("unsupported array-of-tables header %q (only [[gate]] is supported)", line),
			line:    lineNo,
		}
	}
	return &wfParseError{
		message: fmt.Sprintf("unsupported table header %q", line),
		line:    lineNo,
	}
}

func wfParseTOMLKeyValue(line string, lineNo int) (string, any, *wfParseError) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", nil, &wfParseError{
			message: fmt.Sprintf("expected key = value, got %q", line),
			line:    lineNo,
		}
	}
	key := strings.TrimSpace(line[:eq])
	valRaw := strings.TrimSpace(line[eq+1:])
	if key == "" {
		return "", nil, &wfParseError{message: "empty key", line: lineNo}
	}
	val, perr := wfParseTOMLValue(valRaw)
	if perr != nil {
		perr.line = lineNo
		return "", nil, perr
	}
	return key, val, nil
}

func wfStripComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch c {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

func wfParseTOMLValue(s string) (any, *wfParseError) {
	if s == "" {
		return nil, &wfParseError{message: "missing value"}
	}
	if wfTOMLIsQuoted(s) {
		return wfUnquote(s)
	}
	if strings.HasPrefix(s, "[") {
		return wfParseTOMLStringArray(s)
	}
	return wfParseTOMLBare(s)
}

func wfTOMLIsQuoted(s string) bool {
	if len(s) < 2 {
		return false
	}
	q := s[0]
	return (q == '"' || q == '\'') && s[len(s)-1] == q
}

func wfParseTOMLBare(s string) (any, *wfParseError) {
	if s == "true" {
		return true, nil
	}
	if s == "false" {
		return false, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, nil
	}
	return nil, &wfParseError{message: fmt.Sprintf("invalid value %q", s)}
}

func wfParseTOMLStringArray(s string) (any, *wfParseError) {
	if !strings.HasSuffix(s, "]") {
		return nil, &wfParseError{message: "unterminated array (multi-line arrays unsupported)"}
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return []string{}, nil
	}
	parts := wfSplitArrayElems(inner)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, perr := wfUnquote(p)
		if perr != nil {
			return nil, &wfParseError{message: "array elements must be strings"}
		}
		out = append(out, v)
	}
	return out, nil
}

func wfUnquote(s string) (string, *wfParseError) {
	if len(s) < 2 {
		return "", &wfParseError{message: "invalid string"}
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return "", &wfParseError{message: "invalid string"}
	}
	inner := s[1 : len(s)-1]
	if q == '\'' {
		return inner, nil
	}
	return wfUnquoteBasic(inner), nil
}

func wfUnquoteBasic(inner string) string {
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '\\' && i+1 < len(inner) {
			i++
			wfUnquoteEscape(&b, inner[i])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func wfUnquoteEscape(b *strings.Builder, e byte) {
	switch e {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case '"':
		b.WriteByte('"')
	case '\\':
		b.WriteByte('\\')
	default:
		b.WriteByte('\\')
		b.WriteByte(e)
	}
}

func wfSplitArrayElems(s string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case ',':
			if !inSingle && !inDouble {
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(c)
	}
	out = append(out, cur.String())
	return out
}

func wfParseStringArrayField(g map[string]any, key, gateIdx, id string) ([]string, *wfParseError) {
	raw, present := g[key]
	if !present {
		return nil, nil
	}
	vals, ok := raw.([]string)
	if !ok {
		return nil, &wfParseError{
			message: fmt.Sprintf("%s ('%s'): '%s' must be an array of strings", gateIdx, id, key),
		}
	}
	var out []string
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out, nil
}

func wfLoadAndValidate(body string) (*wfWorkflow, []wfParseError) {
	doc, perr := wfParseTOML(body)
	if perr != nil {
		msg := fmt.Sprintf("TOML parse error: %s", perr.message)
		return nil, []wfParseError{{message: msg, line: perr.line}}
	}

	errs := make([]wfParseError, 0, len(doc.gates))

	name := wfTrimmedStr(doc.top, "name")
	if nameErr := wfValidateWorkflowName(name); nameErr != nil {
		errs = append(errs, *nameErr)
	}

	description := wfTrimmedStr(doc.top, "description")

	if len(doc.gates) == 0 {
		errs = append(errs, wfParseError{message: "at least one [[gate]] is required"})
		return nil, errs
	}

	gates, seenIDs, gateErrs := wfParseGates(doc.gates)
	errs = append(errs, gateErrs...)

	for _, g := range gates {
		errs = append(errs, wfCheckGateRefs(g, seenIDs)...)
	}

	errs = append(errs, wfCheckGateDispatch(gates)...)

	if len(errs) > 0 {
		return nil, errs
	}
	if name == "" {
		return nil, []wfParseError{{message: "'name' is required"}}
	}

	order := wfTopoSort(gates)
	if order == nil {
		return nil, []wfParseError{{message: "cycle detected in gate depends_on graph"}}
	}
	if cyc := wfRouteCycleCheck(gates); cyc != nil {
		return nil, []wfParseError{{message: fmt.Sprintf("cycle detected in route_on_pass/route_on_fail graph: %s", strings.Join(cyc, " -> "))}}
	}

	return &wfWorkflow{name: name, description: description, gates: gates, order: order}, nil
}

func wfTrimmedStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func wfValidateWorkflowName(name string) *wfParseError {
	if name == "" {
		return &wfParseError{message: "'name' is required"}
	}
	if !wfNameRE().MatchString(name) {
		return &wfParseError{
			message: fmt.Sprintf("'name' must be 1-40 lowercase alphanumeric + hyphens (got '%s')", name),
		}
	}
	return nil
}

func wfParseGates(docGates []map[string]any) ([]wfGate, map[string]bool, []wfParseError) {
	var gates []wfGate
	var errs []wfParseError
	seenIDs := map[string]bool{}

	for i, g := range docGates {
		gateIdx := fmt.Sprintf("[[gate]] #%d", i+1)
		gate, perr := wfParseGate(g, gateIdx, seenIDs)
		if perr != nil {
			errs = append(errs, *perr)
			continue
		}
		gates = append(gates, gate)
	}
	return gates, seenIDs, errs
}

func wfGateErr(gateIdx, id, msg string) *wfParseError {
	return &wfParseError{message: fmt.Sprintf("%s ('%s'): %s", gateIdx, id, msg)}
}

func wfParseGate(g map[string]any, gateIdx string, seenIDs map[string]bool) (wfGate, *wfParseError) {
	id, perr := wfParseGateID(g, gateIdx, seenIDs)
	if perr != nil {
		return wfGate{}, perr
	}
	gate := wfGate{id: id}
	steps := []func(map[string]any, string, *wfGate) *wfParseError{
		wfParseGateDecl, wfParseGateRoutes, wfParseGateOnFail,
		wfParseGateTimeout, wfParseGateMemo, wfParseGateRunOn,
	}
	for _, step := range steps {
		if serr := step(g, gateIdx, &gate); serr != nil {
			return wfGate{}, serr
		}
	}
	return gate, nil
}

func wfParseGateID(g map[string]any, gateIdx string, seenIDs map[string]bool) (string, *wfParseError) {
	id := wfTrimmedStr(g, "id")
	if id == "" {
		return "", &wfParseError{message: fmt.Sprintf("%s: 'id' is required", gateIdx)}
	}
	if !wfNameRE().MatchString(id) {
		return "", &wfParseError{
			message: fmt.Sprintf("%s: 'id' must be 1-40 lowercase alphanumeric + hyphens (got '%s')", gateIdx, id),
		}
	}
	if seenIDs[id] {
		return "", &wfParseError{message: fmt.Sprintf("%s: duplicate gate id '%s'", gateIdx, id)}
	}
	seenIDs[id] = true
	return id, nil
}

func wfParseGateDecl(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	gate.mustPass, _ = g["must_pass"].(string)
	gate.mustPassEval, _ = g["must_pass_eval"].(string)
	gate.mustPassGoverned, _ = g["must_pass_governed"].(string)
	declared := 0
	for _, v := range []string{gate.mustPass, gate.mustPassEval, gate.mustPassGoverned} {
		if v != "" {
			declared++
		}
	}
	if declared == 0 {
		return wfGateErr(gateIdx, gate.id, "must declare exactly one of 'must_pass', 'must_pass_eval', or 'must_pass_governed'")
	}
	if declared > 1 {
		return wfGateErr(gateIdx, gate.id, "cannot declare more than one of 'must_pass', 'must_pass_eval', 'must_pass_governed'")
	}
	gate.description = wfTrimmedStr(g, "description")
	return nil
}

func wfParseGateRoutes(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	fields := []struct {
		key string
		dst *[]string
	}{
		{"depends_on", &gate.dependsOn},
		{"route_on_pass", &gate.routeOnPass},
		{"route_on_fail", &gate.routeOnFail},
	}
	for _, f := range fields {
		vals, perr := wfParseStringArrayField(g, f.key, gateIdx, gate.id)
		if perr != nil {
			return perr
		}
		*f.dst = vals
	}
	return nil
}

func wfParseGateOnFail(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	gate.onFail = "deny"
	ofRaw, present := g["on_fail"]
	if !present {
		return nil
	}
	ofStr, isStr := ofRaw.(string)
	if !isStr || !wfOnFailValues[ofStr] {
		return wfGateErr(gateIdx, gate.id, fmt.Sprintf("'on_fail' must be one of deny|ask|warn (got '%v')", ofRaw))
	}
	gate.onFail = ofStr
	return nil
}

func wfParseGateTimeout(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	gate.timeoutSeconds = wfDefaultTimeoutSecs
	tRaw, present := g["timeout_seconds"]
	if !present {
		return nil
	}
	t, isNum := tRaw.(float64)
	if !isNum || t <= 0 {
		return wfGateErr(gateIdx, gate.id, "'timeout_seconds' must be a positive number")
	}
	ti := int(t)
	if ti < 1 {
		ti = 1
	}
	if ti > wfMaxTimeoutSecs {
		ti = wfMaxTimeoutSecs
	}
	gate.timeoutSeconds = ti
	return nil
}

func wfParseGateMemo(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	memoPaths, perr := wfParseStringArrayField(g, "memo_paths", gateIdx, gate.id)
	if perr != nil {
		return perr
	}
	gate.memoPaths = memoPaths
	ttl, perr := wfParseGateMemoTTL(g, gateIdx, gate.id)
	if perr != nil {
		return perr
	}
	gate.memoTTLHours = ttl
	if len(memoPaths) > 0 && gate.mustPass == "" {
		return wfGateErr(gateIdx, gate.id, "'memo_paths' is only valid on a 'must_pass' gate (governed/eval commands are always re-evaluated)")
	}
	if ttl > 0 && len(memoPaths) == 0 {
		return wfGateErr(gateIdx, gate.id, "'memo_ttl_hours' requires 'memo_paths'")
	}
	memoIgnore, perr := wfParseStringArrayField(g, "memo_ignore", gateIdx, gate.id)
	if perr != nil {
		return perr
	}
	gate.memoIgnore = memoIgnore
	if len(memoIgnore) > 0 && len(memoPaths) == 0 {
		return wfGateErr(gateIdx, gate.id, "'memo_ignore' requires 'memo_paths'")
	}
	return nil
}

func wfParseGateMemoTTL(g map[string]any, gateIdx, id string) (int, *wfParseError) {
	ttlRaw, present := g["memo_ttl_hours"]
	if !present {
		return 0, nil
	}
	ttl, isNum := ttlRaw.(float64)
	if !isNum || ttl <= 0 {
		return 0, wfGateErr(gateIdx, id, "'memo_ttl_hours' must be a positive number")
	}
	return int(ttl), nil
}

func wfParseGateRunOn(g map[string]any, gateIdx string, gate *wfGate) *wfParseError {
	roRaw, present := g["run_on"]
	if !present {
		return nil
	}
	roStr, isStr := roRaw.(string)
	if !isStr || !wfRunOnValues[roStr] {
		return wfGateErr(gateIdx, gate.id, fmt.Sprintf("'run_on' must be one of mac|win|linux (got '%v')", roRaw))
	}
	if gate.mustPass == "" {
		return wfGateErr(gateIdx, gate.id, "'run_on' is only valid on a 'must_pass' gate")
	}
	gate.runOn = roStr
	return nil
}

func wfCheckGateRefs(g wfGate, seenIDs map[string]bool) []wfParseError {
	var errs []wfParseError
	for _, dep := range g.dependsOn {
		if !seenIDs[dep] {
			errs = append(errs, wfParseError{
				message: fmt.Sprintf("gate '%s': depends_on references unknown gate '%s'", g.id, dep),
			})
		}
		if dep == g.id {
			errs = append(errs, wfParseError{message: fmt.Sprintf("gate '%s': cannot depend on itself", g.id)})
		}
	}
	routeFields := []struct {
		field   string
		targets []string
	}{{"route_on_pass", g.routeOnPass}, {"route_on_fail", g.routeOnFail}}
	for _, rf := range routeFields {
		for _, tgt := range rf.targets {
			if !seenIDs[tgt] {
				errs = append(errs, wfParseError{
					message: fmt.Sprintf("gate '%s': %s references unknown gate '%s'", g.id, rf.field, tgt),
				})
				continue
			}
			if tgt == g.id {
				errs = append(errs, wfParseError{message: fmt.Sprintf("gate '%s': %s cannot name itself", g.id, rf.field)})
			}
		}
	}
	return errs
}

func wfCheckGateDispatch(gates []wfGate) []wfParseError {
	dependedOn := map[string]bool{}
	routedTo := map[string]bool{}
	for _, g := range gates {
		for _, dep := range g.dependsOn {
			if dep != g.id {
				dependedOn[dep] = true
			}
		}
		for _, tgt := range g.routeOnPass {
			routedTo[tgt] = true
		}
		for _, tgt := range g.routeOnFail {
			routedTo[tgt] = true
		}
	}
	errs := make([]wfParseError, 0, len(gates))
	for _, g := range gates {
		if (len(g.routeOnPass) > 0 || len(g.routeOnFail) > 0) && dependedOn[g.id] {
			errs = append(errs, wfParseError{
				message: fmt.Sprintf("gate '%s': declares route_on_pass/route_on_fail (conditional dispatch) but is also a depends_on predecessor of another gate (static dispatch) — a gate cannot use both; route to it instead of depending on it, or drop its own route_on_pass/route_on_fail", g.id),
			})
		}
		errs = append(errs, wfCheckGovernedLeaf(g, dependedOn, routedTo)...)
	}
	return errs
}

func wfCheckGovernedLeaf(g wfGate, dependedOn, routedTo map[string]bool) []wfParseError {
	if g.mustPassGoverned == "" {
		return nil
	}
	var errs []wfParseError
	if dependedOn[g.id] || routedTo[g.id] {
		errs = append(errs, wfParseError{
			message: fmt.Sprintf("gate '%s': must_pass_governed gates cannot be named in another gate's depends_on/route_on_pass/route_on_fail (not yet supported as a routing target)", g.id),
		})
	}
	if len(g.routeOnPass) > 0 || len(g.routeOnFail) > 0 {
		errs = append(errs, wfParseError{
			message: fmt.Sprintf("gate '%s': must_pass_governed gates cannot declare their own route_on_pass/route_on_fail (the gate's internal eval-approval routing owns its dispatch)", g.id),
		})
	}
	return errs
}

func wfRouteCycleCheck(gates []wfGate) []string {
	adj := make(map[string][]string, len(gates))
	ids := make([]string, 0, len(gates))
	for _, g := range gates {
		ids = append(ids, g.id)
		var next []string
		next = append(next, g.routeOnPass...)
		next = append(next, g.routeOnFail...)
		adj[g.id] = next
	}
	sort.Strings(ids)

	d := &wfRouteCycleDFS{adj: adj, color: make(map[string]int, len(gates))}
	for _, id := range ids {
		if d.color[id] == wfRouteColorWhite && d.visit(id) {
			return d.cycle
		}
	}
	return nil
}

const (
	wfRouteColorWhite = 0
	wfRouteColorGray  = 1
	wfRouteColorBlack = 2
)

type wfRouteCycleDFS struct {
	adj   map[string][]string
	color map[string]int
	path  []string
	cycle []string
}

func (d *wfRouteCycleDFS) visit(id string) bool {
	d.color[id] = wfRouteColorGray
	d.path = append(d.path, id)
	for _, next := range d.adj[id] {
		if d.visitEdge(next) {
			return true
		}
	}
	d.path = d.path[:len(d.path)-1]
	d.color[id] = wfRouteColorBlack
	return false
}

func (d *wfRouteCycleDFS) visitEdge(next string) bool {
	switch d.color[next] {
	case wfRouteColorWhite:
		return d.visit(next)
	case wfRouteColorGray:
		start := 0
		for i, p := range d.path {
			if p == next {
				start = i
				break
			}
		}
		d.cycle = append(append([]string(nil), d.path[start:]...), next)
		return true
	}
	return false
}

func wfTopoSort(gates []wfGate) []string {
	inDeg := map[string]int{}
	children := map[string][]string{}
	for _, g := range gates {
		inDeg[g.id] = len(g.dependsOn)
		children[g.id] = nil
	}
	for _, g := range gates {
		for _, dep := range g.dependsOn {
			children[dep] = append(children[dep], g.id)
		}
	}

	var ready []string
	for _, g := range gates {
		if inDeg[g.id] == 0 {
			ready = append(ready, g.id)
		}
	}
	sort.Strings(ready)

	var out []string
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		out = append(out, id)
		for _, child := range children[id] {
			inDeg[child]--
			if inDeg[child] == 0 {
				ready = wfInsertSorted(ready, child)
			}
		}
	}

	if len(out) != len(gates) {
		return nil
	}
	return out
}

func wfInsertSorted(ready []string, child string) []string {
	pos := 0
	for pos < len(ready) && ready[pos] < child {
		pos++
	}
	ready = append(ready, "")
	copy(ready[pos+1:], ready[pos:])
	ready[pos] = child
	return ready
}

type wfGateRunRecord struct {
	id              string
	runID           string
	gateID          string
	startedAt       int64
	finishedAt      int64
	exitCode        *int
	decision        string
	command         string
	stdoutTail      string
	stderrTail      string
	durationMs      int64
	durationMsValid bool
}

type wfRunRecord struct {
	id           string
	workflowName string
	startedAt    int64
	finishedAt   *int64
	status       string
	trigger      *string
	gates        []wfGateRunRecord
}

type wfRunSummary struct {
	id           string
	workflowName string
	startedAt    int64
	finishedAt   *int64
	status       string
	trigger      *string
	gateCount    int
}

func workflowFindDir() string {
	cwd, err := os.Getwd()
	if err != nil {
		abs, _ := filepath.Abs(wfDefaultWorkflowsDir)
		return abs
	}
	dir := cwd
	for i := 0; i < 50; i++ {
		candidate := filepath.Join(dir, ".sigmashake", "workflows")
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	abs, _ := filepath.Abs(filepath.Join(cwd, wfDefaultWorkflowsDir))
	return abs
}

func wfWorkflowPath(dir, name string) string {
	return filepath.Join(dir, name+".workflow")
}

func wfListFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".workflow") {
			names = append(names, strings.TrimSuffix(e.Name(), ".workflow"))
		}
	}
	sort.Strings(names)
	return names
}

func wfLoadWorkflow(name string, jsonOut bool) *wfWorkflow {
	if !wfNameRE().MatchString(name) {
		wfLoadFail(jsonOut, fmt.Sprintf("name '%s' must be 1-40 lowercase alphanumeric + hyphens", name))
		return nil
	}
	dir := workflowFindDir()
	path := wfWorkflowPath(dir, name)
	if _, err := os.Stat(path); err != nil {
		wfLoadNotFound(name, path, jsonOut)
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		wfLoadFail(jsonOut, fmt.Sprintf("workflow '%s' unreadable: %s", name, err))
		return nil
	}
	wf, errs := wfLoadAndValidate(string(body))
	if wf == nil || len(errs) > 0 {
		wfLoadParseFailed(name, path, errs, jsonOut)
		return nil
	}
	return wf
}

func wfLoadFail(jsonOut bool, msg string) {
	if jsonOut {
		wfPrintJSON(map[string]any{"error": msg})
	} else {
		wfLogErr(msg)
	}
}

func wfLoadNotFound(name, path string, jsonOut bool) {
	msg := fmt.Sprintf("workflow '%s' not found at %s", name, path)
	wfLoadFail(jsonOut, msg)
	if !jsonOut {
		wfLogInfo(fmt.Sprintf("Run \"ssg workflow new %s\" to scaffold one.", name))
	}
}

func wfLoadParseFailed(name, path string, errs []wfParseError, jsonOut bool) {
	if jsonOut {
		wfPrintJSON(map[string]any{
			"error":  "workflow parse failed",
			"file":   path,
			"errors": wfErrorsJSON(errs),
		})
		return
	}
	wfLogErr(fmt.Sprintf("workflow '%s' has %d error(s):", name, len(errs)))
	for _, e := range errs {
		prefix := ""
		if e.line > 0 {
			prefix = fmt.Sprintf("line %d: ", e.line)
		}
		wfLogErr(fmt.Sprintf("  %s%s", prefix, e.message))
	}
}

func wfErrorsJSON(errs []wfParseError) []map[string]any {
	out := make([]map[string]any, 0, len(errs))
	for _, e := range errs {
		m := map[string]any{"message": e.message}
		if e.line > 0 {
			m["line"] = e.line
		}
		out = append(out, m)
	}
	return out
}

func wfPrintJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Println("{}")
		return
	}
	fmt.Println(string(b))
}

func newWorkflowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workflow <subcommand>",
		Short: "Declarative agent gate workflows (Workstream 25)",
		Long: "ssg workflow — declarative agent gate workflows (Workstream 25)\n\n" +
			"Workflow files live at .sigmashake/workflows/<name>.workflow (TOML).\n" +
			"Each gate has either must_pass = \"<shell>\" or must_pass_eval = \"<ssg ...>\".\n" +
			"on_fail = deny|ask|warn  (default: deny).\n\n" +
			"Examples:\n" +
			"  ssg workflow new ship-pr\n" +
			"  ssg workflow validate ship-pr\n" +
			"  ssg workflow run ship-pr --trigger=cli\n" +
			"  ssg workflow status --json",
	}
	cmd.AddCommand(
		newWorkflowListCmd(),
		newWorkflowValidateCmd(),
		newWorkflowRunCmd(),
		newWorkflowResumeCmd(),
		newWorkflowStatusCmd(),
		newWorkflowNewCmd(),
		newWorkflowTraceCmd(),
	)
	return cmd
}

func newWorkflowListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List .workflow files in .sigmashake/workflows/",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return wfRunList(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newWorkflowValidateCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "validate <name>",
		Short: "Parse + validate a workflow file",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return wfRunValidate(name, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newWorkflowRunCmd() *cobra.Command {
	var (
		jsonOut bool
		trigger string
		noMemo  bool
	)
	cmd := &cobra.Command{
		Use:   "run <name>",
		Short: "Execute a workflow's gates in topological order",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			wfRunNoMemoFlag = noMemo
			return wfRunRun(name, trigger, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	cmd.Flags().StringVar(&trigger, "trigger", "cli", "free-form trigger label persisted on the run row")
	cmd.Flags().BoolVar(&noMemo, "no-memo", false, "bypass memo_paths cache reads (a passing gate still writes a fresh memo)")
	return cmd
}

var wfRunNoMemoFlag bool

func newWorkflowResumeCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "resume <run-id>",
		Short: "Continue a paused (on_fail=ask) or interrupted workflow run",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return wfRunResume(args[0], jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newWorkflowStatusCmd() *cobra.Command {
	var (
		jsonOut bool
		id      string
		limit   int
	)
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Recent runs, or detail for one run",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return wfRunStatus(id, limit, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	cmd.Flags().StringVar(&id, "id", "", "run UUID to show detail for")
	cmd.Flags().IntVar(&limit, "limit", 20, "max recent runs to list (clamped 1-500)")
	return cmd
}

func newWorkflowNewCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "new <name>",
		Short: "Scaffold a starter .workflow file",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return wfRunNew(name, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func wfRunList(jsonOut bool) error {
	dir := workflowFindDir()
	names := wfListFiles(dir)

	if jsonOut {
		wfPrintJSON(map[string]any{"dir": dir, "workflows": names})
		return nil
	}

	fmt.Println("")
	fmt.Printf("ssg Workflows  —  %s\n", dir)
	fmt.Println("")
	if len(names) == 0 {
		fmt.Println("  (no workflows yet — run \"ssg workflow new <name>\" to scaffold)")
		fmt.Println("")
		return nil
	}
	for _, n := range names {
		fmt.Printf("  %s\n", n)
	}
	fmt.Println("")
	return nil
}

func wfRunValidate(name string, jsonOut bool) error {
	if name == "" {
		if jsonOut {
			wfPrintJSON(map[string]any{"error": "usage: ssg workflow validate <name>"})
		} else {
			wfLogErr("usage: ssg workflow validate <name>")
		}
		osExit(1)
	}
	wf := wfLoadWorkflow(name, jsonOut)
	if wf == nil {
		osExit(1)
	}
	if jsonOut {
		wfPrintJSON(map[string]any{
			"ok":         true,
			"name":       wf.name,
			"gate_count": len(wf.gates),
			"order":      wf.order,
		})
		return nil
	}
	fmt.Println("")
	fmt.Printf("ssg Workflow  —  %s\n", wf.name)
	if wf.description != "" {
		fmt.Printf("  %s\n", wf.description)
	}
	fmt.Println("")
	fmt.Printf("  %d gate(s) — execution order:\n", len(wf.gates))
	byID := map[string]wfGate{}
	for _, g := range wf.gates {
		byID[g.id] = g
	}
	for i, gateID := range wf.order {
		g := byID[gateID]
		cmd := g.mustPass
		if cmd == "" {
			cmd = "(eval) " + g.mustPassEval
		}
		fmt.Printf("    %d. %s  on_fail=%s  %s\n", i+1, g.id, g.onFail, cmd)
	}
	fmt.Println("")
	return nil
}

func wfRunRun(name, trigger string, jsonOut bool) error {
	if name == "" {
		wfFailExit(jsonOut, 1, "usage: ssg workflow run <name>")
	}
	wf := wfLoadWorkflow(name, jsonOut)
	if wf == nil {
		osExit(1)
	}

	ctx := context.WithValue(context.Background(), wfNoMemoCtxKey, wfRunNoMemoFlag)
	database := wfOpenDBFailExit(jsonOut)
	defer database.Close()

	wfEnsureWorkflowFailExit(ctx, database, jsonOut)

	record, err := wfExecuteWorkflow(ctx, database, wf, trigger)
	if err != nil {
		wfFailExit(jsonOut, 2, fmt.Sprintf("workflow execution error: %s", err))
	}
	_ = wfRotateRuns(ctx, database.SQLDB(), wfRunsMaxRows)

	wfReportRunAndExit(record, jsonOut)
	return nil
}

func wfFailExit(jsonOut bool, code int, msg string) {
	wfEmitErr(jsonOut, msg)
	osExit(code)
}

func wfOpenDBFailExit(jsonOut bool) *db.DB {
	database, err := db.Open(config.DBPath())
	if err != nil {
		wfFailExit(jsonOut, 1, fmt.Sprintf("Database unavailable: %s", err))
	}
	return database
}

func wfEnsureWorkflowFailExit(ctx context.Context, database *db.DB, jsonOut bool) {
	if err := database.EnsureWorkflow(ctx); err != nil {
		wfFailExit(jsonOut, 1, fmt.Sprintf("Database unavailable: %s", err))
	}
}

func wfReportRunAndExit(rec *wfRunRecord, jsonOut bool) {
	if jsonOut {
		wfPrintJSON(wfSerializeRun(rec))
	} else {
		wfPrintRunPretty(rec)
	}

	if rec.status == "failed" || rec.status == "aborted" {
		osExit(2)
	}
	if rec.status == "paused" {
		osExit(3)
	}
	if rec.status == "deferred" {
		wfLogInfo(fmt.Sprintf("workflow '%s' deferred — resume with: ssg workflow resume %s", rec.workflowName, rec.id))
		osExit(wfExitDeferred)
	}
}

func wfRunResume(runID string, jsonOut bool) error {
	if runID == "" {
		wfFailExit(jsonOut, 1, "usage: ssg workflow resume <run-id>")
	}

	ctx := context.Background()
	database := wfOpenDBFailExit(jsonOut)
	defer database.Close()

	wfEnsureWorkflowFailExit(ctx, database, jsonOut)

	sdb := database.SQLDB()
	prior := wfResumePrior(ctx, sdb, runID, jsonOut)

	wf := wfLoadWorkflow(prior.workflowName, jsonOut)
	if wf == nil {
		osExit(1)
	}

	rc := newWfRunCtx(ctx, sdb, database, wf, runID)
	wfResumeSeedOutcomes(rc, prior)

	graph, runOpts := wfResumePrepare(rc, wf, runID, jsonOut)

	runErr := wfResumeGraph(ctx, graph, rc, runID, runOpts)

	wfResumeDeriveStatus(ctx, sdb, rc, runID)
	finishedAt := time.Now().Unix()
	_, _ = sdb.ExecContext(ctx, wfRunUpdateSQL, finishedAt, rc.runStatus, runID)

	if runErr != nil {
		wfFailExit(jsonOut, 2, fmt.Sprintf("workflow '%s': resume error: %s", wf.name, runErr))
	}

	updated, err := wfGetRun(ctx, sdb, runID)
	if err != nil || updated == nil {
		wfFailExit(jsonOut, 2, fmt.Sprintf("run '%s' vanished after resume", runID))
	}

	_ = wfRotateRuns(ctx, sdb, wfRunsMaxRows)

	wfReportRunAndExit(updated, jsonOut)
	return nil
}

func wfResumePrepare(rc *wfRunCtx, wf *wfWorkflow, runID string, jsonOut bool) (*flow.Graph, flow.RunOptions) {
	if err := wfRetryDeferredGates(rc, wf); err != nil {
		wfFailExit(jsonOut, 2, fmt.Sprintf("workflow '%s': retrying deferred/blocked gates: %s", wf.name, err))
	}

	graph, buildErr := wfBuildGraph(rc)
	if buildErr != nil {
		wfFailExit(jsonOut, 2, fmt.Sprintf("workflow '%s': building graph: %s", wf.name, buildErr))
	}
	cp, cpErr := wfBuildCheckpointer()
	if cpErr != nil {
		wfFailExit(jsonOut, 1, fmt.Sprintf("checkpoint directory unavailable: %s", cpErr))
	}

	runOpts := flow.RunOptions{RunID: runID, Timeout: wfFlowRunTimeout, Checkpointer: cp}
	if askNames := wfGateAskNames(wf); len(askNames) > 0 {
		runOpts.Interrupt = &flow.Interrupt{After: askNames}
	}
	return graph, runOpts
}

func wfResumePrior(ctx context.Context, sdb *sql.DB, runID string, jsonOut bool) *wfRunRecord {
	prior, err := wfGetRun(ctx, sdb, runID)
	if err != nil || prior == nil {
		wfFailExit(jsonOut, 1, fmt.Sprintf("run '%s' not found", runID))
	}
	if prior.status != "paused" && prior.status != "running" && prior.status != "deferred" {
		wfFailExit(jsonOut, 1, fmt.Sprintf("run '%s' is '%s', not resumable (only 'paused', 'running', or 'deferred' runs can be resumed)", runID, prior.status))
	}
	return prior
}

func wfResumeSeedOutcomes(rc *wfRunCtx, prior *wfRunRecord) {
	for _, g := range prior.gates {
		decision := g.decision
		if decision == "ask" {
			decision = "pass"
		}
		rc.gateOutcomes[g.gateID] = decision
	}
}

func wfResumeGraph(ctx context.Context, graph *flow.Graph, rc *wfRunCtx, runID string, runOpts flow.RunOptions) error {
	result, runErr := graph.Resume(ctx, runID, runOpts)
	runErr = wfAutoResume(ctx, graph, rc, runID, runOpts, result, runErr)
	if runErr != nil {
		rc.setAborted()
	}
	return runErr
}

func wfResumeDeriveStatus(ctx context.Context, sdb *sql.DB, rc *wfRunCtx, runID string) {
	if rc.runStatus == "aborted" || rc.runStatus == "paused" {
		return
	}
	failed := false
	deferredAny := false
	if full, gerr := wfGetRun(ctx, sdb, runID); gerr == nil && full != nil {
		failed, deferredAny = wfLatestDecisionFlags(full)
	}
	rc.runStatus = wfStatusFromFlags(failed, deferredAny)
}

func wfLatestDecisionFlags(full *wfRunRecord) (failed, deferredAny bool) {
	latest := map[string]string{}
	for _, g := range full.gates {
		latest[g.gateID] = g.decision
	}
	for _, decision := range latest {
		wfFlagDecision(decision, &failed, &deferredAny)
	}
	return failed, deferredAny
}

func wfRunStatus(id string, limit int, jsonOut bool) error {
	if limit <= 0 {
		limit = 20
	}

	ctx := context.Background()
	database, err := db.Open(config.DBPath())
	if err != nil {
		wfEmitErr(jsonOut, fmt.Sprintf("Database unavailable: %s", err))
		return nil
	}
	defer database.Close()

	if err := database.EnsureWorkflow(ctx); err != nil {
		wfEmitErr(jsonOut, fmt.Sprintf("Database unavailable: %s", err))
		return nil
	}

	sdb := database.SQLDB()

	if id != "" {
		wfStatusOne(ctx, sdb, id, jsonOut)
		return nil
	}
	wfStatusList(ctx, sdb, limit, jsonOut)
	return nil
}

func wfStatusOne(ctx context.Context, sdb *sql.DB, id string, jsonOut bool) {
	rec, gerr := wfGetRun(ctx, sdb, id)
	if gerr != nil || rec == nil {
		wfEmitErr(jsonOut, fmt.Sprintf("run '%s' not found", id))
		return
	}
	if jsonOut {
		wfPrintJSON(wfSerializeRun(rec))
	} else {
		wfPrintRunPretty(rec)
	}
}

func wfStatusList(ctx context.Context, sdb *sql.DB, limit int, jsonOut bool) {
	rows, lerr := wfListRecentRuns(ctx, sdb, limit)
	if lerr != nil {
		wfEmitErr(jsonOut, fmt.Sprintf("query failed: %s", lerr))
		return
	}
	if jsonOut {
		wfPrintJSON(map[string]any{"runs": wfSerializeSummaries(rows)})
		return
	}
	fmt.Println("")
	fmt.Println("ssg Workflow Runs")
	fmt.Println("")
	if len(rows) == 0 {
		fmt.Println("  (no runs yet)")
		fmt.Println("")
		return
	}
	for _, r := range rows {
		wfPrintRunSummaryRow(r)
	}
	fmt.Println("")
}

func wfPrintRunSummaryRow(r wfRunSummary) {
	dur := "in progress"
	if r.finishedAt != nil {
		dur = fmt.Sprintf("%ds", *r.finishedAt-r.startedAt)
	}
	shortID := r.id
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	fmt.Printf("  %s  %s  %s  %d gate(s)  %s\n",
		shortID, padRight(r.workflowName, 20), padRight(r.status, 8), r.gateCount, dur)
}

func wfEmitErr(jsonOut bool, msg string) {
	if jsonOut {
		wfPrintJSON(map[string]any{"error": msg})
		return
	}
	wfLogErr(msg)
}

func wfRunNew(name string, jsonOut bool) error {
	if name == "" {
		wfEmitErr(jsonOut, "usage: ssg workflow new <name>")
		osExit(1)
	}
	if !wfNameRE().MatchString(name) {
		wfEmitErr(jsonOut, fmt.Sprintf("name '%s' must be 1-40 lowercase alphanumeric + hyphens", name))
		osExit(1)
	}
	dir := workflowFindDir()
	if err := wfTestDirGuard(dir); err != nil {
		wfEmitErr(jsonOut, err.Error())
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
			wfEmitErr(jsonOut, fmt.Sprintf("mkdir failed: %s", mkErr))
			osExit(1)
		}
	}
	path := wfWorkflowPath(dir, name)
	if _, err := os.Stat(path); err == nil {
		wfEmitErr(jsonOut, fmt.Sprintf("workflow '%s' already exists at %s", name, path))
		osExit(1)
	}
	template := fmt.Sprintf(`name = "%s"
description = "Scaffolded by ssg workflow new — edit gates below."

[[gate]]
id = "lint"
must_pass = "echo 'replace with your lint command'"
on_fail = "deny"

[[gate]]
id = "test"
must_pass = "echo 'replace with your test command'"
depends_on = ["lint"]
on_fail = "deny"

`, name)
	if err := atomicWrite(path, template); err != nil {
		wfEmitErr(jsonOut, fmt.Sprintf("write failed: %s", err))
		osExit(1)
	}
	if jsonOut {
		wfPrintJSON(map[string]any{"ok": true, "path": path})
	} else {
		fmt.Printf("Created %s\n", path)
		fmt.Printf("Edit the file, then run: ssg workflow run %s\n", name)
	}
	return nil
}

const (
	wfRunInsertSQL = `INSERT INTO workflow_runs
  (id, workflow_name, started_at, finished_at, status, trigger)
  VALUES (?, ?, ?, ?, ?, ?)`

	wfRunUpdateSQL = `UPDATE workflow_runs
  SET finished_at = ?, status = ? WHERE id = ?`

	wfGateInsertSQL = `INSERT INTO workflow_gate_runs
  (id, run_id, gate_id, started_at, finished_at, exit_code, decision, command, stdout_tail, stderr_tail, duration_ms)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
)

const wfFlowRunTimeout = 24 * time.Hour

type wfRunCtx struct {
	ctx      context.Context
	sdb      *sql.DB
	db       *db.DB
	runID    string
	wf       *wfWorkflow
	byID     map[string]wfGate
	routedTo map[string]bool

	gateRecords       []wfGateRunRecord
	gateOutcomes      map[string]string
	gateSkipped       map[string]bool
	runStatus         string
	justPausedForReal bool

	evaluatorCache flow.Evaluator
	hub            *terminal.Hub

	noMemo bool
}

type wfNoMemoCtxKeyType struct{}

var wfNoMemoCtxKey = wfNoMemoCtxKeyType{}

func newWfRunCtx(ctx context.Context, sdb *sql.DB, database *db.DB, wf *wfWorkflow, runID string) *wfRunCtx {
	byID := map[string]wfGate{}
	for _, g := range wf.gates {
		byID[g.id] = g
	}
	routedTo := map[string]bool{}
	for _, g := range wf.gates {
		for _, tgt := range g.routeOnPass {
			routedTo[tgt] = true
		}
		for _, tgt := range g.routeOnFail {
			routedTo[tgt] = true
		}
	}
	noMemo, _ := ctx.Value(wfNoMemoCtxKey).(bool)
	return &wfRunCtx{
		ctx: ctx, sdb: sdb, db: database, runID: runID, wf: wf, byID: byID,
		routedTo:     routedTo,
		gateOutcomes: map[string]string{},
		gateSkipped:  map[string]bool{},
		runStatus:    "passed",
		noMemo:       noMemo,
	}
}

func (rc *wfRunCtx) now() int64 { return time.Now().Unix() }

func (rc *wfRunCtx) halted() bool {
	return rc.runStatus == "aborted" || rc.runStatus == "paused"
}

func (rc *wfRunCtx) setAborted() { rc.runStatus = "aborted" }

func (rc *wfRunCtx) setPaused() {
	if rc.runStatus == "passed" {
		rc.runStatus = "paused"
	}
}

func (rc *wfRunCtx) insertGate(g *wfGateRunRecord) error {
	var ec any
	if g.exitCode != nil {
		ec = *g.exitCode
	}
	_, err := rc.sdb.ExecContext(rc.ctx, wfGateInsertSQL,
		g.id, g.runID, g.gateID, g.startedAt, g.finishedAt,
		ec, g.decision, g.command, g.stdoutTail, g.stderrTail, g.durationMs)
	return err
}

func (rc *wfRunCtx) recordSkip(gate wfGate) error {
	started := rc.now()
	cmd := gate.mustPass
	if cmd == "" {
		cmd = gate.mustPassEval
	}
	if cmd == "" {
		cmd = gate.mustPassGoverned
	}
	rec := wfGateRunRecord{
		id: wfUUID(), runID: rc.runID, gateID: gate.id,
		startedAt: started, finishedAt: started,
		exitCode: nil, decision: "skip", command: cmd,
		durationMs: 0, durationMsValid: true,
	}
	for _, dep := range gate.dependsOn {
		if d := rc.gateOutcomes[dep]; d == "deferred" || d == "blocked" {
			rec.stdoutTail = wfSkipDeferredMarker + dep + "(" + d + ")"
			break
		}
	}
	if err := rc.insertGate(&rec); err != nil {
		return err
	}
	rc.gateRecords = append(rc.gateRecords, rec)
	rc.gateOutcomes[gate.id] = "skip"
	return nil
}

func (rc *wfRunCtx) blockedBy(gate wfGate) bool {
	for _, dep := range gate.dependsOn {
		d := rc.gateOutcomes[dep]
		if d == "fail" || d == "timeout" || d == "skip" || d == "ask" || d == "denied" || d == "blocked" || d == "deferred" {
			return true
		}
	}
	return false
}

func (rc *wfRunCtx) evaluator() (flow.Evaluator, error) {
	if rc.evaluatorCache != nil {
		return rc.evaluatorCache, nil
	}
	if rc.db == nil {
		return nil, fmt.Errorf("must_pass_governed: no database connection available for rule loading")
	}
	rules, err := rc.db.ListRules(rc.ctx)
	if err != nil {
		return nil, fmt.Errorf("must_pass_governed: loading rules: %w", err)
	}
	rules = guardrails.ApplyToRules(rules)
	_, _, ruleMeta, _, serErr := serialize.BuildWire(rules)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(rules))
	}
	eng := goengine.NewConfigured()
	if err := eng.LoadRules(rules, ruleMeta, true); err != nil {
		return nil, fmt.Errorf("must_pass_governed: loading rules into engine: %w", err)
	}
	rc.evaluatorCache = eng
	return eng, nil
}

func (rc *wfRunCtx) terminalSession() (flow.TerminalSessionFunc, error) {
	if rc.hub == nil {
		rc.hub = terminal.NewHub()
	}
	return flow.SharedTerminalSession(rc.hub), nil
}

func wfCommandInput(command string) json.RawMessage {
	b, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func wfTailBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return fmt.Sprintf("…[truncated %dB]\n%s", len(s)-maxBytes, s[len(s)-maxBytes:])
}

func wfBuildGraph(rc *wfRunCtx) (*flow.Graph, error) {
	graph := flow.NewGraph(wfBuildSchema(rc.wf))

	if err := wfAddGateNodes(graph, rc); err != nil {
		return nil, err
	}

	routedTo := map[string]bool{}
	for _, g := range rc.wf.gates {
		for _, tgt := range g.routeOnPass {
			routedTo[tgt] = true
		}
		for _, tgt := range g.routeOnFail {
			routedTo[tgt] = true
		}
	}

	var start []string
	for _, g := range rc.wf.gates {
		if err := wfAddGateEdges(graph, rc, g); err != nil {
			return nil, err
		}
		if len(g.dependsOn) == 0 && !routedTo[g.id] {
			start = append(start, g.id)
		}
	}
	if err := graph.SetStart(start...); err != nil {
		return nil, err
	}
	return graph, nil
}

func wfBuildSchema(wf *wfWorkflow) flow.Schema {
	schema := flow.Schema{}
	for _, g := range wf.gates {
		if g.mustPassGoverned != "" {
			schema["eval:"+g.id] = flow.ChannelSpec{Name: "eval:" + g.id, Reducer: flow.LastWrite}
			schema["term:"+g.id] = flow.ChannelSpec{Name: "term:" + g.id, Reducer: flow.LastWrite}
		}
	}
	return schema
}

func wfAddGateNodes(graph *flow.Graph, rc *wfRunCtx) error {
	for _, g := range rc.wf.gates {
		if g.mustPassGoverned != "" {
			if err := wfGovernedGateNode(graph, rc, g); err != nil {
				return err
			}
			continue
		}
		node := wfRegularGateNode(rc, g)
		if err := graph.AddNode(node); err != nil {
			return err
		}
	}
	return nil
}

func wfAddGateEdges(graph *flow.Graph, rc *wfRunCtx, g wfGate) error {
	for _, dep := range g.dependsOn {
		if err := graph.AddEdge(dep, g.id); err != nil {
			return err
		}
	}
	if g.mustPassGoverned == "" && (len(g.routeOnPass) > 0 || len(g.routeOnFail) > 0) {
		if err := graph.AddConditionalEdge(g.id, wfGateRouter(rc, g)); err != nil {
			return err
		}
	}
	return nil
}

func wfGateRouter(rc *wfRunCtx, gate wfGate) flow.Router {
	pass := append([]string(nil), gate.routeOnPass...)
	fail := append([]string(nil), gate.routeOnFail...)
	return func(from string, outcome flow.Outcome, st *flow.State) ([]string, error) {
		switch rc.gateOutcomes[gate.id] {
		case "pass":
			return pass, nil
		case "fail", "timeout", "blocked":
			return fail, nil
		default:
			return nil, nil
		}
	}
}

func wfRegularGateNode(rc *wfRunCtx, gate wfGate) flow.Node {
	return flow.Func(gate.id, func(ctx context.Context, st *flow.State) (flow.Outcome, error) {
		if _, already := rc.gateOutcomes[gate.id]; already {
			return flow.Outcome{}, nil
		}
		haltSkip := !rc.routedTo[gate.id] && rc.halted()
		if rc.blockedBy(gate) || haltSkip {
			if err := rc.recordSkip(gate); err != nil {
				return flow.Outcome{}, err
			}
			return flow.Outcome{Label: "skip"}, nil
		}
		decision, err := wfExecuteGateOnce(rc, gate, true)
		if err != nil {
			return flow.Outcome{}, err
		}
		return flow.Outcome{Label: decision}, nil
	})
}

func wfExecuteGateOnce(rc *wfRunCtx, gate wfGate, applyRunEffects bool) (string, error) {
	hit, err := wfRecordMemoHit(rc, gate)
	if err != nil {
		return "", err
	}
	if hit {
		return "pass", nil
	}

	argv, display, isRemote, gerr := wfResolveGateCommand(gate)
	if gerr != nil {
		return "", gerr
	}
	gateStartedAt := rc.now()
	gateStartMono := time.Now()
	exitCode, stdout, stderr, timedOut := wfSpawnGate(argv, time.Duration(gate.timeoutSeconds)*time.Second)
	gateDurationMs := time.Since(gateStartMono).Milliseconds()
	gateFinishedAt := rc.now()
	var decision string
	var aborts, pauses bool
	if isRemote {
		decision, aborts, pauses = wfClassifyRemoteGate(exitCode, timedOut, gate.onFail)
	} else {
		decision, aborts, pauses = wfClassifyGate(exitCode, timedOut, gate.onFail)
	}

	ec := exitCode
	grec := wfGateRunRecord{
		id: wfUUID(), runID: rc.runID, gateID: gate.id,
		startedAt: gateStartedAt, finishedAt: gateFinishedAt,
		exitCode: &ec, decision: decision, command: display,
		stdoutTail:      stdout,
		stderrTail:      stderr,
		durationMs:      gateDurationMs,
		durationMsValid: true,
	}
	if err := rc.insertGate(&grec); err != nil {
		return "", err
	}
	rc.gateRecords = append(rc.gateRecords, grec)
	rc.gateOutcomes[gate.id] = decision

	if wfGateMemoizable(gate) && decision == "pass" {
		wfMemoWrite(gate, rc.runID)
	}

	if applyRunEffects {
		rc.applyGateEffects(aborts, pauses)
	}
	return decision, nil
}

func wfGateMemoizable(gate wfGate) bool {
	return gate.mustPass != "" && len(gate.memoPaths) > 0
}

func wfRecordMemoHit(rc *wfRunCtx, gate wfGate) (bool, error) {
	if !wfGateMemoizable(gate) || rc.noMemo {
		return false, nil
	}
	key, hit := wfMemoCheck(gate)
	if !hit {
		return false, nil
	}
	now := rc.now()
	ec := 0
	grec := wfGateRunRecord{
		id: wfUUID(), runID: rc.runID, gateID: gate.id,
		startedAt: now, finishedAt: now,
		exitCode: &ec, decision: "pass", command: gate.mustPass,
		stdoutTail:      wfMemoHitMarker + key,
		durationMs:      0,
		durationMsValid: true,
	}
	if err := rc.insertGate(&grec); err != nil {
		return false, err
	}
	rc.gateRecords = append(rc.gateRecords, grec)
	rc.gateOutcomes[gate.id] = "pass"
	return true, nil
}

func wfResolveGateCommand(gate wfGate) (argv []string, display string, isRemote bool, err error) {
	argv, display, err = wfGateArgv(gate)
	if err != nil {
		return nil, "", false, err
	}
	isRemote = gate.mustPass != "" && gate.runOn != "" && gate.runOn != "linux"
	if isRemote {
		rargv, rdisplay, rerr := wfBuildRemoteArgv(gate)
		if rerr != nil {
			return nil, "", false, rerr
		}
		argv, display = rargv, rdisplay
	}
	return argv, display, isRemote, nil
}

func (rc *wfRunCtx) applyGateEffects(aborts, pauses bool) {
	if aborts {
		rc.setAborted()
	}
	if pauses {
		rc.setPaused()
		rc.justPausedForReal = true
	}
}

func wfRetryDeferredGates(rc *wfRunCtx, wf *wfWorkflow) error {
	for _, id := range wf.order {
		gate, ok := rc.byID[id]
		if !ok || gate.mustPass == "" {
			continue
		}
		switch rc.gateOutcomes[id] {
		case "deferred", "blocked":
			if _, err := wfExecuteGateOnce(rc, gate, false); err != nil {
				return err
			}
		case "skip":
			if rc.blockedBy(gate) {
				continue
			}
			if _, err := wfExecuteGateOnce(rc, gate, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func wfGovernedGateNode(graph *flow.Graph, rc *wfRunCtx, gate wfGate) error {
	evalChannel := "eval:" + gate.id
	outputChannel := "term:" + gate.id

	evaluator, err := rc.evaluator()
	if err != nil {
		return err
	}
	evalNode, err := flow.NewEvalNode(gate.id, wfGovernedProducer(rc, gate), evaluator, flow.EvalOptions{
		Permitted:      []string{"execute"},
		ResultsChannel: evalChannel,
	})
	if err != nil {
		return err
	}
	if err := graph.AddNode(evalNode); err != nil {
		return err
	}

	session, err := rc.terminalSession()
	if err != nil {
		return err
	}
	rawTerm, err := flow.NewTerminalNode(gate.id+"@exec", flow.TerminalNodeOptions{
		Session:       session,
		Command:       func(ctx context.Context, st *flow.State) (string, error) { return gate.mustPassGoverned, nil },
		Timeout:       time.Duration(gate.timeoutSeconds) * time.Second,
		OutputChannel: outputChannel,
	})
	if err != nil {
		return err
	}
	execWrapper := flow.Func(gate.id+"@exec", func(ctx context.Context, st *flow.State) (flow.Outcome, error) {
		return wfGovernedExecRun(ctx, st, rc, gate, rawTerm, outputChannel)
	})
	if err := graph.AddNode(execWrapper); err != nil {
		return err
	}

	deniedNode := flow.Func(gate.id+"@denied", func(ctx context.Context, st *flow.State) (flow.Outcome, error) {
		return wfGovernedDeniedRun(rc, gate)
	})
	if err := graph.AddNode(deniedNode); err != nil {
		return err
	}

	return graph.AddConditionalEdge(gate.id, flow.RouteOnApproval(evalChannel, gate.id+"@exec", gate.id+"@denied"))
}

func wfGovernedProducer(rc *wfRunCtx, gate wfGate) func(ctx context.Context, st *flow.State) ([]flow.ToolCall, error) {
	return func(ctx context.Context, st *flow.State) ([]flow.ToolCall, error) {
		haltSkip := !rc.routedTo[gate.id] && rc.halted()
		if rc.blockedBy(gate) || haltSkip {
			rc.gateSkipped[gate.id] = true
			return nil, nil
		}
		return []flow.ToolCall{{
			Tool:     "Bash",
			Input:    wfCommandInput(gate.mustPassGoverned),
			Expected: flow.VerdictAllow,
		}}, nil
	}
}

func wfGovernedExecRun(ctx context.Context, st *flow.State, rc *wfRunCtx, gate wfGate, rawTerm flow.Node, outputChannel string) (flow.Outcome, error) {
	startedAt := rc.now()
	startMono := time.Now()
	outcome, runErr := rawTerm.Run(ctx, st)
	durationMs := time.Since(startMono).Milliseconds()
	finishedAt := rc.now()
	if runErr != nil {
		return outcome, fmt.Errorf("gate '%s': governed exec: %w", gate.id, runErr)
	}
	result, _ := outcome.Writes[outputChannel].(flow.CommandResult)
	decision, aborts, pauses := wfClassifyGate(result.ExitCode, false, gate.onFail)
	ec := result.ExitCode
	grec := wfGateRunRecord{
		id: wfUUID(), runID: rc.runID, gateID: gate.id,
		startedAt: startedAt, finishedAt: finishedAt,
		exitCode: &ec, decision: decision, command: gate.mustPassGoverned,
		stdoutTail:      wfTailBytes(result.Output, wfStdioTailBytes),
		durationMs:      durationMs,
		durationMsValid: true,
	}
	if err := rc.commitGovernedRecord(&grec, aborts, pauses); err != nil {
		return flow.Outcome{}, err
	}
	return outcome, nil
}

func wfGovernedDeniedRun(rc *wfRunCtx, gate wfGate) (flow.Outcome, error) {
	startedAt := rc.now()
	startMono := time.Now()
	if rc.gateSkipped[gate.id] {
		if err := rc.recordSkip(gate); err != nil {
			return flow.Outcome{}, err
		}
		return flow.Outcome{}, nil
	}
	decision, aborts, pauses := wfClassifyGate(1, false, gate.onFail)
	decision = "denied"
	grec := wfGateRunRecord{
		id: wfUUID(), runID: rc.runID, gateID: gate.id,
		startedAt: startedAt, finishedAt: rc.now(),
		exitCode: nil, decision: decision, command: gate.mustPassGoverned,
		durationMs:      time.Since(startMono).Milliseconds(),
		durationMsValid: true,
	}
	if err := rc.commitGovernedRecord(&grec, aborts, pauses); err != nil {
		return flow.Outcome{}, err
	}
	return flow.Outcome{}, nil
}

func (rc *wfRunCtx) commitGovernedRecord(grec *wfGateRunRecord, aborts, pauses bool) error {
	if err := rc.insertGate(grec); err != nil {
		return err
	}
	rc.gateRecords = append(rc.gateRecords, *grec)
	rc.gateOutcomes[grec.gateID] = grec.decision
	rc.applyGateEffects(aborts, pauses)
	return nil
}

func wfExecuteWorkflow(ctx context.Context, database *db.DB, wf *wfWorkflow, trigger string) (rec *wfRunRecord, retErr error) {
	sdb := database.SQLDB()
	now := func() int64 { return time.Now().Unix() }

	runID := wfUUID()
	startedAt := now()
	rc := newWfRunCtx(ctx, sdb, database, wf, runID)

	t := trigger
	triggerPtr := &t

	if _, err := sdb.ExecContext(ctx, wfRunInsertSQL,
		runID, wf.name, startedAt, nil, "running", t); err != nil {
		return nil, fmt.Errorf("insert run row: %w", err)
	}

	defer func() {
		finishedAt := now()
		_, _ = sdb.ExecContext(ctx, wfRunUpdateSQL, finishedAt, rc.runStatus, runID)
		if rec != nil {
			rec.finishedAt = &finishedAt
			rec.status = rc.runStatus
		}
	}()

	graph, buildErr := wfBuildGraph(rc)
	if buildErr != nil {
		rc.setAborted()
		retErr = fmt.Errorf("workflow '%s': building graph: %w", wf.name, buildErr)
		rec = &wfRunRecord{id: runID, workflowName: wf.name, startedAt: startedAt, status: rc.runStatus, trigger: triggerPtr}
		return rec, retErr
	}

	runOpts := wfExecuteRunOpts(wf, runID)

	result, runErr := graph.Run(ctx, nil, runOpts)
	runErr = wfAutoResume(ctx, graph, rc, runID, runOpts, result, runErr)
	if runErr != nil {
		rc.setAborted()
		retErr = fmt.Errorf("workflow '%s': %w", wf.name, runErr)
	}

	if retErr == nil && rc.runStatus != "aborted" && rc.runStatus != "paused" {
		failed := false
		deferredAny := false
		for _, r := range rc.gateRecords {
			wfFlagDecision(r.decision, &failed, &deferredAny)
		}
		rc.runStatus = wfStatusFromFlags(failed, deferredAny)
	}

	rec = &wfRunRecord{
		id:           runID,
		workflowName: wf.name,
		startedAt:    startedAt,
		status:       rc.runStatus,
		trigger:      triggerPtr,
		gates:        rc.gateRecords,
	}
	if retErr != nil {
		return rec, retErr
	}
	return rec, nil
}

func wfExecuteRunOpts(wf *wfWorkflow, runID string) flow.RunOptions {
	askNames := wfGateAskNames(wf)

	runOpts := flow.RunOptions{RunID: runID, Timeout: wfFlowRunTimeout}
	cp, cpErr := wfBuildCheckpointer()
	if cpErr != nil {
		wfLogErr(fmt.Sprintf("workflow '%s': checkpoint directory unavailable, ssg workflow resume will not be available for this run: %s", wf.name, cpErr))
	} else {
		runOpts.Checkpointer = cp
		if len(askNames) > 0 {
			runOpts.Interrupt = &flow.Interrupt{After: askNames}
		}
	}
	return runOpts
}

func wfGateAskNames(wf *wfWorkflow) []string {
	var askNames []string
	for _, g := range wf.gates {
		if g.onFail != "ask" {
			continue
		}
		if g.mustPassGoverned != "" {
			askNames = append(askNames, g.id+"@exec", g.id+"@denied")
		} else {
			askNames = append(askNames, g.id)
		}
	}
	return askNames
}

func wfAutoResume(ctx context.Context, graph *flow.Graph, rc *wfRunCtx, runID string, runOpts flow.RunOptions, result *flow.Result, runErr error) error {
	for runErr == nil && result.Status == flow.StatusInterrupted {
		if rc.justPausedForReal {
			break
		}
		rc.justPausedForReal = false
		result, runErr = graph.Resume(ctx, runID, runOpts)
	}
	return runErr
}

func wfFlagDecision(decision string, failed, deferredAny *bool) {
	switch decision {
	case "fail", "timeout", "denied", "blocked":
		*failed = true
	case "deferred":
		*deferredAny = true
	}
}

func wfStatusFromFlags(failed, deferredAny bool) string {
	switch {
	case failed:
		return "failed"
	case deferredAny:
		return "deferred"
	default:
		return "passed"
	}
}

func wfBuildCheckpointer() (*flow.FileCheckpointer, error) {
	if testing.Testing() && os.Getenv("SIGMASHAKE_TEST_DIR") == "" && os.Getenv("SIGMASHAKE_HOME") == "" {
		return nil, fmt.Errorf("refusing to resolve a workflow checkpoint dir under a test binary with no SIGMASHAKE_TEST_DIR/SIGMASHAKE_HOME override — would touch a real workspace")
	}
	wfDir := workflowFindDir()
	if err := wfTestDirGuard(wfDir); err != nil {
		return nil, err
	}
	return flow.NewFileCheckpointer(filepath.Join(wfDir, ".checkpoints"))
}

func wfTestDirGuard(dir string) error {
	if !testing.Testing() {
		return nil
	}
	for _, root := range []string{os.Getenv("SIGMASHAKE_TEST_DIR"), os.Getenv("SIGMASHAKE_HOME"), os.TempDir()} {
		if root != "" && wfPathUnder(dir, root) {
			return nil
		}
	}
	return fmt.Errorf("refusing to use workflows dir %s under a test binary: it is outside SIGMASHAKE_TEST_DIR and SIGMASHAKE_HOME", dir)
}

func wfPathUnder(path, root string) bool {
	norm := func(p string) string {
		p = filepath.Clean(p)
		rest := ""
		for {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				return filepath.Join(r, rest)
			}
			parent := filepath.Dir(p)
			if parent == p {
				return filepath.Join(p, rest)
			}
			rest = filepath.Join(filepath.Base(p), rest)
			p = parent
		}
	}
	rel, err := filepath.Rel(norm(root), norm(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func wfGateArgv(gate wfGate) (argv []string, display string, err error) {
	if gate.mustPass != "" {
		return []string{wfResolvePosixShell(), "-c", gate.mustPass}, gate.mustPass, nil
	}
	if gate.mustPassEval != "" {
		tokens := strings.Fields(strings.TrimSpace(gate.mustPassEval))
		if len(tokens) > 0 && tokens[0] == "ssg" {
			tokens = tokens[1:]
		}
		bin := wfSSGBinary()
		return append([]string{bin}, tokens...), gate.mustPassEval, nil
	}
	return nil, "", fmt.Errorf("gate '%s': missing must_pass / must_pass_eval", gate.id)
}

func wfSSGBinary() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "ssg"
}

var wfCachedPosixShell string

func wfResolvePosixShell() string {
	if wfCachedPosixShell != "" {
		return wfCachedPosixShell
	}
	wfCachedPosixShell = wfResolvePosixShellOS()
	return wfCachedPosixShell
}

func wfClassifyGate(exitCode int, timedOut bool, onFail string) (decision string, aborts, pauses bool) {
	if timedOut {
		return "timeout", onFail == "deny", onFail == "ask"
	}
	if wfIsDeferralExit(exitCode) {
		return "deferred", false, false
	}
	if exitCode == 0 {
		return "pass", false, false
	}
	if onFail == "warn" {
		return "warn", false, false
	}
	if onFail == "ask" {
		return "ask", false, true
	}
	return "fail", true, false
}

func wfSpawnGate(argv []string, timeout time.Duration) (exitCode int, stdout, stderr string, timedOut bool) {
	if len(argv) == 0 {
		return -1, "", "", false
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	winhide.Hide(cmd)
	cmd.Env = os.Environ()

	outTail := newWfTailWriter(wfStdioTailBytes)
	errTail := newWfTailWriter(wfStdioTailBytes)
	cmd.Stdout = outTail
	cmd.Stderr = errTail
	cmd.WaitDelay = time.Duration(wfSigtermGraceMs) * time.Millisecond

	if err := cmd.Start(); err != nil {
		return -1, "", fmt.Sprintf("spawn failed: %s", err), false
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var killTimer *time.Timer
	waitErr := error(nil)
	waiting := true
	for waiting {
		select {
		case <-timer.C:
			timedOut = true
			wfTerminate(cmd)
			killTimer = time.AfterFunc(time.Duration(wfSigtermGraceMs)*time.Millisecond, func() {
				_ = cmd.Process.Kill()
			})
		case waitErr = <-done:
			waiting = false
		}
	}
	if killTimer != nil {
		killTimer.Stop()
	}

	exitCode = wfExitCode(waitErr)
	outText, outTotal := outTail.result()
	errText, errTotal := errTail.result()

	return exitCode,
		wfAnnotateTruncation(outText, outTotal, wfStdioTailBytes),
		wfAnnotateTruncation(errText, errTotal, wfStdioTailBytes),
		timedOut
}

func wfTerminate(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill()
		return
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
	}
}

func wfExitCode(waitErr error) int {
	if waitErr == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		if ee.ProcessState != nil {
			code := ee.ProcessState.ExitCode()
			if code >= 0 {
				return code
			}
		}
	}
	return -1
}

type wfTailWriter struct {
	buf      []byte
	maxBytes int
	total    int
}

func newWfTailWriter(maxBytes int) *wfTailWriter {
	return &wfTailWriter{maxBytes: maxBytes}
}

func (w *wfTailWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.total += n
	switch {
	case n >= w.maxBytes:
		w.buf = append(w.buf[:0], p[n-w.maxBytes:]...)
	case len(w.buf)+n <= w.maxBytes:
		w.buf = append(w.buf, p...)
	default:
		keep := w.maxBytes - n
		next := make([]byte, 0, w.maxBytes)
		next = append(next, w.buf[len(w.buf)-keep:]...)
		next = append(next, p...)
		w.buf = next
	}
	return n, nil
}

func (w *wfTailWriter) result() (string, int) {
	return string(w.buf), w.total
}

func wfAnnotateTruncation(text string, total, maxBytes int) string {
	if total <= maxBytes {
		return text
	}
	return fmt.Sprintf("…[truncated %dB]\n%s", total-maxBytes, text)
}

func wfUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		for i := 0; i < 16; i++ {
			b[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func wfListRecentRuns(ctx context.Context, sdb *sql.DB, limit int) ([]wfRunSummary, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := sdb.QueryContext(ctx, `SELECT r.id, r.workflow_name, r.started_at, r.finished_at, r.status, r.trigger,
              (SELECT COUNT(*) FROM workflow_gate_runs g WHERE g.run_id = r.id) as gate_count
       FROM workflow_runs r WHERE 1=1
       ORDER BY r.started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []wfRunSummary
	for rows.Next() {
		var (
			s        wfRunSummary
			finished sql.NullInt64
			trigger  sql.NullString
		)
		if err := rows.Scan(&s.id, &s.workflowName, &s.startedAt, &finished, &s.status, &trigger, &s.gateCount); err != nil {
			return nil, err
		}
		if finished.Valid {
			v := finished.Int64
			s.finishedAt = &v
		}
		if trigger.Valid {
			v := trigger.String
			s.trigger = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func wfGetRun(ctx context.Context, sdb *sql.DB, runID string) (*wfRunRecord, error) {
	var (
		rec      wfRunRecord
		finished sql.NullInt64
		trigger  sql.NullString
	)
	err := sdb.QueryRowContext(ctx, `SELECT id, workflow_name, started_at, finished_at, status, trigger
       FROM workflow_runs WHERE id = ?`, runID).
		Scan(&rec.id, &rec.workflowName, &rec.startedAt, &finished, &rec.status, &trigger)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if finished.Valid {
		v := finished.Int64
		rec.finishedAt = &v
	}
	if trigger.Valid {
		v := trigger.String
		rec.trigger = &v
	}

	gateRows, err := sdb.QueryContext(ctx, `SELECT id, run_id, gate_id, started_at, finished_at, exit_code,
              decision, command, stdout_tail, stderr_tail, duration_ms
       FROM workflow_gate_runs
       WHERE run_id = ? ORDER BY started_at ASC, rowid ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer gateRows.Close()

	for gateRows.Next() {
		g, err := wfScanGateRow(gateRows)
		if err != nil {
			return nil, err
		}
		rec.gates = append(rec.gates, g)
	}
	if err := gateRows.Err(); err != nil {
		return nil, err
	}
	return &rec, nil
}

func wfScanGateRow(rows *sql.Rows) (wfGateRunRecord, error) {
	var (
		g         wfGateRunRecord
		gFinished sql.NullInt64
		gExit     sql.NullInt64
		gStdout   sql.NullString
		gStderr   sql.NullString
		gDuration sql.NullInt64
	)
	if err := rows.Scan(&g.id, &g.runID, &g.gateID, &g.startedAt, &gFinished, &gExit,
		&g.decision, &g.command, &gStdout, &gStderr, &gDuration); err != nil {
		return wfGateRunRecord{}, err
	}
	if gFinished.Valid {
		g.finishedAt = gFinished.Int64
	} else {
		g.finishedAt = g.startedAt
	}
	if gExit.Valid {
		v := int(gExit.Int64)
		g.exitCode = &v
	}
	g.stdoutTail = gStdout.String
	g.stderrTail = gStderr.String
	if gDuration.Valid {
		g.durationMs = gDuration.Int64
		g.durationMsValid = true
	}
	return g, nil
}

func wfRotateRuns(ctx context.Context, sdb *sql.DB, maxRows int) error {
	var cnt int
	if err := sdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_runs`).Scan(&cnt); err != nil {
		return err
	}
	if cnt <= maxRows {
		return nil
	}
	excess := cnt - maxRows

	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_gate_runs
       WHERE run_id IN (SELECT id FROM workflow_runs
                        ORDER BY started_at ASC LIMIT ?)`, excess); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_runs
       WHERE id IN (SELECT id FROM workflow_runs
                    ORDER BY started_at ASC LIMIT ?)`, excess); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func wfSerializeRun(r *wfRunRecord) map[string]any {
	gates := make([]map[string]any, 0, len(r.gates))
	for _, g := range r.gates {
		var ec any
		if g.exitCode != nil {
			ec = *g.exitCode
		}
		gates = append(gates, map[string]any{
			"id":          g.id,
			"gate_id":     g.gateID,
			"started_at":  g.startedAt,
			"finished_at": g.finishedAt,
			"exit_code":   ec,
			"decision":    g.decision,
			"command":     g.command,
			"stdout_tail": g.stdoutTail,
			"stderr_tail": g.stderrTail,
		})
	}
	var finishedAt any
	if r.finishedAt != nil {
		finishedAt = *r.finishedAt
	}
	var trigger any
	if r.trigger != nil {
		trigger = *r.trigger
	}
	return map[string]any{
		"id":            r.id,
		"workflow_name": r.workflowName,
		"started_at":    r.startedAt,
		"finished_at":   finishedAt,
		"status":        r.status,
		"trigger":       trigger,
		"gates":         gates,
	}
}

func wfSerializeSummaries(rows []wfRunSummary) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		var finishedAt any
		if r.finishedAt != nil {
			finishedAt = *r.finishedAt
		}
		var trigger any
		if r.trigger != nil {
			trigger = *r.trigger
		}
		out = append(out, map[string]any{
			"id":           r.id,
			"workflowName": r.workflowName,
			"startedAt":    r.startedAt,
			"finishedAt":   finishedAt,
			"status":       r.status,
			"trigger":      trigger,
			"gateCount":    r.gateCount,
		})
	}
	return out
}

func wfPrintRunPretty(r *wfRunRecord) {
	dur := "in progress"
	if r.finishedAt != nil {
		dur = fmt.Sprintf("%ds", *r.finishedAt-r.startedAt)
	}
	fmt.Println("")
	fmt.Printf("ssg Workflow Run  —  %s  ·  %s  ·  %s\n", r.workflowName, r.status, dur)
	fmt.Printf("  id: %s\n", r.id)
	if r.trigger != nil && *r.trigger != "" {
		fmt.Printf("  trigger: %s\n", *r.trigger)
	}
	fmt.Println("")
	for _, g := range r.gates {
		dec := padRight(strings.ToUpper(g.decision), 7)
		ex := ""
		if g.exitCode != nil {
			ex = fmt.Sprintf("exit=%d", *g.exitCode)
		}
		gd := g.finishedAt - g.startedAt
		fmt.Printf("  %s %s %8s  %ds\n", dec, padRight(g.gateID, 20), ex, gd)
		wfPrintStderrTail(g)
	}
	fmt.Println("")
}

func wfPrintStderrTail(g wfGateRunRecord) {
	if g.decision == "pass" || g.decision == "skip" || strings.TrimSpace(g.stderrTail) == "" {
		return
	}
	lines := strings.Split(strings.TrimRight(g.stderrTail, "\n"), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	for _, line := range lines {
		fmt.Printf("      %s\n", line)
	}
}

var _ = wfErrRunExit2
var _ = wfErrRunExit3
var _ = wfErrRunExit96
