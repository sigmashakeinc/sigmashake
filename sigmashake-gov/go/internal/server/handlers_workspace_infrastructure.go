package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func (r *Router) registerWorkspaceInfrastructure() {
	r.mux.HandleFunc("GET /api/json/workspace/infrastructure", r.handleJSONWorkspaceInfrastructure)
}

func wsinfraStripJsonc(src string) string {
	s := &wsinfraJsoncStripper{src: src, pendingComma: -1}
	s.out.Grow(len(src))
	for s.i < len(src) {
		s.next()
	}
	return s.out.String()
}

type wsinfraJsoncStripper struct {
	src          string
	i            int
	out          strings.Builder
	pendingComma int
}

func (s *wsinfraJsoncStripper) next() {
	ch := s.src[s.i]
	switch ch {
	case '/':
		if s.skipComment() {
			return
		}
		s.writeOther(ch)
	case '"':
		s.copyString()
	case ',':
		s.pendingComma = s.out.Len()
		s.out.WriteByte(ch)
		s.i++
	case '}', ']':
		s.closeBracket(ch)
	case ' ', '\t', '\n', '\r':
		s.out.WriteByte(ch)
		s.i++
	default:
		s.writeOther(ch)
	}
}

func (s *wsinfraJsoncStripper) writeOther(ch byte) {
	s.pendingComma = -1
	s.out.WriteByte(ch)
	s.i++
}

func (s *wsinfraJsoncStripper) skipComment() bool {
	var next byte
	if s.i+1 < len(s.src) {
		next = s.src[s.i+1]
	}
	n := len(s.src)
	if next == '/' {
		s.i += 2
		for s.i < n && s.src[s.i] != '\n' {
			s.i++
		}
		return true
	}
	if next == '*' {
		s.i += 2
		for s.i < n {
			if s.src[s.i] == '*' && s.i+1 < n && s.src[s.i+1] == '/' {
				s.i += 2
				break
			}
			s.i++
		}
		return true
	}
	return false
}

func (s *wsinfraJsoncStripper) copyString() {
	n := len(s.src)
	s.out.WriteByte('"')
	s.i++
	for s.i < n {
		c := s.src[s.i]
		s.out.WriteByte(c)
		s.i++
		if c == '\\' {
			if s.i < n {
				s.out.WriteByte(s.src[s.i])
				s.i++
			}
			continue
		}
		if c == '"' {
			break
		}
	}
	s.pendingComma = -1
}

func (s *wsinfraJsoncStripper) closeBracket(ch byte) {
	if s.pendingComma >= 0 && wsinfraAllJSONSpace(s.out.String()[s.pendingComma+1:]) {
		cur := s.out.String()
		s.out.Reset()
		s.out.WriteString(cur[:s.pendingComma])
		s.out.WriteString(cur[s.pendingComma+1:])
	}
	s.pendingComma = -1
	s.out.WriteByte(ch)
	s.i++
}

func wsinfraAllJSONSpace(tail string) bool {
	for _, r := range tail {
		if r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

type wsinfraNodeKind = string

type wsinfraNode struct {
	ID    string            `json:"id"`
	Kind  wsinfraNodeKind   `json:"kind"`
	Label string            `json:"label"`
	Hint  string            `json:"hint,omitempty"`
	Meta  map[string]string `json:"meta,omitempty"`
	Slug  string            `json:"slug,omitempty"`
}

type wsinfraEdgeKind = string

type wsinfraEdge struct {
	From  string          `json:"from"`
	To    string          `json:"to"`
	Kind  wsinfraEdgeKind `json:"kind"`
	Label string          `json:"label,omitempty"`
}

type wsinfraGraph struct {
	Nodes       []wsinfraNode `json:"nodes"`
	Edges       []wsinfraEdge `json:"edges"`
	GeneratedAt int64         `json:"generatedAt"`
	Root        string        `json:"root"`
}

type wsinfraRoute struct {
	Pattern  string
	ZoneName string
}

type wsinfraD1 struct {
	Binding      string
	DatabaseName string
	DatabaseID   string
}

type wsinfraKV struct {
	Binding string
	ID      string
}

type wsinfraR2 struct {
	Binding    string
	BucketName string
}

type wsinfraService struct {
	Binding    string
	Service    string
	Entrypoint string
}

type wsinfraQueueProducer struct {
	Binding string
	Queue   string
}

type wsinfraQueueConsumer struct {
	Queue string
}

type wsinfraTailConsumer struct {
	Service string
}

type wsinfraSecret struct {
	Binding    string
	SecretName string
	StoreID    string
}

type wsinfraDispatch struct {
	Binding   string
	Namespace string
}

type wsinfraAnalytics struct {
	Binding string
	Dataset string
}

type wsinfraDurableObject struct {
	Name      string
	ClassName string
}

type wsinfraAssets struct {
	Directory string
	Binding   string
}

type wsinfraParsed struct {
	FilePath           string
	Slug               string
	Name               string
	Main               string
	Routes             []wsinfraRoute
	D1                 []wsinfraD1
	KV                 []wsinfraKV
	R2                 []wsinfraR2
	Services           []wsinfraService
	QueueProducers     []wsinfraQueueProducer
	QueueConsumers     []wsinfraQueueConsumer
	TailConsumers      []wsinfraTailConsumer
	Secrets            []wsinfraSecret
	DispatchNamespaces []wsinfraDispatch
	Analytics          []wsinfraAnalytics
	DurableObjects     []wsinfraDurableObject
	Crons              []string
	Assets             *wsinfraAssets
}

func wsinfraUnquote(v string) string {
	t := strings.TrimSpace(v)
	if len(t) >= 2 {
		if (t[0] == '"' && t[len(t)-1] == '"') ||
			(t[0] == '\'' && t[len(t)-1] == '\'') {
			return t[1 : len(t)-1]
		}
	}
	return t
}

func wsinfraSlugFromPath(filePath string) string {
	cleaned := strings.ReplaceAll(filePath, "\\", "/")
	parts := strings.FieldsFunc(cleaned, func(r rune) bool { return r == '/' })
	if len(parts) >= 2 {
		return parts[len(parts)-2]
	}
	return ""
}

func wsinfraStripTomlComments(toml string) string {
	lines := strings.Split(toml, "\n")
	for idx, line := range lines {
		inStr := false
		prev := byte(0)
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if ch == '"' && prev != '\\' {
				inStr = !inStr
			}
			if ch == '#' && !inStr {
				lines[idx] = line[:i]
				break
			}
			prev = ch
		}
	}
	return strings.Join(lines, "\n")
}

func wsinfraParseStringArray(raw string) []string {
	inner := raw
	if idx := strings.Index(inner, "["); idx >= 0 {
		inner = inner[idx+1:]
	}
	if idx := strings.LastIndex(inner, "]"); idx >= 0 {
		inner = inner[:idx]
	}
	re := regexp.MustCompile(`"([^"]*)"`)
	matches := re.FindAllStringSubmatch(inner, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

func wsinfraBlankParsed(filePath string) wsinfraParsed {
	return wsinfraParsed{
		FilePath:           filePath,
		Slug:               wsinfraSlugFromPath(filePath),
		Routes:             []wsinfraRoute{},
		D1:                 []wsinfraD1{},
		KV:                 []wsinfraKV{},
		R2:                 []wsinfraR2{},
		Services:           []wsinfraService{},
		QueueProducers:     []wsinfraQueueProducer{},
		QueueConsumers:     []wsinfraQueueConsumer{},
		TailConsumers:      []wsinfraTailConsumer{},
		Secrets:            []wsinfraSecret{},
		DispatchNamespaces: []wsinfraDispatch{},
		Analytics:          []wsinfraAnalytics{},
		DurableObjects:     []wsinfraDurableObject{},
		Crons:              []string{},
	}
}

var wsinfraDoRegex = lazyRe(`(?s)\[durable_objects\].*?bindings\s*=\s*\[(.*?)\]`)

var wsinfraDoItemRegex = lazyRe(`\{([^}]+)\}`)

var wsinfraDoFieldRegex = lazyRe(`^([a-z_]+)\s*=\s*"([^"]*)"`)

var wsinfraSecRe = lazyRe(`^\[(\[?)([a-z0-9_.]+)\]?\]$`)

var wsinfraKVRe = lazyRe(`^([a-z_][a-z0-9_]*)\s*=\s*(.+)$`)

func wsinfraFlushRow(result *wsinfraParsed, section string, row map[string]string) {
	if add, ok := wsinfraRowAdders[section]; ok {
		add(result, func(key string) string { return row[key] })
	}
}

type wsinfraGetter func(key string) string

var wsinfraRowAdders = map[string]func(*wsinfraParsed, wsinfraGetter){
	"routes":                    wsinfraAddRoute,
	"d1_databases":              wsinfraAddD1,
	"kv_namespaces":             wsinfraAddKV,
	"r2_buckets":                wsinfraAddR2,
	"services":                  wsinfraAddService,
	"queues.producers":          wsinfraAddQueueProducer,
	"queues.consumers":          wsinfraAddQueueConsumer,
	"tail_consumers":            wsinfraAddTailConsumer,
	"secrets_store_secrets":     wsinfraAddSecret,
	"dispatch_namespaces":       wsinfraAddDispatch,
	"analytics_engine_datasets": wsinfraAddAnalytics,
}

func wsinfraAddRoute(result *wsinfraParsed, get wsinfraGetter) {
	if p := get("pattern"); p != "" {
		result.Routes = append(result.Routes, wsinfraRoute{Pattern: p, ZoneName: get("zone_name")})
	}
}

func wsinfraAddD1(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.D1 = append(result.D1, wsinfraD1{Binding: b, DatabaseName: get("database_name"), DatabaseID: get("database_id")})
	}
}

func wsinfraAddKV(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.KV = append(result.KV, wsinfraKV{Binding: b, ID: get("id")})
	}
}

func wsinfraAddR2(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.R2 = append(result.R2, wsinfraR2{Binding: b, BucketName: get("bucket_name")})
	}
}

func wsinfraAddService(result *wsinfraParsed, get wsinfraGetter) {
	b, svc := get("binding"), get("service")
	if b != "" && svc != "" {
		result.Services = append(result.Services, wsinfraService{Binding: b, Service: svc, Entrypoint: get("entrypoint")})
	}
}

func wsinfraAddQueueProducer(result *wsinfraParsed, get wsinfraGetter) {
	b, q := get("binding"), get("queue")
	if b != "" && q != "" {
		result.QueueProducers = append(result.QueueProducers, wsinfraQueueProducer{Binding: b, Queue: q})
	}
}

func wsinfraAddQueueConsumer(result *wsinfraParsed, get wsinfraGetter) {
	if q := get("queue"); q != "" {
		result.QueueConsumers = append(result.QueueConsumers, wsinfraQueueConsumer{Queue: q})
	}
}

func wsinfraAddTailConsumer(result *wsinfraParsed, get wsinfraGetter) {
	if s := get("service"); s != "" {
		result.TailConsumers = append(result.TailConsumers, wsinfraTailConsumer{Service: s})
	}
}

func wsinfraAddSecret(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.Secrets = append(result.Secrets, wsinfraSecret{Binding: b, SecretName: get("secret_name"), StoreID: get("store_id")})
	}
}

func wsinfraAddDispatch(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.DispatchNamespaces = append(result.DispatchNamespaces, wsinfraDispatch{Binding: b, Namespace: get("namespace")})
	}
}

func wsinfraAddAnalytics(result *wsinfraParsed, get wsinfraGetter) {
	if b := get("binding"); b != "" {
		result.Analytics = append(result.Analytics, wsinfraAnalytics{Binding: b, Dataset: get("dataset")})
	}
}

func wsinfraAddDurable(result *wsinfraParsed, get wsinfraGetter) {
	if name := get("name"); name != "" {
		result.DurableObjects = append(result.DurableObjects, wsinfraDurableObject{Name: name, ClassName: get("class_name")})
	}
}

func wsinfraParseToml(toml, filePath string) wsinfraParsed {
	result := wsinfraBlankParsed(filePath)
	cleaned := wsinfraStripTomlComments(toml)

	wsinfraTomlDurableObjects(cleaned, &result)

	sc := &wsinfraTomlScan{result: &result, header: "root"}

	for _, rawLine := range strings.Split(cleaned, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		if m := wsinfraSecRe().FindStringSubmatch(line); m != nil {
			sc.section(m[1] == "[", m[2])
			continue
		}

		m := wsinfraKVRe().FindStringSubmatch(line)
		if m == nil {
			continue
		}
		sc.keyValue(m[1], strings.TrimSpace(m[2]))
	}
	sc.commit()
	return result
}

func wsinfraTomlDurableObjects(cleaned string, result *wsinfraParsed) {
	m := wsinfraDoRegex().FindStringSubmatch(cleaned)
	if m == nil {
		return
	}
	inner := m[1]
	for _, item := range wsinfraDoItemRegex().FindAllStringSubmatch(inner, -1) {
		fields := strings.Split(item[1], ",")
		obj := map[string]string{}
		for _, f := range fields {
			kv := strings.TrimSpace(f)
			if match := wsinfraDoFieldRegex().FindStringSubmatch(kv); match != nil {
				obj[match[1]] = match[2]
			}
		}
		wsinfraAddDurable(result, func(key string) string { return obj[key] })
	}
}

type wsinfraTomlScan struct {
	result       *wsinfraParsed
	header       string
	arraySection string
	row          map[string]string
}

func (sc *wsinfraTomlScan) commit() {
	if sc.arraySection != "" && sc.row != nil {
		wsinfraFlushRow(sc.result, sc.arraySection, sc.row)
	}
	sc.row = nil
}

func (sc *wsinfraTomlScan) section(isArray bool, name string) {
	sc.commit()
	if isArray {
		sc.arraySection = name
		sc.row = map[string]string{}
		sc.header = "ignore"
		return
	}
	sc.arraySection = ""
	switch name {
	case "triggers":
		sc.header = "triggers"
	case "assets":
		sc.header = "assets"
	default:
		sc.header = "ignore"
	}
}

func (sc *wsinfraTomlScan) keyValue(key, val string) {
	if sc.arraySection != "" && sc.row != nil {
		sc.row[key] = wsinfraUnquote(val)
		return
	}

	switch sc.header {
	case "root":
		switch key {
		case "name":
			sc.result.Name = wsinfraUnquote(val)
		case "main":
			sc.result.Main = wsinfraUnquote(val)
		}
	case "triggers":
		if key == "crons" && strings.HasPrefix(val, "[") {
			sc.result.Crons = wsinfraParseStringArray(val)
		}
	case "assets":
		sc.assetKey(key, val)
	}
}

func (sc *wsinfraTomlScan) assetKey(key, val string) {
	if sc.result.Assets == nil {
		sc.result.Assets = &wsinfraAssets{}
	}
	switch key {
	case "directory":
		sc.result.Assets.Directory = wsinfraUnquote(val)
	case "binding":
		sc.result.Assets.Binding = wsinfraUnquote(val)
	}
}

func wsinfraJsonStr(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func wsinfraJsonRecordArray(v interface{}) []map[string]interface{} {
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	var out []map[string]interface{}
	for _, x := range arr {
		if m, ok := x.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	return out
}

func wsinfraParseJsonc(text, filePath string) wsinfraParsed {
	result := wsinfraBlankParsed(filePath)
	stripped := wsinfraStripJsonc(text)
	var raw interface{}
	if err := json.Unmarshal([]byte(stripped), &raw); err != nil {
		return result
	}
	obj, ok := raw.(map[string]interface{})
	if !ok {
		return result
	}

	result.Name = wsinfraJsonStr(obj["name"])
	if main := wsinfraJsonStr(obj["main"]); main != "" {
		result.Main = main
	}

	wsinfraJsonRoutes(&result, obj["routes"])
	if single := wsinfraJsonStr(obj["route"]); single != "" {
		result.Routes = append(result.Routes, wsinfraRoute{Pattern: single})
	}

	wsinfraAddRecords(&result, obj["d1_databases"], wsinfraAddD1)
	wsinfraAddRecords(&result, obj["kv_namespaces"], wsinfraAddKV)
	wsinfraAddRecords(&result, obj["r2_buckets"], wsinfraAddR2)
	wsinfraAddRecords(&result, obj["services"], wsinfraAddService)
	wsinfraJsonQueues(&result, obj["queues"])
	wsinfraAddRecords(&result, obj["tail_consumers"], wsinfraAddTailConsumer)
	wsinfraAddRecords(&result, obj["secrets_store_secrets"], wsinfraAddSecret)
	wsinfraAddRecords(&result, obj["dispatch_namespaces"], wsinfraAddDispatch)
	wsinfraAddRecords(&result, obj["analytics_engine_datasets"], wsinfraAddAnalytics)
	wsinfraJsonDurable(&result, obj["durable_objects"])
	wsinfraJsonCrons(&result, obj["triggers"])
	wsinfraJsonAssets(&result, obj["assets"])

	return result
}

func wsinfraMapGetter(m map[string]interface{}) wsinfraGetter {
	return func(key string) string { return wsinfraJsonStr(m[key]) }
}

func wsinfraAddRecords(result *wsinfraParsed, v interface{}, add func(*wsinfraParsed, wsinfraGetter)) {
	for _, rec := range wsinfraJsonRecordArray(v) {
		add(result, wsinfraMapGetter(rec))
	}
}

func wsinfraJsonRoutes(result *wsinfraParsed, v interface{}) {
	rv, ok := v.([]interface{})
	if !ok {
		return
	}
	for _, r := range rv {
		switch rr := r.(type) {
		case string:
			if rr != "" {
				result.Routes = append(result.Routes, wsinfraRoute{Pattern: rr})
			}
		case map[string]interface{}:
			wsinfraAddRoute(result, wsinfraMapGetter(rr))
		}
	}
}

func wsinfraJsonQueues(result *wsinfraParsed, v interface{}) {
	q, ok := v.(map[string]interface{})
	if !ok {
		return
	}
	wsinfraAddRecords(result, q["producers"], wsinfraAddQueueProducer)
	wsinfraAddRecords(result, q["consumers"], wsinfraAddQueueConsumer)
}

func wsinfraJsonDurable(result *wsinfraParsed, v interface{}) {
	doObj, ok := v.(map[string]interface{})
	if !ok {
		return
	}
	wsinfraAddRecords(result, doObj["bindings"], wsinfraAddDurable)
}

func wsinfraJsonCrons(result *wsinfraParsed, v interface{}) {
	trig, ok := v.(map[string]interface{})
	if !ok {
		return
	}
	arr, ok := trig["crons"].([]interface{})
	if !ok {
		return
	}
	for _, c := range arr {
		if s, ok := c.(string); ok {
			result.Crons = append(result.Crons, s)
		}
	}
}

func wsinfraJsonAssets(result *wsinfraParsed, v interface{}) {
	a, ok := v.(map[string]interface{})
	if !ok {
		return
	}
	result.Assets = &wsinfraAssets{
		Directory: wsinfraJsonStr(a["directory"]),
		Binding:   wsinfraJsonStr(a["binding"]),
	}
}

var wsinfraWranglerFilenames = []string{"wrangler.toml", "wrangler.jsonc", "wrangler.json"}

func wsinfraParseWranglerConfig(content, filePath string) wsinfraParsed {
	lower := strings.ToLower(filePath)
	if strings.HasSuffix(lower, ".json") || strings.HasSuffix(lower, ".jsonc") {
		return wsinfraParseJsonc(content, filePath)
	}
	return wsinfraParseToml(content, filePath)
}

const (
	wsinfraEngWorker    = "Cloud service that runs your code on Cloudflare’s edge network"
	wsinfraEngDomain    = "The public web address users type into a browser"
	wsinfraEngD1        = "SQL database where structured rows are stored"
	wsinfraEngKV        = "Fast key-value lookup store (small JSON-shaped data)"
	wsinfraEngR2        = "File storage — like an S3 bucket for blobs, images, archives"
	wsinfraEngQueue     = "Background job queue for async work"
	wsinfraEngDO        = "Live coordination object — holds in-memory state and WebSockets per key"
	wsinfraEngService   = "Direct call into another internal Cloudflare Worker"
	wsinfraEngSecret    = "Encrypted secret pulled from the shared Secrets Store"
	wsinfraEngDispatch  = "Workers-for-Platforms namespace that hosts dynamically-deployed tenant workers"
	wsinfraEngAnalytics = "Append-only metrics datastore for telemetry events"
	wsinfraEngCron      = "Scheduled trigger that fires this worker on a CRON expression"
	wsinfraEngAssets    = "Static files (HTML, CSS, JS, images) shipped with the worker"
)

func wsinfraHostFromPattern(pattern string) string {
	idx := strings.Index(pattern, "/")
	if idx < 0 {
		return pattern
	}
	return pattern[:idx]
}

var wsinfraDailyRe = lazyRe(`^\d+ \d+ \* \* \*$`)

func wsinfraCronHint(expr string) string {
	switch expr {
	case "*/5 * * * *":
		return "Every 5 minutes"
	case "*/10 * * * *":
		return "Every 10 minutes"
	case "*/15 * * * *":
		return "Every 15 minutes"
	case "*/30 * * * *":
		return "Every half hour"
	case "0 * * * *":
		return "Hourly, on the hour"
	case "0 0 * * *":
		return "Daily at midnight UTC"
	case "0 14 1 * *":
		return "Monthly on the 1st at 14:00 UTC"
	}
	if wsinfraDailyRe().MatchString(expr) {
		parts := strings.SplitN(expr, " ", 3)
		if len(parts) >= 2 {
			return "Daily at " + parts[1] + ":" + parts[0] + " UTC"
		}
	}
	return "Cron: " + expr
}

func wsinfraFriendlyKvLabel(binding, _ string) string {
	return strings.ToLower(binding)
}

var wsinfraSecretSuffixRe = lazyRe(`__(prod|preview|dev|staging)$`)

func wsinfraFriendlySecretLabel(name string) string {
	return wsinfraSecretSuffixRe().ReplaceAllString(name, "")
}

type wsinfraNodeMap struct {
	m     map[string]*wsinfraNode
	order []string
}

func wsinfraNewNodeMap() *wsinfraNodeMap {
	return &wsinfraNodeMap{m: map[string]*wsinfraNode{}}
}

func (nm *wsinfraNodeMap) addNode(node wsinfraNode) {
	existing, ok := nm.m[node.ID]
	if !ok {
		cp := node
		nm.m[node.ID] = &cp
		nm.order = append(nm.order, node.ID)
		return
	}
	if node.Meta != nil {
		if existing.Meta == nil {
			existing.Meta = map[string]string{}
		}
		for k, v := range node.Meta {
			if _, has := existing.Meta[k]; !has {
				existing.Meta[k] = v
			}
		}
	}
	if existing.Hint == "" && node.Hint != "" {
		existing.Hint = node.Hint
	}
}

func (nm *wsinfraNodeMap) nodes() []wsinfraNode {
	out := make([]wsinfraNode, 0, len(nm.order))
	for _, id := range nm.order {
		if n, ok := nm.m[id]; ok {
			out = append(out, *n)
		}
	}
	return out
}

func wsinfraBuildGraph(parsed []wsinfraParsed, projectDescriptions map[string]string, root string) wsinfraGraph {
	nameToSlug := map[string]string{}
	for _, p := range parsed {
		if p.Slug != "" && p.Name != "" {
			nameToSlug[p.Name] = p.Slug
		}
	}
	b := &wsinfraGraphBuilder{nm: wsinfraNewNodeMap(), nameToSlug: nameToSlug}

	for _, p := range parsed {
		if p.Slug == "" {
			continue
		}
		b.addWorkerNode(p, projectDescriptions[p.Slug])
	}

	for _, p := range parsed {
		if p.Slug == "" {
			continue
		}
		b.addResources(p)
	}

	nodeList := b.nm.nodes()
	sort.SliceStable(nodeList, func(i, j int) bool {
		return wsinfraNodeLess(&nodeList[i], &nodeList[j])
	})

	edges := b.edges
	sort.SliceStable(edges, func(i, j int) bool {
		return wsinfraEdgeLess(&edges[i], &edges[j])
	})

	if nodeList == nil {
		nodeList = []wsinfraNode{}
	}
	if edges == nil {
		edges = []wsinfraEdge{}
	}

	return wsinfraGraph{
		Nodes:       nodeList,
		Edges:       edges,
		GeneratedAt: time.Now().UnixMilli(),
		Root:        root,
	}
}

func wsinfraNodeLess(a, b *wsinfraNode) bool {
	if a.Kind == "worker" && b.Kind != "worker" {
		return true
	}
	if b.Kind == "worker" && a.Kind != "worker" {
		return false
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.Label < b.Label
}

func wsinfraEdgeLess(a, b *wsinfraEdge) bool {
	if a.From != b.From {
		return a.From < b.From
	}
	if a.To != b.To {
		return a.To < b.To
	}
	return a.Label < b.Label
}

func wsinfraPrefixedID(prefix, name string) string {
	if name == "" {
		name = "unknown"
	}
	return prefix + name
}

func wsinfraWorkerID(s string) string { return "worker:" + s }

func wsinfraD1ID(name, id string) string {
	key := name
	if key == "" {
		key = id
	}
	return wsinfraPrefixedID("d1:", key)
}

func wsinfraDOID(slug, className string) string {
	if className == "" {
		className = "unknown"
	}
	return "do:" + slug + ":" + className
}

func wsinfraLabelOr(label, fallback string) string {
	if label == "" {
		return fallback
	}
	return label
}

type wsinfraGraphBuilder struct {
	nm         *wsinfraNodeMap
	edges      []wsinfraEdge
	nameToSlug map[string]string
}

func (b *wsinfraGraphBuilder) edge(from, to, kind, label string) {
	b.edges = append(b.edges, wsinfraEdge{From: from, To: to, Kind: kind, Label: label})
}

func (b *wsinfraGraphBuilder) addWorkerNode(p wsinfraParsed, description string) {
	hint := description
	if hint == "" {
		hint = wsinfraEngWorker
	}
	meta := map[string]string{"name": p.Name}
	if p.Main != "" {
		meta["main"] = p.Main
	}
	b.nm.addNode(wsinfraNode{
		ID:    wsinfraWorkerID(p.Slug),
		Kind:  "worker",
		Label: p.Slug,
		Hint:  hint,
		Slug:  p.Slug,
		Meta:  meta,
	})
}

func (b *wsinfraGraphBuilder) addResources(p wsinfraParsed) {
	wid := wsinfraWorkerID(p.Slug)
	b.addRoutes(p, wid)
	b.addD1(p, wid)
	b.addKV(p, wid)
	b.addR2(p, wid)
	b.addServices(p, wid)
	b.addQueues(p, wid)
	b.addDurableObjects(p, wid)
	b.addSecrets(p, wid)
	b.addDispatch(p, wid)
	b.addAnalytics(p, wid)
	b.addAssets(p, wid)
	b.addCrons(p, wid)
	b.addTails(p, wid)
}

func (b *wsinfraGraphBuilder) addRoutes(p wsinfraParsed, wid string) {
	for _, route := range p.Routes {
		host := wsinfraHostFromPattern(route.Pattern)
		id := "domain:" + host
		meta := map[string]string{"pattern": route.Pattern}
		if route.ZoneName != "" {
			meta["zone"] = route.ZoneName
		}
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "domain", Label: host,
			Hint: wsinfraEngDomain, Meta: meta,
		})
		b.edge(wid, id, "route", route.Pattern)
	}
}

func wsinfraMetaOf(pairs ...string) map[string]string {
	meta := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			meta[pairs[i]] = pairs[i+1]
		}
	}
	return meta
}

func (b *wsinfraGraphBuilder) addD1(p wsinfraParsed, wid string) {
	for _, db := range p.D1 {
		id := wsinfraD1ID(db.DatabaseName, db.DatabaseID)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "d1", Label: wsinfraLabelOr(db.DatabaseName, db.Binding),
			Hint: wsinfraEngD1, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("name", db.DatabaseName, "id", db.DatabaseID)),
		})
		b.edge(wid, id, "binding", db.Binding)
	}
}

func (b *wsinfraGraphBuilder) addKV(p wsinfraParsed, wid string) {
	for _, kv := range p.KV {
		id := wsinfraPrefixedID("kv:", kv.ID)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "kv", Label: wsinfraFriendlyKvLabel(kv.Binding, kv.ID),
			Hint: wsinfraEngKV, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("id", kv.ID)),
		})
		b.edge(wid, id, "binding", kv.Binding)
	}
}

func (b *wsinfraGraphBuilder) addR2(p wsinfraParsed, wid string) {
	for _, r2 := range p.R2 {
		id := wsinfraPrefixedID("r2:", r2.BucketName)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "r2", Label: wsinfraLabelOr(r2.BucketName, r2.Binding),
			Hint: wsinfraEngR2, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("bucket", r2.BucketName)),
		})
		b.edge(wid, id, "binding", r2.Binding)
	}
}

func (b *wsinfraGraphBuilder) addServices(p wsinfraParsed, wid string) {
	for _, svc := range p.Services {
		if targetSlug, ok := b.nameToSlug[svc.Service]; ok {
			label := svc.Binding
			if svc.Entrypoint != "" {
				label += " (" + svc.Entrypoint + ")"
			}
			b.edge(wid, wsinfraWorkerID(targetSlug), "service", label)
		} else {
			id := "service:" + svc.Service
			b.nm.addNode(wsinfraNode{
				ID: id, Kind: "service", Label: svc.Service, Hint: wsinfraEngService,
			})
			b.edge(wid, id, "service", svc.Binding)
		}
	}
}

func (b *wsinfraGraphBuilder) addQueues(p wsinfraParsed, wid string) {
	for _, prod := range p.QueueProducers {
		id := "queue:" + prod.Queue
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "queue", Label: prod.Queue,
			Hint: wsinfraEngQueue, Meta: map[string]string{"name": prod.Queue},
		})
		b.edge(wid, id, "queue_produces", prod.Binding)
	}
	for _, cons := range p.QueueConsumers {
		id := "queue:" + cons.Queue
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "queue", Label: cons.Queue,
			Hint: wsinfraEngQueue, Meta: map[string]string{"name": cons.Queue},
		})
		b.edge(id, wid, "queue_consumes", "")
	}
}

func (b *wsinfraGraphBuilder) addDurableObjects(p wsinfraParsed, wid string) {
	for _, dobj := range p.DurableObjects {
		id := wsinfraDOID(p.Slug, dobj.ClassName)
		meta := map[string]string{"binding": dobj.Name}
		if dobj.ClassName != "" {
			meta["className"] = dobj.ClassName
		}
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "durable_object", Label: wsinfraLabelOr(dobj.ClassName, dobj.Name),
			Hint: wsinfraEngDO, Meta: meta,
		})
		b.edge(wid, id, "owns", dobj.Name)
	}
}

func (b *wsinfraGraphBuilder) addSecrets(p wsinfraParsed, wid string) {
	for _, sec := range p.Secrets {
		name := wsinfraLabelOr(sec.SecretName, sec.Binding)
		id := wsinfraPrefixedID("secret:", sec.SecretName)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "secret", Label: wsinfraFriendlySecretLabel(name),
			Hint: wsinfraEngSecret, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("name", sec.SecretName, "storeId", sec.StoreID)),
		})
		b.edge(wid, id, "binding", sec.Binding)
	}
}

func (b *wsinfraGraphBuilder) addDispatch(p wsinfraParsed, wid string) {
	for _, dn := range p.DispatchNamespaces {
		id := wsinfraPrefixedID("dispatch:", dn.Namespace)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "dispatch_namespace", Label: wsinfraLabelOr(dn.Namespace, dn.Binding),
			Hint: wsinfraEngDispatch, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("namespace", dn.Namespace)),
		})
		b.edge(wid, id, "owns", dn.Binding)
	}
}

func (b *wsinfraGraphBuilder) addAnalytics(p wsinfraParsed, wid string) {
	for _, an := range p.Analytics {
		id := wsinfraPrefixedID("analytics:", an.Dataset)
		b.nm.addNode(wsinfraNode{
			ID: id, Kind: "analytics", Label: wsinfraLabelOr(an.Dataset, an.Binding),
			Hint: wsinfraEngAnalytics, Meta: wsinfraNonemptyMeta(wsinfraMetaOf("dataset", an.Dataset)),
		})
		b.edge(wid, id, "binding", an.Binding)
	}
}

func (b *wsinfraGraphBuilder) addAssets(p wsinfraParsed, wid string) {
	if p.Assets == nil || p.Assets.Directory == "" {
		return
	}
	id := "assets:" + p.Slug
	b.nm.addNode(wsinfraNode{
		ID:    id,
		Kind:  "assets",
		Label: "static (" + p.Assets.Directory + ")",
		Hint:  wsinfraEngAssets,
		Meta:  map[string]string{"directory": p.Assets.Directory},
	})
	b.edge(wid, id, "owns", wsinfraLabelOr(p.Assets.Binding, "ASSETS"))
}

func (b *wsinfraGraphBuilder) addCrons(p wsinfraParsed, wid string) {
	for _, expr := range p.Crons {
		id := "cron:" + p.Slug + ":" + expr
		b.nm.addNode(wsinfraNode{
			ID:    id,
			Kind:  "cron",
			Label: wsinfraCronHint(expr),
			Hint:  wsinfraEngCron,
			Meta:  map[string]string{"expr": expr},
		})
		b.edge(id, wid, "cron", expr)
	}
}

func (b *wsinfraGraphBuilder) addTails(p wsinfraParsed, wid string) {
	for _, t := range p.TailConsumers {
		var target string
		if targetSlug, ok := b.nameToSlug[t.Service]; ok {
			target = wsinfraWorkerID(targetSlug)
		} else {
			target = "service:" + t.Service
			b.nm.addNode(wsinfraNode{
				ID: target, Kind: "service", Label: t.Service, Hint: wsinfraEngService,
			})
		}
		b.edge(wid, target, "tail", "logs")
	}
}

func wsinfraNonemptyMeta(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

type wsinfraDiscoveredWorker struct {
	Slug         string
	WranglerPath string
	Description  string
}

func wsinfraReadPackageDescription(dir string) string {
	raw, ok := miscReadFile(filepath.Join(dir, "package.json"))
	if !ok {
		return ""
	}
	var pkg struct {
		Description string `json:"description"`
	}
	if json.Unmarshal([]byte(raw), &pkg) != nil {
		return ""
	}
	return pkg.Description
}

func wsinfraReadClaudeMdSummary(dir string) string {
	raw, ok := miscReadFile(filepath.Join(dir, "CLAUDE.md"))
	if !ok {
		return ""
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if len([]rune(trimmed)) > 200 {
			return string([]rune(trimmed)[:200])
		}
		return trimmed
	}
	return ""
}

func wsinfraFindWranglerConfig(dir string) string {
	for _, f := range wsinfraWranglerFilenames {
		p := filepath.Join(dir, f)
		if miscPathExists(p) {
			return p
		}
	}
	return ""
}

func wsinfraDiscoverWorkers(root string) []wsinfraDiscoveredWorker {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var results []wsinfraDiscoveredWorker
	ignored := miscGitIgnoredNames(root, entries)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if name == "node_modules" || ignored[name] {
			continue
		}
		dir := filepath.Join(root, name)
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		wranglerPath := wsinfraFindWranglerConfig(dir)
		if wranglerPath == "" {
			continue
		}
		description := wsinfraReadPackageDescription(dir)
		if description == "" {
			description = wsinfraReadClaudeMdSummary(dir)
		}
		results = append(results, wsinfraDiscoveredWorker{
			Slug:         name,
			WranglerPath: wranglerPath,
			Description:  description,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].Slug < results[j].Slug
	})
	return results
}

func (r *Router) handleJSONWorkspaceInfrastructure(w http.ResponseWriter, req *http.Request) {
	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	workers := wsinfraDiscoverWorkers(root)

	projectDescriptions := make(map[string]string, len(workers))
	for _, ww := range workers {
		projectDescriptions[ww.Slug] = ww.Description
	}

	var parsedList []wsinfraParsed
	for _, ww := range workers {
		content, ok := miscReadFile(ww.WranglerPath)
		if !ok {
			continue
		}
		p := wsinfraParseWranglerConfig(content, ww.WranglerPath)
		if p.Name == "" {
			p.Name = ww.Slug
		}
		p.Slug = ww.Slug
		parsedList = append(parsedList, p)
	}

	graph := wsinfraBuildGraph(parsedList, projectDescriptions, root)
	writeJSON(w, http.StatusOK, graph)
}
