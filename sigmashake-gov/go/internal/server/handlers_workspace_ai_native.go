package server

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func (r *Router) registerWorkspaceAiNative() {
	r.mux.HandleFunc("GET /api/json/workspace/ai-native", r.handleJSONWorkspaceAiNative)
	r.mux.HandleFunc("GET /api/json/workspace/ai-native/text", r.handleJSONWorkspaceAiNativeText)
}

const wsaiCacheTTLMs = 30_000
const wsaiLatencyFile = ".ai-native-latency.json"

type wsaiSignalState = string

const (
	wsaiStateOk      = "ok"
	wsaiStateWarn    = "warn"
	wsaiStateMissing = "missing"
	wsaiStateNa      = "na"
)

type wsaiSignalID = string

const (
	wsaiSigAgentDocs         wsaiSignalID = "agent-docs"
	wsaiSigCli               wsaiSignalID = "cli"
	wsaiSigMcp               wsaiSignalID = "mcp"
	wsaiSigJsonApi           wsaiSignalID = "json-api"
	wsaiSigIntegration       wsaiSignalID = "integration"
	wsaiSigSpecializedAgents wsaiSignalID = "specialized-agents"
)

var wsaiSignalWeights = map[wsaiSignalID]float64{
	wsaiSigAgentDocs:         24,
	wsaiSigCli:               20,
	wsaiSigMcp:               18,
	wsaiSigJsonApi:           18,
	wsaiSigIntegration:       10,
	wsaiSigSpecializedAgents: 10,
}

type wsaiSignal struct {
	ID       wsaiSignalID    `json:"id"`
	Label    string          `json:"label"`
	State    wsaiSignalState `json:"state"`
	Note     string          `json:"note"`
	Evidence []string        `json:"evidence"`
}

type wsaiLatencyGauge struct {
	Tier        string   `json:"tier"`
	ObservedMs  *float64 `json:"observedMs"`
	Samples     int      `json:"samples"`
	TargetTier  string   `json:"targetTier"`
	Verdict     string   `json:"verdict"`
	Measurement string   `json:"measurement"`
	Note        string   `json:"note"`
	ProbedPort  *int     `json:"probedPort"`
}

type wsaiReport struct {
	Slug           string           `json:"slug"`
	GeneratedAt    int64            `json:"generatedAt"`
	Score          int              `json:"score"`
	Tier           string           `json:"tier"`
	Architecture   string           `json:"architecture"`
	Signals        []wsaiSignal     `json:"signals"`
	Latency        wsaiLatencyGauge `json:"latency"`
	Recommendation string           `json:"recommendation"`
	Cached         bool             `json:"cached"`
}

type wsaiResponse struct {
	GeneratedAt         int64                  `json:"generatedAt"`
	OverallScore        int                    `json:"overallScore"`
	OverallTier         string                 `json:"overallTier"`
	SubmillisecondCount int                    `json:"submillisecondCount"`
	ProbedCount         int                    `json:"probedCount"`
	Reports             map[string]*wsaiReport `json:"reports"`
}

func wsaiSignalScore(state wsaiSignalState) float64 {
	switch state {
	case wsaiStateOk, wsaiStateNa:
		return 100
	case wsaiStateWarn:
		return 55
	default:
		return 12
	}
}

func wsaiAggregate(signals []wsaiSignal) int {
	var weighted, totalWeight float64
	for _, s := range signals {
		if s.State == wsaiStateNa {
			continue
		}
		w := wsaiSignalWeights[s.ID]
		weighted += wsaiSignalScore(s.State) * w
		totalWeight += w
	}
	if totalWeight == 0 {
		return 0
	}
	return int(math.Round(weighted / totalWeight))
}

func wsaiTierFor(score int) string {
	if score >= 80 {
		return "native"
	}
	if score >= 58 {
		return "capable"
	}
	if score >= 32 {
		return "partial"
	}
	return "opaque"
}

func wsaiMtimeMs(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixMilli()
}

func wsaiReadCapped(path string, capBytes int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > capBytes {
		data = data[:capBytes]
	}
	return string(data)
}

func wsaiCountLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func wsaiDirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func wsaiFileIsReg(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

func wsaiListDir(path string) []string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return []string{}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

type wsaiSpecAgent struct {
	name string
	file string
}

var wsaiAgentNameRe = lazyRe(`(?m)^name:[ \t]*["']?([A-Za-z0-9][A-Za-z0-9 _-]*?)["']?[ \t]*$`)

func wsaiAgentName(text string) string {
	if !strings.HasPrefix(text, "---") {
		return ""
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	end := strings.Index(text[3:], "\n---")
	if end == -1 {
		return ""
	}
	fm := text[3 : 3+end]
	m := wsaiAgentNameRe().FindStringSubmatch(fm)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func wsaiGatherSpecAgents(dir string) []wsaiSpecAgent {
	root := filepath.Join(dir, ".claude", "agents")
	if !wsaiDirExists(root) {
		return nil
	}
	var out []wsaiSpecAgent
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		if depth < 0 {
			return
		}
		for _, entry := range wsaiListDir(d) {
			full := filepath.Join(d, entry)
			if wsaiDirExists(full) {
				walk(full, depth-1)
				continue
			}
			if !strings.EqualFold(filepath.Ext(entry), ".md") {
				continue
			}
			text := wsaiReadCapped(full, 8_000)
			name := wsaiAgentName(text)
			if name != "" {
				rel := full[len(dir)+1:]
				out = append(out, wsaiSpecAgent{name: name, file: rel})
			}
		}
	}
	walk(root, 3)
	return out
}

type wsaiFacts struct {
	pkgBin             []string
	pkgBinTargetsExist []string
	pkgScripts         []string
	pkgDeps            []string
	toolEntries        []string
	binDirEntries      []string
	topEntries         []string
	looseCli           []string
	specializedAgents  []wsaiSpecAgent
	docText            string
	claudeMdLines      int
	agentsMdLines      int
	readmeLines        int
	hasClaudeMd        bool
	hasAgentsMd        bool
	hasReadme          bool
	hasWrangler        bool
	isElixir           bool
	hasSrcMcp          bool
	hasClaudeAgentsDir bool
}

var wsaiLooseCliPaths = []string{"cli.ts", "cli.tsx", "cli.js", "src/cli.ts"}

func wsaiGatherFacts(dir string) wsaiFacts {
	var f wsaiFacts
	wsaiGatherPkgFacts(dir, &f)
	wsaiGatherDocFacts(dir, &f)
	wsaiGatherLayoutFacts(dir, &f)
	f.hasClaudeAgentsDir = wsaiDirExists(filepath.Join(dir, ".claude", "agents"))
	if f.hasClaudeAgentsDir {
		f.specializedAgents = wsaiGatherSpecAgents(dir)
	}
	return f
}

func wsaiGatherPkgFacts(dir string, f *wsaiFacts) {
	f.pkgBin = []string{}
	f.pkgBinTargetsExist = []string{}
	f.pkgScripts = []string{}
	f.pkgDeps = []string{}
	pkgRaw := wsaiReadCapped(filepath.Join(dir, "package.json"), 64_000)
	if pkgRaw == "" {
		return
	}
	var pkg struct {
		Bin             json.RawMessage            `json:"bin"`
		Scripts         map[string]json.RawMessage `json:"scripts"`
		Dependencies    map[string]json.RawMessage `json:"dependencies"`
		DevDependencies map[string]json.RawMessage `json:"devDependencies"`
	}
	if err := json.Unmarshal([]byte(pkgRaw), &pkg); err != nil {
		return
	}
	var binTargets []string
	f.pkgBin, binTargets = wsaiParseBin(pkg.Bin)
	if f.pkgBin == nil {
		f.pkgBin = []string{}
	}
	for _, t := range binTargets {
		if wsaiFileIsReg(filepath.Join(dir, t)) {
			f.pkgBinTargetsExist = append(f.pkgBinTargetsExist, t)
		}
	}
	for k := range pkg.Scripts {
		f.pkgScripts = append(f.pkgScripts, k)
	}
	for k := range pkg.Dependencies {
		f.pkgDeps = append(f.pkgDeps, k)
	}
	for k := range pkg.DevDependencies {
		f.pkgDeps = append(f.pkgDeps, k)
	}
}

func wsaiParseBin(raw json.RawMessage) (names, targets []string) {
	if len(raw) == 0 {
		return nil, nil
	}
	var binStr string
	if json.Unmarshal(raw, &binStr) == nil {
		return []string{"(default)"}, []string{binStr}
	}
	var binObj map[string]string
	if json.Unmarshal(raw, &binObj) != nil {
		return nil, nil
	}
	for k, v := range binObj {
		names = append(names, k)
		targets = append(targets, v)
	}
	return names, targets
}

func wsaiGatherDocFacts(dir string, f *wsaiFacts) {
	claudeMd := wsaiReadCapped(filepath.Join(dir, "CLAUDE.md"), 24_000)
	agentsMd := wsaiReadCapped(filepath.Join(dir, "AGENTS.md"), 24_000)
	readme := wsaiReadCapped(filepath.Join(dir, "README.md"), 24_000)
	if readme == "" {
		readme = wsaiReadCapped(filepath.Join(dir, "readme.md"), 24_000)
	}

	f.docText = strings.ToLower(claudeMd + "\n" + agentsMd + "\n" + readme)
	f.claudeMdLines = wsaiCountLines(claudeMd)
	f.agentsMdLines = wsaiCountLines(agentsMd)
	f.readmeLines = wsaiCountLines(readme)
	f.hasClaudeMd = claudeMd != ""
	f.hasAgentsMd = agentsMd != ""
	f.hasReadme = readme != ""
}

func wsaiLowerEntries(raw []string) []string {
	out := make([]string, len(raw))
	for i, e := range raw {
		out[i] = strings.ToLower(e)
	}
	return out
}

func wsaiGatherLayoutFacts(dir string, f *wsaiFacts) {
	f.hasWrangler = miscPathExists(filepath.Join(dir, "wrangler.toml")) ||
		miscPathExists(filepath.Join(dir, "wrangler.json")) ||
		miscPathExists(filepath.Join(dir, "wrangler.jsonc"))
	f.isElixir = miscPathExists(filepath.Join(dir, "mix.exs"))
	f.hasSrcMcp = miscPathExists(filepath.Join(dir, "src", "mcp.ts")) ||
		miscPathExists(filepath.Join(dir, "src", "mcp.tsx")) ||
		miscPathExists(filepath.Join(dir, "src", "mcp.js"))

	f.topEntries = wsaiLowerEntries(wsaiListDir(dir))
	f.toolEntries = wsaiLowerEntries(wsaiListDir(filepath.Join(dir, "tools")))
	f.binDirEntries = wsaiListDir(filepath.Join(dir, "bin"))

	f.looseCli = []string{}
	for _, p := range wsaiLooseCliPaths {
		if wsaiFileIsReg(filepath.Join(dir, filepath.FromSlash(p))) {
			f.looseCli = append(f.looseCli, p)
		}
	}
}

func wsaiCheckAgentDocs(f wsaiFacts) wsaiSignal {
	evidence := []string{}
	if f.hasClaudeMd {
		substantial := f.claudeMdLines >= 30
		evidence = append(evidence, "CLAUDE.md ("+strconv.Itoa(f.claudeMdLines)+" lines)")
		if f.hasAgentsMd {
			evidence = append(evidence, "AGENTS.md ("+strconv.Itoa(f.agentsMdLines)+" lines)")
		}
		state, note := wsaiStateWarn, ""
		if substantial {
			state = wsaiStateOk
			note = "CLAUDE.md gives agents a project-specific guide before they touch the code."
		} else {
			note = "CLAUDE.md is only " + strconv.Itoa(f.claudeMdLines) + " lines — thin. Expand it so an agent can understand the service without reading source."
		}
		return wsaiSignal{ID: wsaiSigAgentDocs, Label: "Agent documentation", State: state, Note: note, Evidence: evidence}
	}
	if f.hasAgentsMd {
		evidence = append(evidence, "AGENTS.md ("+strconv.Itoa(f.agentsMdLines)+" lines)")
		state := wsaiStateWarn
		if f.agentsMdLines >= 30 {
			state = wsaiStateOk
		}
		return wsaiSignal{
			ID: wsaiSigAgentDocs, Label: "Agent documentation", State: state,
			Note:     "AGENTS.md is present — agents have a guide. A CLAUDE.md is the convention in this monorepo.",
			Evidence: evidence,
		}
	}
	if f.hasReadme && f.readmeLines >= 40 {
		return wsaiSignal{
			ID: wsaiSigAgentDocs, Label: "Agent documentation", State: wsaiStateWarn,
			Note:     "Only README.md (" + strconv.Itoa(f.readmeLines) + " lines) — agents can read it, but there is no agent-specific guide.",
			Evidence: []string{"README.md (" + strconv.Itoa(f.readmeLines) + " lines)"},
		}
	}
	return wsaiSignal{
		ID: wsaiSigAgentDocs, Label: "Agent documentation", State: wsaiStateMissing,
		Note:     "No CLAUDE.md or AGENTS.md — an agent has to reverse-engineer the service from source.",
		Evidence: []string{},
	}
}

var wsaiCliFileRe = lazyRe(`^[a-z0-9._-]*cli\.(ts|tsx|js|mjs)$`)

func wsaiCheckCli(f wsaiFacts) wsaiSignal {
	if sig, ok := wsaiCheckCliBin(f); ok {
		return sig
	}
	if sig, ok := wsaiCheckCliTools(f); ok {
		return sig
	}
	if sig, ok := wsaiCheckCliElixir(f); ok {
		return sig
	}
	looseCli := f.looseCli
	if len(looseCli) > 0 || len(f.pkgBin) > 0 {
		return wsaiSignal{
			ID: wsaiSigCli, Label: "Command-line interface", State: wsaiStateWarn,
			Note:     "A CLI entrypoint exists but is not installable or its `bin` target is missing — agents cannot invoke it by name.",
			Evidence: looseCli,
		}
	}
	return wsaiSignal{
		ID: wsaiSigCli, Label: "Command-line interface", State: wsaiStateMissing,
		Note:     "No CLI — an agent can only reach this service over the network or a UI. A CLI would let it script the service directly.",
		Evidence: []string{},
	}
}

func wsaiCliOkSignal(note string, ev []string) wsaiSignal {
	return wsaiSignal{
		ID: wsaiSigCli, Label: "Command-line interface", State: wsaiStateOk,
		Note:     note,
		Evidence: ev,
	}
}

func wsaiCheckCliBin(f wsaiFacts) (wsaiSignal, bool) {
	if len(f.pkgBinTargetsExist) == 0 {
		return wsaiSignal{}, false
	}
	ev := make([]string, 0, len(f.pkgBinTargetsExist))
	for _, b := range f.pkgBinTargetsExist {
		ev = append(ev, "bin → "+b)
	}
	return wsaiCliOkSignal("Ships an installable CLI via package.json `bin` — agents drive it headlessly with shell calls.", ev), true
}

func wsaiCheckCliTools(f wsaiFacts) (wsaiSignal, bool) {
	var toolCli []string
	for _, e := range f.toolEntries {
		if wsaiCliFileRe().MatchString(e) {
			toolCli = append(toolCli, e)
		}
	}
	if len(toolCli) == 0 {
		return wsaiSignal{}, false
	}
	ev := make([]string, 0, len(toolCli))
	for _, c := range toolCli {
		ev = append(ev, "tools/"+c)
	}
	return wsaiCliOkSignal("Ships a zero-dependency CLI under tools/ — agents drive it headlessly with `bun tools/<slug>-cli.ts`.", ev), true
}

func wsaiCheckCliElixir(f wsaiFacts) (wsaiSignal, bool) {
	if !f.isElixir || len(f.binDirEntries) == 0 {
		return wsaiSignal{}, false
	}
	cap4 := f.binDirEntries
	if len(cap4) > 4 {
		cap4 = cap4[:4]
	}
	ev := make([]string, 0, len(cap4))
	for _, b := range cap4 {
		ev = append(ev, "bin/"+b)
	}
	return wsaiCliOkSignal("Ships a bin/ entrypoint (mix release / escript) — agents drive it headlessly.", ev), true
}

var wsaiMcpFileRe = lazyRe(`^([a-z0-9._-]*-)?mcp\.(ts|tsx|js|mjs)$`)

func wsaiCheckMcp(f wsaiFacts, slug string) wsaiSignal {
	if strings.Contains(strings.ToLower(slug), "mcp") {
		return wsaiSignal{
			ID: wsaiSigMcp, Label: "MCP server", State: wsaiStateOk,
			Note:     "This service is itself an MCP server — agents connect to it as a first-class tool source.",
			Evidence: []string{"project is an MCP server"},
		}
	}
	evidence := []string{}
	for _, e := range f.toolEntries {
		if wsaiMcpFileRe().MatchString(e) {
			evidence = append(evidence, "tools/"+e)
		}
	}
	if f.hasSrcMcp {
		evidence = append(evidence, "src/mcp.ts")
	}
	for _, d := range f.pkgDeps {
		if strings.Contains(d, "modelcontextprotocol") {
			evidence = append(evidence, "depends on @modelcontextprotocol/*")
			break
		}
	}
	if len(evidence) > 0 {
		return wsaiSignal{
			ID: wsaiSigMcp, Label: "MCP server", State: wsaiStateOk,
			Note:     "Ships a real MCP server — agents get typed tools instead of raw HTTP. (Verified by file, not docs.)",
			Evidence: evidence,
		}
	}
	return wsaiSignal{
		ID: wsaiSigMcp, Label: "MCP server", State: wsaiStateMissing,
		Note:     "No MCP server file (src/mcp.ts or tools/<slug>-mcp.ts) — agents cannot call this service as a structured tool source.",
		Evidence: []string{},
	}
}

var wsaiRouteDocRe = lazyRe(`\b(get|post|put|patch|delete)\s+/[a-z]`)

var wsaiApiPathRe = lazyRe(`/api/json/|/api/v1/|/healthz\b|/readyz\b`)

func wsaiCheckJsonApi(f wsaiFacts) wsaiSignal {
	documentsRoutes := wsaiRouteDocRe().MatchString(f.docText) || wsaiApiPathRe().MatchString(f.docText)
	if documentsRoutes {
		return wsaiSignal{
			ID: wsaiSigJsonApi, Label: "Machine-readable API", State: wsaiStateOk,
			Note:     "Documents HTTP/JSON endpoints — agents have a structured HTTP surface alongside the MCP server.",
			Evidence: []string{"documented JSON/REST endpoints"},
		}
	}
	return wsaiSignal{
		ID: wsaiSigJsonApi, Label: "Machine-readable API", State: wsaiStateNa,
		Note:     "No documented HTTP API — this service's machine surface is its CLI and MCP server, the primary AI-native control planes. (Not applicable; not scored.)",
		Evidence: []string{},
	}
}

func wsaiCheckIntegration(f wsaiFacts, dir string) wsaiSignal {
	evidence := []string{}
	if wsaiDirExists(filepath.Join(dir, ".claude", "skills")) {
		evidence = append(evidence, ".claude/skills/")
	}
	if wsaiDirExists(filepath.Join(dir, "tools")) {
		evidence = append(evidence, "tools/")
	}
	if wsaiDirExists(filepath.Join(dir, ".sigmashake")) {
		evidence = append(evidence, ".sigmashake/ rules")
	}
	if miscPathExists(filepath.Join(dir, ".mcp.json")) {
		evidence = append(evidence, ".mcp.json")
	}
	if miscPathExists(filepath.Join(dir, ".cursorrules")) {
		evidence = append(evidence, ".cursorrules")
	}
	if wsaiDirExists(filepath.Join(dir, ".gemini")) {
		evidence = append(evidence, ".gemini/")
	}
	for _, e := range f.topEntries {
		if strings.HasSuffix(e, ".rules") {
			evidence = append(evidence, ".rules files")
			break
		}
	}
	if len(evidence) > 0 {
		return wsaiSignal{
			ID: wsaiSigIntegration, Label: "Agent integration", State: wsaiStateOk,
			Note:     "Carries agent-facing tooling (skills / tools / governance rules) — agents have purpose-built helpers here.",
			Evidence: evidence,
		}
	}
	return wsaiSignal{
		ID: wsaiSigIntegration, Label: "Agent integration", State: wsaiStateMissing,
		Note:     "No project-scoped skills, tools, or governance rules — agents rely entirely on the monorepo-wide set.",
		Evidence: []string{},
	}
}

func wsaiCheckSpecAgents(f wsaiFacts) wsaiSignal {
	if len(f.specializedAgents) > 0 {
		n := len(f.specializedAgents)
		plural := "s"
		if n == 1 {
			plural = ""
		}
		cap6 := f.specializedAgents
		if len(cap6) > 6 {
			cap6 = cap6[:6]
		}
		ev := make([]string, 0, len(cap6))
		for _, a := range cap6 {
			ev = append(ev, a.file+" → "+a.name)
		}
		return wsaiSignal{
			ID: wsaiSigSpecializedAgents, Label: "Specialized agents", State: wsaiStateOk,
			Note:     "Defines " + strconv.Itoa(n) + " project-scoped specialized agent" + plural + " (.claude/agents/) — an agent can delegate to a purpose-built subagent for this service instead of improvising.",
			Evidence: ev,
		}
	}
	if f.hasClaudeAgentsDir {
		return wsaiSignal{
			ID: wsaiSigSpecializedAgents, Label: "Specialized agents", State: wsaiStateWarn,
			Note:     "Has a .claude/agents/ directory but no valid definition (a .md with a `name:` frontmatter field) — nothing for an agent to delegate to yet.",
			Evidence: []string{},
		}
	}
	return wsaiSignal{
		ID: wsaiSigSpecializedAgents, Label: "Specialized agents", State: wsaiStateMissing,
		Note:     "No project-scoped specialized agents (.claude/agents/<role>.md) — agents have no purpose-built subagent for this service and fall back to the generic monorepo set.",
		Evidence: []string{},
	}
}

type wsaiArchClass struct {
	label string
	floor string
}

func wsaiClassifyArch(typ string, f wsaiFacts) wsaiArchClass {
	if typ == "cf-worker" || f.hasWrangler {
		return wsaiArchClass{label: "Cloudflare Worker (edge)", floor: "edge"}
	}
	if typ == "elixir" || f.isElixir {
		return wsaiArchClass{label: "Elixir/OTP (BEAM)", floor: "submillisecond"}
	}
	if typ == "native" {
		return wsaiArchClass{label: "Rust native", floor: "microsecond"}
	}
	if wsaiDocsMentionLlm(f.docText) {
		return wsaiArchClass{label: "Bun service (LLM-backed)", floor: "second"}
	}
	return wsaiArchClass{label: "Bun service", floor: "submillisecond"}
}

func wsaiDocsMentionLlm(docText string) bool {
	for _, kw := range [...]string{"anthropic", "claude", "llm", "whisper", "tts"} {
		if strings.Contains(docText, kw) {
			return true
		}
	}
	return false
}

type wsaiLatEntry struct {
	Ms          *float64 `json:"ms"`
	Samples     int      `json:"samples"`
	Measurement string   `json:"measurement"`
	Port        *int     `json:"port"`
	Detail      string   `json:"detail"`
}

type wsaiLatFile struct {
	GeneratedAt int64                   `json:"generatedAt"`
	Services    map[string]wsaiLatEntry `json:"services"`
}

func wsaiReadLatFile(root string) *wsaiLatFile {
	raw := wsaiReadCapped(filepath.Join(root, wsaiLatencyFile), 256_000)
	if raw == "" {
		return nil
	}
	var lf wsaiLatFile
	if err := json.Unmarshal([]byte(raw), &lf); err != nil {
		return nil
	}
	if lf.Services == nil {
		return nil
	}
	return &lf
}

func wsaiLatTierForMs(ms float64) string {
	if ms < 0.001 {
		return "nanosecond"
	}
	if ms < 1 {
		return "submillisecond"
	}
	if ms < 50 {
		return "millisecond"
	}
	if ms < 250 {
		return "edge"
	}
	return "second"
}

func wsaiNumStr(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	return s
}

func wsaiBuildLatGauge(arch wsaiArchClass, entry *wsaiLatEntry) wsaiLatencyGauge {
	if entry == nil || entry.Ms == nil || entry.Measurement == "none" {
		return wsaiLatencyGauge{
			Tier:        arch.floor,
			ObservedMs:  nil,
			Samples:     0,
			TargetTier:  "submillisecond",
			Verdict:     "unmeasured",
			Measurement: "none",
			Note:        "Not yet measured — run `bun run ai-native:latency` to record a real number. " + arch.label + ".",
			ProbedPort:  nil,
		}
	}

	ms := *entry.Ms
	msStr := wsaiNumStr(ms)
	sampStr := strconv.Itoa(entry.Samples)

	if entry.Measurement == "loopback" {
		return wsaiLoopbackLatGauge(entry, ms, msStr, sampStr)
	}
	return wsaiColdLatGauge(entry, ms, msStr, sampStr)
}

func wsaiLoopbackLatGauge(entry *wsaiLatEntry, ms float64, msStr, sampStr string) wsaiLatencyGauge {
	verdict := "slow"
	if ms <= 1 {
		verdict = "meets"
	} else if ms <= 50 {
		verdict = "acceptable"
	}
	portStr := ""
	if entry.Port != nil {
		portStr = " on :" + strconv.Itoa(*entry.Port)
	}
	var note string
	switch verdict {
	case "meets":
		note = "Measured " + msStr + " ms — live loopback round-trip" + portStr + " (min of " + sampStr + "). Within the sub-millisecond goal."
	case "acceptable":
		note = "Measured " + msStr + " ms — live loopback round-trip" + portStr + " (min of " + sampStr + "). Above the 1 ms goal but fine for a local service doing real work."
	default:
		note = "Measured " + msStr + " ms — live loopback round-trip" + portStr + " (min of " + sampStr + "). Slow for a loopback service — worth profiling."
	}
	return wsaiLatencyGauge{
		Tier:        wsaiLatTierForMs(ms),
		ObservedMs:  entry.Ms,
		Samples:     entry.Samples,
		TargetTier:  "submillisecond",
		Verdict:     verdict,
		Measurement: "loopback",
		Note:        note,
		ProbedPort:  entry.Port,
	}
}

func wsaiColdLatGauge(entry *wsaiLatEntry, ms float64, msStr, sampStr string) wsaiLatencyGauge {
	surface := "CLI"
	handshake := "CLI startup"
	if entry.Measurement == "mcp-coldstart" {
		surface = "stdio MCP"
		handshake = "initialize/tools-list handshake"
	}
	verdict := "acceptable"
	if ms > 250 {
		verdict = "slow"
	}
	verdictNote := "Healthy for a cold control-surface spawn."
	if verdict == "slow" {
		verdictNote = "Slow even for a cold spawn — worth profiling."
	}
	note := "Measured " + msStr + " ms — cold " + surface + " control-surface invocation: process spawn + " +
		handshake + " (min of " + sampStr + "). This is the cold agent-facing latency; the service's hot path is faster. " +
		verdictNote
	return wsaiLatencyGauge{
		Tier:        wsaiLatTierForMs(ms),
		ObservedMs:  entry.Ms,
		Samples:     entry.Samples,
		TargetTier:  "submillisecond",
		Verdict:     verdict,
		Measurement: entry.Measurement,
		Note:        note,
		ProbedPort:  nil,
	}
}

var wsaiRecoBySignal = map[wsaiSignalID]string{
	wsaiSigAgentDocs:         "Add a CLAUDE.md — the highest-leverage fix. Agents need a project guide before anything else.",
	wsaiSigCli:               "Add a CLI (a tools/<slug>-cli.ts or a package.json `bin`) so agents can drive the service headlessly.",
	wsaiSigMcp:               "Add an MCP server (tools/<slug>-mcp.ts) — typed tools instead of raw HTTP, the most AI-native control plane.",
	wsaiSigJsonApi:           "Document this service's JSON / REST endpoints in CLAUDE.md so agents have a structured surface to call.",
	wsaiSigIntegration:       "Add project-scoped agent tooling — a skill, a tool, or governance rules.",
	wsaiSigSpecializedAgents: "Add a project-scoped specialized agent (.claude/agents/<role>.md) so agents can delegate to a purpose-built subagent for this service.",
}

func wsaiRecommend(signals []wsaiSignal, latency wsaiLatencyGauge) string {
	type gap struct{ sig wsaiSignal }
	var gaps []gap
	for _, s := range signals {
		if s.State != wsaiStateOk && s.State != wsaiStateNa {
			gaps = append(gaps, gap{s})
		}
	}
	sort.SliceStable(gaps, func(i, j int) bool {
		stateRank := func(st wsaiSignalState) int {
			if st == wsaiStateMissing {
				return 0
			}
			return 1
		}
		ri, rj := stateRank(gaps[i].sig.State), stateRank(gaps[j].sig.State)
		if ri != rj {
			return ri < rj
		}
		return wsaiSignalWeights[gaps[i].sig.ID] > wsaiSignalWeights[gaps[j].sig.ID]
	})
	if len(gaps) > 0 {
		return wsaiRecoBySignal[gaps[0].sig.ID]
	}
	if latency.Verdict == "slow" && latency.ObservedMs != nil {
		return "Fully AI-native — but it answered in " + wsaiNumStr(*latency.ObservedMs) + " ms. Profile the hot path."
	}
	return "Fully AI-native — agents can discover, drive, and reason about this service. Hold the line."
}

func wsaiBuildReport(slug, dir, typ string, latEntry *wsaiLatEntry) *wsaiReport {
	facts := wsaiGatherFacts(dir)
	signals := []wsaiSignal{
		wsaiCheckAgentDocs(facts),
		wsaiCheckCli(facts),
		wsaiCheckMcp(facts, slug),
		wsaiCheckJsonApi(facts),
		wsaiCheckIntegration(facts, dir),
		wsaiCheckSpecAgents(facts),
	}
	score := wsaiAggregate(signals)
	arch := wsaiClassifyArch(typ, facts)
	latency := wsaiBuildLatGauge(arch, latEntry)
	return &wsaiReport{
		Slug:           slug,
		GeneratedAt:    time.Now().UnixMilli(),
		Score:          score,
		Tier:           wsaiTierFor(score),
		Architecture:   arch.label,
		Signals:        signals,
		Latency:        latency,
		Recommendation: wsaiRecommend(signals, latency),
		Cached:         false,
	}
}

type wsaiCacheEntry struct {
	report    *wsaiReport
	expiresAt int64
}

var (
	wsaiCacheMu sync.Mutex
	wsaiCache   = map[string]*wsaiCacheEntry{}
)

func wsaiCacheKey(dir, slug string, latencyMtime int64) string {
	claudeMtime := wsaiMtimeMs(filepath.Join(dir, "CLAUDE.md"))
	agentsMtime := wsaiMtimeMs(filepath.Join(dir, ".claude", "agents"))
	return dir + "::" + slug + "::" +
		strconv.FormatInt(claudeMtime, 10) + "::" +
		strconv.FormatInt(agentsMtime, 10) + "::" +
		strconv.FormatInt(latencyMtime, 10)
}

func wsaiBuildCached(slug, dir, typ string, lf *wsaiLatFile, latencyMtime int64) *wsaiReport {
	key := wsaiCacheKey(dir, slug, latencyMtime)
	now := time.Now().UnixMilli()

	wsaiCacheMu.Lock()
	if e, ok := wsaiCache[key]; ok && e.expiresAt > now {
		cp := *e.report
		cp.Cached = true
		wsaiCacheMu.Unlock()
		return &cp
	}
	wsaiCacheMu.Unlock()

	var entry *wsaiLatEntry
	if lf != nil {
		if e, ok := lf.Services[slug]; ok {
			eCopy := e
			entry = &eCopy
		}
	}
	fresh := wsaiBuildReport(slug, dir, typ, entry)

	wsaiCacheMu.Lock()
	wsaiCache[key] = &wsaiCacheEntry{report: fresh, expiresAt: now + wsaiCacheTTLMs}
	wsaiCacheMu.Unlock()

	return fresh
}

func wsaiOverallTier(reports map[string]*wsaiReport) (int, string) {
	if len(reports) == 0 {
		return 0, "opaque"
	}
	var sum float64
	for _, r := range reports {
		sum += float64(r.Score)
	}
	score := int(math.Round(sum / float64(len(reports))))
	return score, wsaiTierFor(score)
}

func wsaiCollectReports(rawRoot, slugParam string) (map[string]*wsaiReport, string) {
	root, err := miscResolveWorkspaceRoot(rawRoot)
	if err != nil {
		return nil, err.Error()
	}

	var slugsFilter map[string]bool
	if slugParam != "" {
		slugsFilter = map[string]bool{}
		for _, s := range strings.Split(slugParam, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				slugsFilter[s] = true
			}
		}
	}

	lf := wsaiReadLatFile(root)
	latencyMtime := wsaiMtimeMs(filepath.Join(root, wsaiLatencyFile))

	cards := miscDiscoverProjects(root)
	reports := make(map[string]*wsaiReport, len(cards))
	for _, c := range cards {
		if slugsFilter != nil && !slugsFilter[c.slug] {
			continue
		}
		reports[c.slug] = wsaiBuildCached(c.slug, c.dir, c.typ, lf, latencyMtime)
	}
	return reports, ""
}

var wsaiTierSigil = map[string]string{
	"native":  "NATIVE ",
	"capable": "CAPABLE",
	"partial": "PARTIAL",
	"opaque":  "OPAQUE ",
}

func wsaiRenderText(reports map[string]*wsaiReport) string {
	list := make([]*wsaiReport, 0, len(reports))
	for _, r := range reports {
		list = append(list, r)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score < list[j].Score
		}
		return list[i].Slug < list[j].Slug
	})

	score, tier := wsaiOverallTier(reports)
	n := len(list)
	svcWord := "services"
	if n == 1 {
		svcWord = "service"
	}

	overallSigil := wsaiSigilFor(tier)

	var sb strings.Builder
	sb.WriteString("# sigmashake-monorepo AI-native readiness\n")
	sb.WriteString("# overall: ")
	sb.WriteString(strings.TrimRight(overallSigil, " "))
	sb.WriteString(" ")
	sb.WriteString(strconv.Itoa(score))
	sb.WriteString("/100   (")
	sb.WriteString(strconv.Itoa(n))
	sb.WriteString(" ")
	sb.WriteString(svcWord)
	sb.WriteString(")\n")
	sb.WriteString("# generated: ")
	sb.WriteString(time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"))
	sb.WriteString("\n")
	sb.WriteString("# columns: tier score slug | signals | latency | recommendation\n")
	sb.WriteString("\n")

	for _, r := range list {
		wsaiWriteTextRow(&sb, r)
	}

	return sb.String()
}

func wsaiSigilFor(tier string) string {
	sigil, ok := wsaiTierSigil[tier]
	if !ok {
		return "OPAQUE "
	}
	return sigil
}

func wsaiLatencyText(r *wsaiReport) string {
	if r.Latency.ObservedMs != nil {
		return wsaiNumStr(*r.Latency.ObservedMs) + "ms/" + r.Latency.Measurement + "/" + r.Latency.Verdict
	}
	return r.Latency.Tier + "/unmeasured"
}

func wsaiWriteTextRow(sb *strings.Builder, r *wsaiReport) {
	sigil := wsaiSigilFor(r.Tier)

	sigParts := make([]string, 0, len(r.Signals))
	for _, s := range r.Signals {
		sigParts = append(sigParts, s.ID+"="+s.State)
	}
	sig := strings.Join(sigParts, " ")

	lat := wsaiLatencyText(r)

	scoreStr := strconv.Itoa(r.Score)
	for utf8.RuneCountInString(scoreStr) < 3 {
		scoreStr = " " + scoreStr
	}

	slugPadded := r.Slug
	for utf8.RuneCountInString(slugPadded) < 28 {
		slugPadded += " "
	}

	sb.WriteString(sigil)
	sb.WriteString(" ")
	sb.WriteString(scoreStr)
	sb.WriteString("/100  ")
	sb.WriteString(slugPadded)
	sb.WriteString(" ")
	sb.WriteString(sig)
	sb.WriteString("  [")
	sb.WriteString(lat)
	sb.WriteString("]\n")
	sb.WriteString("    → ")
	sb.WriteString(r.Recommendation)
	sb.WriteString("\n")
}

func (r *Router) handleJSONWorkspaceAiNative(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	rawRoot := q.Get("root")
	slugParam := q.Get("slug")
	if slugParam == "" {
		slugParam = q.Get("projects")
	}

	reports, errMsg := wsaiCollectReports(rawRoot, slugParam)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}

	score, tier := wsaiOverallTier(reports)
	var subMs, probed int
	for _, rpt := range reports {
		if rpt.Latency.Verdict == "meets" {
			subMs++
		}
		if rpt.Latency.ObservedMs != nil {
			probed++
		}
	}

	payload := wsaiResponse{
		GeneratedAt:         time.Now().UnixMilli(),
		OverallScore:        score,
		OverallTier:         tier,
		SubmillisecondCount: subMs,
		ProbedCount:         probed,
		Reports:             reports,
	}
	w.Header().Set("Cache-Control", "private, max-age=30")
	writeJSON(w, http.StatusOK, payload)
}

func (r *Router) handleJSONWorkspaceAiNativeText(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	rawRoot := q.Get("root")
	slugParam := q.Get("slug")
	if slugParam == "" {
		slugParam = q.Get("projects")
	}

	reports, errMsg := wsaiCollectReports(rawRoot, slugParam)
	if errMsg != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=30")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("error: " + errMsg + "\n"))
		return
	}

	text := wsaiRenderText(reports)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=30")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(text))
}
