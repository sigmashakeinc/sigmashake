package config

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/tomlzero"
)

const WorkspacePluginOwner = "sigmashakeinc"

func Home() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("SIGMASHAKE_HOME"); d != "" {
		_ = d
	}
	if d := os.Getenv("HOME"); d != "" {
		return d
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return d
	}
	d, _ := os.UserHomeDir()
	return d
}

func Dir() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := os.Getenv("SIGMASHAKE_HOME"); d != "" {
		return absHomeOverride(d)
	}
	return filepath.Join(Home(), ".sigmashake")
}

var absHomeCache struct {
	sync.Mutex
	raw, abs string
}

func absHomeOverride(raw string) string {
	if filepath.IsAbs(raw) {
		return raw
	}
	absHomeCache.Lock()
	defer absHomeCache.Unlock()
	if absHomeCache.raw == raw && absHomeCache.abs != "" {
		return absHomeCache.abs
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return raw
	}
	absHomeCache.raw, absHomeCache.abs = raw, abs
	return abs
}

func Path(segments ...string) string {
	return filepath.Join(append([]string{Dir()}, segments...)...)
}

func WizardPath() string { return Path("wizard.json") }

func IsMAS() bool { return os.Getenv("SSG_MAS") == "1" }

func MASEvalDailyLimit() int { return 0 }

func WorkspaceHash() string {
	if ns := os.Getenv("SSG_WORKSPACE_NS"); isHexLen(ns, 8, 64) {
		return ns
	}
	return WorkspaceHashFor(projectRoot())
}

func WorkspaceHashFor(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:])[:12]
}

func ProjectRoot() string { return projectRoot() }

func projectRoot() string {
	start := os.Getenv("SSG_PROJECT_CWD")
	if start == "" {
		start, _ = os.Getwd()
	}

	dir, outermostGit := start, ""
	for i := 0; i < 50; i++ {
		if isDir(filepath.Join(dir, ".git")) {
			outermostGit = dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if outermostGit != "" {
		return outermostGit
	}

	dir = start
	for i := 0; i < 50; i++ {
		if isDir(filepath.Join(dir, ".sigmashake")) || isDir(filepath.Join(dir, ".claude")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return start
}

func ConfigPaths() []string {
	root := ProjectRoot()
	home := Home()
	rel := func(base string, segs ...string) string {
		return filepath.Join(append([]string{base}, segs...)...)
	}
	paths := []string{
		rel(root, ".claude", "settings.json"),
		rel(root, ".claude", "settings.local.json"),
		rel(root, ".claude", "keybindings.json"),
		rel(root, ".mcp.json"),
		rel(root, ".cursor", "mcp.json"),
		rel(root, ".vscode", "mcp.json"),
		rel(root, ".codex", "config.toml"),
		rel(home, ".claude.json"),
		rel(home, ".claude", "settings.json"),
		rel(home, ".codex", "config.toml"),
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func DaemonSocketPath() string {
	long := longDaemonSocketPath()
	if os.Getenv("SSG_DAEMON_SOCKET") != "" {
		return long
	}
	return socketPathOrFallback(long)
}

func DaemonSocketPathForNS(ns string) string {
	return socketPathOrFallback(Path("run", ns, "evald.sock"))
}

func socketPathOrFallback(long string) string {
	if !socketPathTooLong(long) {
		return long
	}
	fb, ok := fallbackSocketPath(long)
	if !ok {
		return long
	}
	if exists, safe := ownedSocketDir(filepath.Dir(fb)); exists && !safe {
		return long
	}
	return fb
}

func LegacySocketPath() string { return Path("evald.sock") }

const socketProbeTimeout = 50 * time.Millisecond

func SocketIsLive(path string) bool {
	return LiveSocketPath(path) != ""
}

func ProbeSocket(path string) (SocketState, string) {
	st, why := ProbeDialClass(path, socketProbeTimeout)
	if st == SocketLive || path == "" {
		return st, why
	}
	target, err := os.Readlink(path)
	if err != nil || target == "" {
		return st, why
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	if target == path {
		return st, why
	}
	tst, twhy := ProbeDialClass(target, socketProbeTimeout)
	switch {
	case tst == SocketLive:
		return SocketLive, ""
	case st == SocketUnclear:
		return st, why
	default:
		return tst, twhy
	}
}

func SocketMayBeLive(path string) bool {
	st, _ := ProbeSocket(path)
	return st != SocketDead
}

func dialSocketLive(path string) bool {
	if path == "" {
		return false
	}
	conn, err := DialDaemon(path, socketProbeTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func LiveSocketPath(path string) string {
	return liveSocketPathWith(path, dialSocketLive)
}

func liveSocketPathWith(path string, live func(string) bool) string {
	if path == "" {
		return ""
	}
	if live(path) {
		return path
	}
	target, err := os.Readlink(path)
	if err != nil || target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	if target == path || !live(target) {
		return ""
	}
	return target
}

func ResolveDaemonSocket() string {
	if os.Getenv("SSG_DAEMON_SOCKET") != "" {
		return DaemonSocketPath()
	}
	ns := DaemonSocketPath()
	if st, _ := ProbeSocket(ns); st != SocketDead {
		return ns
	}
	if legacy := LegacySocketPath(); legacy != ns {
		if live := LiveSocketPath(legacy); live != "" {
			return live
		}
	}
	return ns
}

func DaemonPIDPath() string {
	if p := os.Getenv("SSG_DAEMON_PID"); p != "" {
		return p
	}
	return Path("run", WorkspaceHash(), "evald.pid")
}

func ServePidPath() string {
	if p := os.Getenv("SSG_SERVE_PID_PATH"); p != "" {
		return p
	}
	if DevRuntime() {
		return Path("run", "dev", "servd.pid")
	}
	return Path("servd.pid")
}

func ServeOwnerPath() string { return Path("servd.owner.json") }

type ServeOwnerRecord struct {
	PID        int    `json:"pid"`
	StartToken string `json:"start_token"`
	Executable string `json:"executable"`
	RecordedAt string `json:"recorded_at"`
}

func DevRuntime() bool {
	if os.Getenv("SSG_DEV") == "1" || os.Getenv("SSG_SOURCE_ENTRY") != "" {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	base := strings.ToLower(filepath.Base(exe))
	if strings.HasSuffix(base, ".test") || base == "bun" || base == "bun.exe" {
		return true
	}
	low := strings.ToLower(exe)
	if strings.Contains(low, string(filepath.Separator)+"go-build") {
		return true
	}
	tmp := strings.ToLower(os.TempDir())
	return tmp != "" && strings.HasPrefix(low, tmp)
}

func DaemonLogPath() string {
	if p := os.Getenv("SSG_DAEMON_LOG"); p != "" {
		return p
	}
	return Path("run", WorkspaceHash(), "evald.log")
}

func DaemonLockPath() string { return DaemonSocketPath() + ".starting" }

func PendingAuditPath() string { return Path("pending_audit.jsonl") }

func HookAuditSpoolPath() string { return Path("hook_audit_spool.jsonl") }

func DBPath() string {
	if p := os.Getenv("SSG_DB_PATH"); p != "" {
		return p
	}
	return Path("rules.db")
}

func FailClosed() bool {
	if os.Getenv("SSG_FAIL_OPEN") == "1" {
		return false
	}
	switch os.Getenv("SSG_FAIL_CLOSED") {
	case "1":
		return true
	case "0":
		return false
	}
	if exists(Path("fail-open")) {
		return false
	}
	if exists(Path("fail-closed")) {
		return true
	}
	return true
}

func RunningFromTestBinary() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	base := filepath.Base(exe)
	if base == ".test" || base == ".test.exe" {
		return true
	}
	if strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe") {
		return true
	}
	if strings.Contains(exe, "/go-build") {
		return true
	}
	return false
}

func SSGBinary() string {
	if b := os.Getenv("SSG_BIN"); b != "" {
		return b
	}
	if exe, err := os.Executable(); err == nil {
		if RunningFromTestBinary() {
			fmt.Fprintf(os.Stderr,
				"ssg: SSGBinary: refusing to return test binary %q as ssg path; using PATH fallback \"ssg\"\n", exe)
			return "ssg"
		}
		return exe
	}
	return "ssg"
}

var knownClientIDs = []string{
	"claude-code", "cursor", "grok", "grok-bot", "copilot", "codex",
	"antigravity", "pi", "aider", "opencode", "replit", "generic",
}

func KnownClientIDs() []string { return append([]string(nil), knownClientIDs...) }

func isKnownClientID(name string) bool {
	for _, id := range knownClientIDs {
		if id == name {
			return true
		}
	}
	return false
}

func ActiveAgentPath() string { return Path("active-agent.txt") }

func ReadActiveClientPin() string {
	raw, err := os.ReadFile(ActiveAgentPath())
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(raw))
	if name == "" || !isKnownClientID(name) {
		return ""
	}
	return name
}

func WriteActiveClientPin(name string) error {
	path := ActiveAgentPath()
	if name == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if !isKnownClientID(name) {
		return fmt.Errorf("Unknown adapter: %q", name)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(name+"\n"), 0o644)
}

var AgentDetectionEnvKeys = []string{
	"SSG_CLIENT",
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION",
	"CURSOR_AGENT",
	"CURSOR_AGENT_ID",
	"GROK_BOT",
	"GROK_BOT_SESSION",
	"GROK_HOOK_EVENT",
	"GROK_SESSION_ID",
	"ANTIGRAVITY_AGENT",
	"SSG_HOOK_EVENT",
}

func DetectClient() string {
	if c := os.Getenv("SSG_CLIENT"); c != "" {
		return c
	}
	if pin := ReadActiveClientPin(); pin != "" {
		return pin
	}
	return detectClientFromEnv()
}

type clientEnvSignal struct {
	client string
	keys   []string
	extra  func() bool
}

var clientEnvSignals = []clientEnvSignal{
	{client: "grok", keys: []string{"GROK_SESSION_ID", "GROK_HOOK_EVENT", "GROK_HOME"}},
	{client: "claude-code", keys: []string{"CLAUDECODE", "CLAUDE_CODE_VERSION", "CLAUDE_CODE_API_KEY", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_PROJECT_DIR", "CLAUDE_AGENT_SDK", "CLAUDE_COWORK_VERSION"}},
	{client: "antigravity", keys: []string{"ANTIGRAVITY_EDITOR_APP_ROOT", "ANTIGRAVITY_AGENT"}, extra: func() bool { return os.Getenv("CHROME_DESKTOP") == "antigravity.desktop" }},
	{client: "cursor", keys: []string{"CURSOR_SESSION_ID"}},
	{client: "windsurf", keys: []string{"WINDSURF_SESSION_ID"}},
	{client: "aider", keys: []string{"AIDER_SESSION_ID"}},
	{client: "copilot", keys: []string{"GITHUB_COPILOT_TOKEN"}},
	{client: "nemoclaw", keys: []string{"NEMOCLAW_AGENT", "NEMOCLAW_SANDBOX_NAME"}},
	{client: "replit", keys: []string{"REPL_ID", "REPLIT_DB_URL"}},
}

func envAnySet(keys ...string) bool {
	for _, k := range keys {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func detectClientFromEnv() string {
	for _, sig := range clientEnvSignals {
		if envAnySet(sig.keys...) || (sig.extra != nil && sig.extra()) {
			return sig.client
		}
	}
	return ""
}

func AskMode() string {
	if v := configValue("hook", "ask_mode"); v != "" {
		return v
	}
	return "native"
}

func AskFallback() string {
	if v := strings.TrimSpace(os.Getenv("SSG_ASK_FALLBACK")); v == "allow" || v == "deny" {
		return v
	}
	if v := configValue("hook", "ask_fallback"); v == "allow" || v == "deny" {
		return v
	}
	return "deny"
}

func TerminalGoverned() bool {
	switch strings.ToLower(strings.TrimSpace(configValue("terminal", "govern"))) {
	case "false", "0", "off", "no":
		return false
	default:
		return true
	}
}

func EnginePathReal() bool {
	switch strings.ToLower(strings.TrimSpace(configValue("engine", "path_real"))) {
	case "off", "false", "0", "no":
		return false
	default:
		return true
	}
}

func BuiltinOwnedEnabled() bool {
	for _, path := range []string{Path("config.toml"), filepath.Join(projectRoot(), ".sigmashake", "config.toml")} {
		switch strings.ToLower(strings.TrimSpace(configValueAt(path, "network", "builtin_owned"))) {
		case "false", "0", "off", "no":
			return false
		}
	}
	return true
}

var GuardrailsLevels = []string{"monitor", "minimal", "balanced", "strict", "lockdown"}

func GuardrailsLevel() string {
	v := strings.TrimSpace(os.Getenv("SSG_GUARDRAILS_LEVEL"))
	if v == "" {
		v = configValue("guardrails", "level")
	}
	for _, lvl := range GuardrailsLevels {
		if v == lvl {
			return v
		}
	}
	return "balanced"
}

func GlobalStoreEnabled() bool {
	enabled, _ := GlobalStoreStatus()
	return enabled
}

func GlobalStoreStatus() (enabled bool, complete bool) {
	path := configPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, os.IsNotExist(err)
	}
	doc, err := tomlzero.Parse(raw)
	if err != nil {
		return false, false
	}
	database, ok := doc.Root["database"].(map[string]any)
	if !ok {
		return false, doc.Root["database"] == nil
	}
	return globalStoreDatabaseStatus(database)
}

func globalStoreDatabaseStatus(database map[string]any) (enabled bool, complete bool) {
	if value, exists := database["global_store"]; exists {
		var valid bool
		enabled, valid = value.(bool)
		if !valid {
			return false, false
		}
	}
	if value, exists := database["global_db_path"]; exists {
		path, valid := value.(string)
		if !valid || strings.TrimSpace(path) == "" {
			return enabled, false
		}
	}
	if value, exists := database["global_priority_offset"]; exists {
		if _, valid := value.(int64); !valid {
			return enabled, false
		}
	}
	return enabled, true
}

func HookRuleWriteEnforcement() bool {
	switch os.Getenv("SSG_RULE_WRITE_ENFORCEMENT") {
	case "0":
		return false
	case "1":
		return true
	}
	return cachedRuleWriteEnforcement(configPath())
}

func UpdateAutoEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SSG_AUTO_UPDATE"))) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	return configValue("update", "auto") == "true"
}

func JevEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SSG_JEV_ASSIST"))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(configValue("jev", "enabled"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func DashboardSessionExpiry() bool {
	switch strings.ToLower(strings.TrimSpace(configValue("dashboard", "session_expiry"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func JevTimeout() time.Duration {
	if s := configValue("jev", "timeout_ms"); s != "" {
		if ms, err := strconv.Atoi(s); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 400 * time.Millisecond
}

func JevActionThreshold() float64 {
	if s := configValue("jev", "action_threshold"); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 && f <= 1.0 {
			return f
		}
	}
	return 0.70
}

func JevReviewThreshold() float64 {
	if s := configValue("jev", "review_threshold"); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 && f <= 1.0 {
			return f
		}
	}
	return 0.35
}

func AutoUpdateOKPath() string { return Path("auto-update-ok") }

func AutoUpdateOK() bool { return exists(AutoUpdateOKPath()) }

func AutoUpdateHoldPath() string { return Path("auto-update-hold") }

func AutoUpdateHold() bool { return exists(AutoUpdateHoldPath()) }

func AutoUpdateHoldVersion() string {
	raw, err := os.ReadFile(AutoUpdateHoldPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func UpdateConfiguredChannel() string {
	if configValue("update", "channel") == "unstable" {
		return "unstable"
	}
	return "stable"
}

func configPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return Path("config.toml")
	}
	return filepath.Join(projectRoot(), ".sigmashake", "config.toml")
}

func configValue(section, key string) string {
	return configValueAt(configPath(), section, key)
}

func configValueAt(path, section, key string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	return scanConfigValue(f, section, key)
}

const configScanBufSize = 4096

var configScanBufs = sync.Pool{New: func() any {
	b := make([]byte, configScanBufSize)
	return &b
}}

func scanConfigValue(f *os.File, section, key string) string {
	cur := ""
	bp := configScanBufs.Get().(*[]byte)
	defer configScanBufs.Put(bp)
	sc := bufio.NewScanner(f)
	sc.Buffer(*bp, bufio.MaxScanTokenSize)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, ok := configSectionHeader(line); ok {
			cur = name
			continue
		}
		if cur != section {
			continue
		}
		if val, ok := configLineValue(line, key); ok {
			return val
		}
	}
	return ""
}

func configSectionHeader(line string) (string, bool) {
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return strings.TrimSpace(line[1 : len(line)-1]), true
	}
	return "", false
}

func configLineValue(line, key string) (string, bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", false
	}
	if strings.TrimSpace(line[:eq]) != key {
		return "", false
	}
	val := line[eq+1:]
	if i := strings.IndexByte(val, '#'); i >= 0 {
		val = val[:i]
	}
	val = strings.TrimSpace(val)
	val = strings.Trim(val, `"'`)
	return val, true
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

func isHexLen(s string, lo, hi int) bool {
	if len(s) < lo || len(s) > hi {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
