package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (r *Router) registerFactory() {
	r.mux.HandleFunc("GET /api/json/factory/checks", r.handleFactoryChecks)
	r.mux.HandleFunc("GET /api/json/factory/progress", r.handleFactoryProgress)
	r.mux.HandleFunc("GET /api/json/factory/components", r.handleFactoryComponents)
	r.registerFactoryPipeline()
}

type factoryServiceStatus struct {
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	URL       string `json:"url,omitempty"`
	Status    string `json:"status"`
	LatencyMs int64  `json:"latencyMs"`
	Detail    string `json:"detail,omitempty"`
}

var factoryChecksCoalescers sync.Map

func (r *Router) factoryChecksCoalescer() *factoryChecksCoalescer {
	v, _ := factoryChecksCoalescers.LoadOrStore(r, &factoryChecksCoalescer{})
	return v.(*factoryChecksCoalescer)
}

func (r *Router) handleFactoryChecks(w http.ResponseWriter, req *http.Request) {
	result := r.factoryChecksCoalescer().do(r.computeFactoryChecks)
	writeJSON(w, http.StatusOK, result)
}

func (r *Router) factoryServiceProbes() []factoryProbeRow {
	return []factoryProbeRow{
		{"traffic", r.factorySvcTraffic}, {"mission-control", r.factorySvcMissionControl},
		{"vitals", r.factorySvcVitals}, {"workspace", r.factorySvcWorkspace},
		{"terminal", r.factorySvcTerminal}, {"preflight", r.factorySvcPreflight},
	}
}

var factoryMachineInventory = (*Router).factoryComputeMachineInventory

func factoryInventoryPanicRows() []factoryServiceStatus {
	ids := []string{"daemon", "plugins", "hookw", "autostart", "factory", "messageboard"}
	rows := make([]factoryServiceStatus, len(ids))
	for i, id := range ids {
		rows[i] = factoryServiceStatus{ID: id, Status: factoryCheckUnavailable, Detail: "panic"}
	}
	return rows
}

func (r *Router) computeFactoryChecks() map[string]any {
	probes := r.factoryServiceProbes()
	results := make([]factoryServiceStatus, len(probes))
	var (
		hosts    []factoryHostJSON
		versions []factoryVersionJSON
		parity   []factoryParityJSON
		extra    []factoryServiceStatus
	)

	var wg sync.WaitGroup
	wg.Add(len(probes) + 1)
	for i, probe := range probes {
		i, probe := i, probe
		go func() {
			defer wg.Done()
			results[i] = factoryGuardRow(probe)
		}()
	}
	go func() {
		defer wg.Done()
		defer func() {
			if rec := recover(); rec != nil {
				hosts, versions, parity, extra = nil, nil, nil, factoryInventoryPanicRows()
			}
		}()
		hosts, versions, parity, extra = factoryMachineInventory(r)
	}()
	wg.Wait()

	results = append(results, extra...)
	return map[string]any{
		"ok":        true,
		"fetchedAt": time.Now().UnixMilli(),
		"services":  results,
		"sessions":  r.factoryComputeSessionStatuses(),
		"hosts":     hosts,
		"versions":  versions,
		"parity":    parity,
	}
}

type factorySessionStatus struct {
	ID           string `json:"id"`
	Agent        string `json:"agent,omitempty"`
	Cwd          string `json:"cwd,omitempty"`
	Title        string `json:"title,omitempty"`
	State        string `json:"state"`
	AgentResumed *bool  `json:"agentResumed,omitempty"`
	QuotaKind    string `json:"quotaKind,omitempty"`
}

func (r *Router) factoryComputeSessionStatuses() []factorySessionStatus {
	all := r.listTerminalSessionsJSON()
	out := make([]factorySessionStatus, 0, len(all))
	for _, s := range all {
		state := "live"
		switch {
		case s.Recovering:
			state = "recovering"
		case s.Dormant:
			state = "dormant"
		case s.AgentResumed != nil:
			state = "recovered"
		}
		out = append(out, factorySessionStatus{
			ID:           s.ID,
			Agent:        s.Agent,
			Cwd:          s.Cwd,
			Title:        s.Title,
			State:        state,
			AgentResumed: s.AgentResumed,
			QuotaKind:    s.QuotaKind,
		})
	}
	return out
}

const factoryLayoutMaxBytes = 4 * 1024 * 1024

const (
	factoryMaxNodes = 500
	factoryMaxEdges = 2000
)

const factoryLayoutFileName = "factory.json"

func factoryLayoutRoot() (string, error) {
	return miscResolveWorkspaceRoot("")
}

func factoryLayoutPath() (string, error) {
	root, err := factoryLayoutRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ".sigmashake", factoryLayoutFileName), nil
}

var factoryNodeKinds = map[string]bool{
	"project": true, "check": true, "terminal": true, "note": true,
	"image": true, "stage": true, "host": true, "version": true, "parity": true,
	"mission": true, "living-graph": true,
}

var factoryTopLevelKeys = map[string]bool{
	"version": true, "updatedAt": true, "nodes": true, "edges": true,
	"background": true, "palette": true, "backgroundOpacity": true,
}

var factoryStyleKeys = map[string]bool{
	"fill": true, "stroke": true, "text": true, "opacity": true,
	"strokeWidth": true, "radius": true,
}

var factoryImageKeys = map[string]bool{"src": true, "animated": true}

var factoryStageKeys = map[string]bool{
	"stageKey": true, "status": true, "detail": true, "evidence": true, "guidance": true,
}

var factoryPipelineStageKeys = map[string]bool{
	"prompt": true, "skills-agents": true, "code": true,
	"typecheck": true, "lint": true, "compile": true, "coverage": true,
	"power-gate": true, "smoke-tests": true, "framework-parity": true,
	"build": true, "package": true, "package-managers": true,
	"deploy": true, "cdn": true, "app-stores": true, "microsoft-store": true,
	"verify": true, "health-debt": true,
}

var factoryStageStatuses = map[string]bool{
	"detected": true, "healthy": true, "degraded": true, "not-detected": true,
	"fail": true,
}

const (
	factoryMaxShortString = 256
	factoryMaxString      = 4 * 1024
	factoryMaxImageSrc    = 512 * 1024
	factoryMaxPalette     = 32
)

func factoryIsRelativeOrDataURL(v string, allowData bool) bool {
	v = strings.TrimFunc(v, func(r rune) bool { return r <= 0x20 })
	if len(v) >= 5 && strings.EqualFold(v[:5], "data:") {
		return allowData
	}
	if strings.ContainsAny(v, "\t\r\n") {
		v = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(v)
	}
	if strings.HasPrefix(v, "//") {
		return false
	}
	if !factoryURLSchemeRE().MatchString(v) {
		return true
	}
	if !strings.Contains(v, "://") {
		return false
	}
	return factoryIsLoopbackHTTPURL(v)
}

func factoryIsLoopbackHTTPURL(v string) bool {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

var factoryURLSchemeRE = lazyRe(`^[A-Za-z][A-Za-z0-9+.\-]*:`)

func factoryValidateLayout(body []byte) error {
	top, err := factoryDecodeLayout(body)
	if err != nil {
		return err
	}
	nodesRaw, edgesRaw, err := factoryLayoutArrays(top)
	if err != nil {
		return err
	}
	nodeIDs, err := factoryValidateLayoutNodes(nodesRaw)
	if err != nil {
		return err
	}
	if err := factoryValidateLayoutEdges(edgesRaw, nodeIDs); err != nil {
		return err
	}
	return factoryValidateLayoutExtras(top)
}

func factoryDecodeLayout(body []byte) (map[string]any, error) {
	var top map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&top); err != nil {
		return nil, &factoryValidationError{"invalid JSON: " + err.Error()}
	}

	for k := range top {
		if !factoryTopLevelKeys[k] {
			return nil, &factoryValidationError{"unknown layout key: " + k}
		}
	}
	return top, nil
}

func factoryLayoutArrays(top map[string]any) ([]any, []any, error) {
	version, ok := top["version"].(json.Number)
	if !ok || version.String() != "1" {
		return nil, nil, &factoryValidationError{"layout.version must be 1"}
	}

	nodesRaw, ok := top["nodes"].([]any)
	if !ok {
		return nil, nil, &factoryValidationError{"layout.nodes must be an array"}
	}
	if len(nodesRaw) > factoryMaxNodes {
		return nil, nil, &factoryValidationError{fmt.Sprintf("too many nodes (max %d)", factoryMaxNodes)}
	}

	edgesRaw, ok := top["edges"].([]any)
	if !ok {
		return nil, nil, &factoryValidationError{"layout.edges must be an array"}
	}
	if len(edgesRaw) > factoryMaxEdges {
		return nil, nil, &factoryValidationError{fmt.Sprintf("too many edges (max %d)", factoryMaxEdges)}
	}
	return nodesRaw, edgesRaw, nil
}

func factoryValidateLayoutNodes(nodesRaw []any) (map[string]bool, error) {
	nodeIDs := make(map[string]bool, len(nodesRaw))
	for i, raw := range nodesRaw {
		node, ok := raw.(map[string]any)
		if !ok {
			return nil, &factoryValidationError{fmt.Sprintf("nodes[%d] must be an object", i)}
		}
		if err := factoryValidateNode(node, i); err != nil {
			return nil, err
		}
		id, _ := node["id"].(string)
		if nodeIDs[id] {
			return nil, &factoryValidationError{"duplicate node id: " + id}
		}
		nodeIDs[id] = true
	}
	return nodeIDs, nil
}

func factoryValidateLayoutEdges(edgesRaw []any, nodeIDs map[string]bool) error {
	for i, raw := range edgesRaw {
		edge, ok := raw.(map[string]any)
		if !ok {
			return &factoryValidationError{fmt.Sprintf("edges[%d] must be an object", i)}
		}
		if err := factoryValidateFinite(edge); err != nil {
			return err
		}
		from, _ := edge["from"].(string)
		to, _ := edge["to"].(string)
		if from == "" || !nodeIDs[from] {
			return &factoryValidationError{fmt.Sprintf("edges[%d].from must reference an existing node id", i)}
		}
		if to == "" || !nodeIDs[to] {
			return &factoryValidationError{fmt.Sprintf("edges[%d].to must reference an existing node id", i)}
		}
	}
	return nil
}

func factoryValidateLayoutExtras(top map[string]any) error {
	if bg, present := top["backgroundOpacity"]; present && !factoryNumberInRange(bg, 100) {
		return &factoryValidationError{"layout.backgroundOpacity must be a number in [0, 100]"}
	}

	if pal, present := top["palette"]; present {
		arr, ok := pal.([]any)
		if !ok || len(arr) > factoryMaxPalette {
			return &factoryValidationError{fmt.Sprintf("layout.palette must be an array of at most %d hex colors", factoryMaxPalette)}
		}
	}

	return nil
}

func factoryNumberInRange(v any, hi float64) bool {
	f, ok := factoryNumber(v)
	return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= hi
}

func factoryValidateNode(node map[string]any, index int) error {
	kind, _ := node["kind"].(string)
	if !factoryNodeKinds[kind] {
		return factoryNodeKindError(index)
	}

	if err := factoryValidateFinite(node); err != nil {
		return err
	}
	if err := factoryValidateNodeSize(node, index); err != nil {
		return err
	}

	if err := factoryValidateNodeFields(node); err != nil {
		return err
	}

	if err := factoryValidateNodeLook(node, index); err != nil {
		return err
	}
	if err := factoryValidateKindScoped(node, kind, index); err != nil {
		return err
	}

	if factoryNodeStringBudget(node) > factoryMaxString {
		return &factoryValidationError{fmt.Sprintf("nodes[%d] exceeds the 4 KiB text budget", index)}
	}

	return nil
}

func factoryNodeKindError(index int) error {
	names := make([]string, 0, len(factoryNodeKinds))
	for k := range factoryNodeKinds {
		names = append(names, k)
	}
	return &factoryValidationError{fmt.Sprintf("nodes[%d].kind must be one of: %s", index, strings.Join(names, ", "))}
}

func factoryValidateNodeSize(node map[string]any, index int) error {
	if w, ok := factoryNumber(node["w"]); ok && w <= 0 {
		return &factoryValidationError{fmt.Sprintf("nodes[%d] width/height must be positive", index)}
	}
	if h, ok := factoryNumber(node["h"]); ok && h <= 0 {
		return &factoryValidationError{fmt.Sprintf("nodes[%d] width/height must be positive", index)}
	}
	return nil
}

func factoryValidateNodeLook(node map[string]any, index int) error {
	if style, present := node["style"]; present {
		if err := factoryValidateStyle(style, index); err != nil {
			return err
		}
	}
	if image, present := node["image"]; present {
		if err := factoryValidateImage(image, index); err != nil {
			return err
		}
	}
	return nil
}

type factoryKindScopedValidator struct {
	key      string
	kind     string
	validate func(raw any, index int) error
}

var factoryKindScoped = []factoryKindScopedValidator{
	{"session", "terminal", factoryValidateSession},
	{"stage", "stage", factoryValidateStage},
	{"host", "host", factoryValidateHost},
	{"version", "version", factoryValidateVersion},
	{"parity", "parity", factoryValidateParity},
	{"mission", "mission", factoryValidateMission},
}

func factoryValidateKindScoped(node map[string]any, kind string, index int) error {
	for _, sc := range factoryKindScoped {
		sub, present := node[sc.key]
		if !present {
			continue
		}
		if kind != sc.kind {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].%s is only valid on kind:'%s'", index, sc.key, sc.kind)}
		}
		if err := sc.validate(sub, index); err != nil {
			return err
		}
	}
	if _, present := node["mission"]; !present && kind == "mission" {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].mission is required on kind:'mission'", index)}
	}
	return nil
}

func factoryNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	}
	return 0, false
}

func factoryValidateStyle(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].style must be an object", index)}
	}
	if err := factoryCheckUnknownKeys(m, factoryStyleKeys, index, "style"); err != nil {
		return err
	}
	for _, rg := range factoryStyleRanges {
		if v, present := m[rg.key]; present && !factoryNumberInRange(v, rg.hi) {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].style.%s must be a number in [0, %s]", index, rg.key, rg.text)}
		}
	}
	return factoryCheckShortStrings(m, []string{"fill", "stroke", "text"}, index, "style")
}

var factoryStyleRanges = []struct {
	key  string
	hi   float64
	text string
}{
	{"opacity", 1, "1"},
	{"strokeWidth", 20, "20"},
	{"radius", 64, "64"},
}

func factoryCheckUnknownKeys(m map[string]any, allowed map[string]bool, index int, obj string) error {
	for k := range m {
		if !allowed[k] {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].unknown %s key: %s", index, obj, k)}
		}
	}
	return nil
}

func factoryCheckShortStrings(m map[string]any, keys []string, index int, obj string) error {
	for _, key := range keys {
		if v, present := m[key]; present {
			s, ok := v.(string)
			if !ok || len(s) > factoryMaxShortString {
				return &factoryValidationError{fmt.Sprintf("nodes[%d].%s.%s must be a short string", index, obj, key)}
			}
		}
	}
	return nil
}

func factoryValidateImage(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].image must be an object", index)}
	}
	for k := range m {
		if !factoryImageKeys[k] {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].unknown image key: %s", index, k)}
		}
	}
	src, ok := m["src"].(string)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].image.src must be a string", index)}
	}
	if len(src) > factoryMaxImageSrc {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].image.src exceeds the 512 KiB budget", index)}
	}
	if !factoryIsRelativeOrDataURL(src, true) {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].image.src must be same-origin or a data: URL", index)}
	}
	if v, present := m["animated"]; present {
		if _, ok := v.(bool); !ok {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].image.animated must be a boolean", index)}
		}
	}
	return nil
}

func factoryValidateSession(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].session must be an object", index)}
	}
	allowed := map[string]bool{"id": true, "agent": true, "cwd": true, "resume": true}
	if err := factoryCheckUnknownKeys(m, allowed, index, "session"); err != nil {
		return err
	}
	if id, ok := m["id"].(string); !ok || len(id) > factoryMaxShortString {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].session.id must be a short string", index)}
	}
	if err := factoryCheckShortStrings(m, []string{"agent", "cwd"}, index, "session"); err != nil {
		return err
	}
	if v, present := m["resume"]; present {
		s, ok := v.(string)
		if !ok || (s != "last" && s != "none") {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].session.resume must be one of: last, none", index)}
		}
	}
	return nil
}

func factoryValidateStage(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].stage must be an object", index)}
	}
	if err := factoryCheckUnknownKeys(m, factoryStageKeys, index, "stage"); err != nil {
		return err
	}
	stageKey, _ := m["stageKey"].(string)
	if !factoryPipelineStageKeys[stageKey] {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].stage.stageKey must be one of the pipeline stage keys", index)}
	}
	status, _ := m["status"].(string)
	if !factoryStageStatuses[status] {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].stage.status must be one of: detected, healthy, degraded, not-detected, fail", index)}
	}
	return factoryCheckShortStrings(m, []string{"detail", "guidance", "evidence"}, index, "stage")
}

func factoryNodeStringBudget(node map[string]any) int {
	total := factorySumStringLens(node, []string{"title", "text"})
	for _, sub := range factoryBudgetSubObjects {
		if m, ok := node[sub.name].(map[string]any); ok {
			total += factorySumStringLens(m, sub.keys)
		}
	}
	return total
}

var factoryBudgetSubObjects = []struct {
	name string
	keys []string
}{
	{"style", []string{"text", "fill", "stroke"}},
	{"session", []string{"id", "agent", "cwd"}},
	{"stage", []string{"detail", "evidence", "guidance"}},
	{"host", []string{"hostname", "detail", "lastSeen"}},
	{"version", []string{"path", "version", "lastSeen", "detail"}},
	{"parity", []string{"detail", "partial"}},
}

func factorySumStringLens(m map[string]any, keys []string) int {
	total := 0
	for _, key := range keys {
		if s, ok := m[key].(string); ok {
			total += len(s)
		}
	}
	return total
}

var factoryNodeObjectKeys = map[string]bool{
	"style": true, "image": true, "session": true, "stage": true,
	"host": true, "version": true, "parity": true, "mission": true,
}

func factoryValidateNodeFields(node map[string]any) error {
	if err := factoryValidateFinite(node); err != nil {
		return err
	}
	const maxStringBytes = 4 * 1024
	for k, v := range node {
		if factoryNodeObjectKeys[k] {
			continue
		}
		if s, ok := v.(string); ok && len(s) > maxStringBytes {
			return &factoryValidationError{"node field " + k + " exceeds 4 KiB"}
		}
	}
	return nil
}

func factoryValidateFinite(m map[string]any) error {
	for k, v := range m {
		switch n := v.(type) {
		case json.Number:
			f, err := n.Float64()
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return &factoryValidationError{"field " + k + " must be a finite number"}
			}
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return &factoryValidationError{"field " + k + " must be a finite number"}
			}
		}
	}
	return nil
}

type factoryValidationError struct{ msg string }

func (e *factoryValidationError) Error() string { return e.msg }
