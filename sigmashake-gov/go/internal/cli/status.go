package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/protection"
	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Runtime status summary — config, hooks, rules, daemon, dashboard",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runStatus(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

type statusReport struct {
	Binary       statusItem        `json:"binary"`
	Config       statusItem        `json:"config"`
	Hook         statusItem        `json:"hook"`
	Rules        statusItem        `json:"rules"`
	Daemon       statusItem        `json:"daemon"`
	Dashboard    statusItem        `json:"dashboard"`
	Mode         string            `json:"mode"`
	InvalidRules int               `json:"invalid_rules"`
	Fingerprint  string            `json:"fingerprint"`
	Account      string            `json:"account"`
	Protection   protection.Report `json:"protection"`
	Hints        []string          `json:"hints,omitempty"`

	daemonUnclear bool
}

type statusItem struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func runStatus(jsonOut bool) error {
	rep := statusReport{Mode: "on"}
	var hints []string

	cwd, _ := os.Getwd()

	binItem, binHint := statusBinaryItem()
	rep.Binary = binItem
	if binHint != "" {
		hints = append(hints, binHint)
	}

	configPath := statusConfigFile(cwd)
	if configPath != "" {
		rep.Config = statusItem{OK: true, Detail: configPath}
	} else {
		rep.Config = statusItem{OK: false, Detail: "not initialized (run: ssg init)"}
		hints = append(hints, "Run: ssg init")
	}

	hookOK, hookDetail := checkHookWiringGo(cwd)
	rep.Hook = statusItem{OK: hookOK, Detail: hookDetail}
	if !hookOK {
		hints = append(hints, "Run: ssg init --client=claude-code (then restart your AI agent)")
	}

	ruleCount, ruleErr := countRules(cwd)
	if ruleErr != "" {
		rep.Rules = statusItem{OK: false, Detail: ruleErr}
	} else if ruleCount > 0 {
		rep.Rules = statusItem{OK: true, Detail: fmt.Sprintf("%d rules loaded", ruleCount)}
	} else {
		rep.Rules = statusItem{OK: false, Detail: "no rules found"}
		hints = append(hints, "Add rules to .sigmashake/rules/")
	}

	rep.InvalidRules = len(invalidRulesFor(cwd))

	dashOK, dashDetail := probeDashboard()
	rep.Dashboard = statusItem{OK: dashOK, Detail: dashDetail}

	daemonState, daemonDetail := probeDaemonTri(dashOK)
	rep.Daemon = statusItem{OK: daemonState == daemonProbeUp, Detail: daemonDetail}
	rep.daemonUnclear = daemonState == daemonProbeUnclear

	rep.Mode = readModeState()

	rep.Fingerprint = authMachineFingerprint()
	if st := authResolve(); st.Authenticated {
		rep.Account = "linked via " + st.Method
	} else {
		rep.Account = "not linked"
	}
	rep.Protection = statusProtectionReport(rep, ruleCount, ruleErr)

	rep.Hints = hints

	if jsonOut {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	printStatusHuman(rep, cwd, hints)
	return nil
}

func printStatusItems(rep statusReport) {
	printStatusLine("Binary", rep.Binary)
	printStatusLine("Config", rep.Config)
	printStatusLine("Hook", rep.Hook)
	printStatusLine("Rules", rep.Rules)
	if rep.InvalidRules > 0 {
		printStatusLine("Invalid", statusItem{OK: false, Detail: invalidRulesNote(rep.InvalidRules)})
	}
	printStatusLine("Daemon", rep.Daemon)
	printStatusLine("Dashboard", rep.Dashboard)
}

func printStatusHuman(rep statusReport, cwd string, hints []string) {
	fmt.Fprintf(os.Stdout, "ssg System Status\n\n")

	modeLabel := map[string]string{
		"on":    "SSG: ON",
		"soft":  "SSG: SOFT (block→ask, ask→log)",
		"audit": "SSG: AUDIT (log-only)",
		"off":   "SSG: OFF (kill switch engaged)",
	}[rep.Mode]
	if modeLabel == "" {
		modeLabel = "SSG: ON"
	}
	fmt.Fprintln(os.Stdout, modeLabel)
	fmt.Fprintf(os.Stdout, "Protection: %s - %s\n", rep.Protection.Label, rep.Protection.Title)
	if rep.Protection.State != protection.StateProtected {
		fmt.Fprintf(os.Stdout, "  Next: %s\n", rep.Protection.NextAction)
	}
	if rep.Mode != "on" {
		fmt.Fprintln(os.Stdout, "  Re-enable enforcement: ssg on")
	}
	fmt.Fprintln(os.Stdout)

	if projRoot := config.FindProjectRoot(cwd); projRoot != "" && projRoot != cwd {
		fmt.Fprintf(os.Stdout, "Working dir:  %s\n", cwd)
		fmt.Fprintf(os.Stdout, "Project root: %s\n", projRoot)
		fmt.Fprintln(os.Stdout, "  Tip: Your shell is in a subdirectory. Governance is loaded from the project root above.")
		fmt.Fprintln(os.Stdout)
	}

	printStatusItems(rep)

	fmt.Fprintf(os.Stdout, "%-12s %s\n", "Machine:", rep.Fingerprint)
	fmt.Fprintln(os.Stdout, "  Use this id if auto-link fails.")
	if rep.Account == "not linked" {
		fmt.Fprintf(os.Stdout, "%-12s %s — run: ssg fleet enroll\n", "Account:", rep.Account)
	} else {
		fmt.Fprintf(os.Stdout, "%-12s %s\n", "Account:", rep.Account)
	}

	if len(hints) > 0 {
		fmt.Fprintln(os.Stdout, "\nRecommendations:")
		for _, h := range hints {
			fmt.Fprintf(os.Stdout, "  - %s\n", h)
		}
	}
}

func statusBinaryItem() (statusItem, string) {
	if ssgPath, err := lookPath("ssg"); err == nil {
		return statusItem{OK: true, Detail: ssgPath}, ""
	}
	exe, err := executablePath()
	if err != nil || exe == "" {
		return statusItem{OK: false, Detail: "ssg not found on PATH"},
			"Add the directory of the ssg binary to PATH"
	}
	dir := filepath.Dir(exe)
	hint := fmt.Sprintf(`export PATH="%s:$PATH"`, dir)
	if runtime.GOOS == "windows" {
		hint = fmt.Sprintf("Add %s to PATH", dir)
	}
	return statusItem{OK: true, Detail: fmt.Sprintf("%s (not on PATH: %s)", exe, dir)}, hint
}

const statusUnclearNextAction = "The daemon socket is not shown to be the daemon of this user, so SSG starts no second daemon. " +
	"Run `ssg daemon --status` to see which process holds the socket."

func statusProtectionReport(rep statusReport, ruleCount int, ruleErr string) protection.Report {
	setupOverall := "ok"
	if !rep.Config.OK || !rep.Hook.OK || !rep.Rules.OK {
		setupOverall = "warn"
	}
	if ruleErr != "" {
		setupOverall = "fail"
	}

	activeAdapter := config.DetectClient()
	adapterHealthy := activeAdapter != "" && statusKnownClient(activeAdapter)
	daemonStatus := "stopped"
	if rep.Daemon.OK {
		daemonStatus = "running"
	}

	signals := protection.Signals{
		DaemonStatus:     daemonStatus,
		DashboardAlive:   rep.Dashboard.OK,
		Mode:             rep.Mode,
		ActiveAdapter:    activeAdapter,
		AdapterHealthy:   adapterHealthy,
		RulesTotal:       ruleCount,
		PendingApprovals: 0,
		SetupOverall:     setupOverall,
	}
	report := protection.Evaluate(signals)
	report.Signals.DashboardAlive = signals.DashboardAlive
	return statusUnclearAdvice(report, rep.daemonUnclear)
}

func statusUnclearAdvice(report protection.Report, unclear bool) protection.Report {
	if unclear && report.State == protection.StateOffline {
		report.NextAction = statusUnclearNextAction
	}
	return report
}

func statusKnownClient(id string) bool {
	for _, known := range config.KnownClientIDs() {
		if id == known {
			return true
		}
	}
	return false
}

func printStatusLine(label string, item statusItem) {
	mark := "✓"
	if !item.OK {
		mark = "✗"
	}
	fmt.Fprintf(os.Stdout, "%-12s %s %s\n", label+":", mark, item.Detail)
}

func findConfigFile(cwd string) string {
	dir := cwd
	for i := 0; i < 50; i++ {
		p := filepath.Join(dir, ".sigmashake", "config.toml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func statusDataHomeOverridden() bool {
	return statusResolve(config.Dir()) != statusResolve(filepath.Join(config.Home(), ".sigmashake"))
}

func statusConfigFile(cwd string) string {
	if !statusDataHomeOverridden() {
		return findConfigFile(cwd)
	}
	realDir := statusResolve(filepath.Join(config.Home(), ".sigmashake"))
	dir := cwd
	for i := 0; i < 50; i++ {
		if statusResolve(filepath.Join(dir, ".sigmashake")) != realDir {
			p := filepath.Join(dir, ".sigmashake", "config.toml")
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if p := config.Path("config.toml"); fileExistsStatus(p) {
		return p
	}
	return ""
}

func statusResolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func fileExistsStatus(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func checkHookWiringGo(cwd string) (bool, string) {
	hw := config.CheckHookWiring(cwd)
	switch {
	case hw.Global:
		return true, "~/.claude/settings.json — global"
	case hw.Project:
		return true, hw.ProjectFile
	case hw.ProjectLocal:
		return true, hw.ProjectLocalFile
	case hw.ProjectFile == "":
		return false, "no .claude/settings.json found — run: ssg init --client=claude-code"
	default:
		return false, "PreToolUse hook not registered in any settings layer — run: ssg init"
	}
}

func countRules(cwd string) (int, string) {
	dbPath := config.DBPath()
	database, err := db.Open(dbPath)
	if err == nil {
		defer database.Close()
		rules, err2 := database.ListRules(context.Background())
		if err2 == nil && len(rules) > 0 {
			return len(rules), ""
		}
	}

	rulesDir := findRulesDir(cwd)
	if rulesDir == "" {
		return 0, ""
	}
	rules, scanErr := rulesFromFiles(rulesDir)
	if scanErr != nil {
		return 0, fmt.Sprintf("error scanning rules: %v", scanErr)
	}
	return len(rules), ""
}

func findRulesDir(cwd string) string {
	dir := cwd
	for i := 0; i < 50; i++ {
		candidate := filepath.Join(dir, ".sigmashake", "rules")
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

type daemonMetricsProbe struct {
	Unclear  string
	Sock     string
	PID      int64
	UptimeMs int64
	Evals    int64
	Dialed   bool
	Answered bool
	Parsed   bool
}

func dialDaemonMetrics() daemonMetricsProbe {
	sock := config.ResolveDaemonSocket()
	conn, err := serveDialDaemon(sock, 2*time.Second)
	if err != nil {
		return daemonMetricsProbe{Unclear: dialUnclearReason(sock, err), Sock: sock}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := fmt.Fprintf(conn, `{"__cmd":"metrics"}`+"\n"); err != nil {
		return daemonMetricsProbe{Dialed: true}
	}
	line, _ := bufio.NewReader(conn).ReadBytes('\n')
	var snap map[string]any
	if json.Unmarshal(line, &snap) != nil {
		return daemonMetricsProbe{Dialed: true, Answered: true}
	}
	p := daemonMetricsProbe{Dialed: true, Answered: true, Parsed: true}
	if v, ok := snap["pid"].(float64); ok {
		p.PID = int64(v)
	}
	if v, ok := snap["uptime_ms"].(float64); ok {
		p.UptimeMs = int64(v)
	}
	if v, ok := snap["evals_total"].(float64); ok {
		p.Evals = int64(v)
	}
	return p
}

type daemonProbeState int

const (
	daemonProbeDown daemonProbeState = iota
	daemonProbeUp
	daemonProbeUnclear
)

func probeDaemon(dashboardAlive bool) (bool, string) {
	st, detail := probeDaemonTri(dashboardAlive)
	return st == daemonProbeUp, detail
}

func probeDaemonTri(dashboardAlive bool) (daemonProbeState, string) {
	p := dialDaemonMetrics()
	if !p.Dialed {
		if pid := readDaemonPID(); pid > 0 {
			if procAlive(pid) {
				return daemonProbeUp, fmt.Sprintf("Running (pid %d, no IPC)", pid)
			}
		}
		if p.Unclear != "" {
			return daemonProbeUnclear, daemonUnclearDetail(p)
		}
		return daemonProbeDown, daemonOfflineDetail(dashboardAlive)
	}
	if !p.Answered {
		return daemonProbeUp, "Running (no metrics)"
	}
	if !p.Parsed {
		return daemonProbeUp, "Running"
	}
	uptimeStr := fmtUptime(p.UptimeMs)
	return daemonProbeUp, fmt.Sprintf("Running (pid %d, uptime %s, evals %d)", p.PID, uptimeStr, p.Evals)
}

func daemonUnclearDetail(p daemonMetricsProbe) string {
	return fmt.Sprintf("Not reachable — not shown to be the daemon of this user (%s: %s). Do not start a second daemon; run: ssg daemon --status",
		p.Sock, p.Unclear)
}

func daemonOfflineDetail(dashboardAlive bool) string {
	if rec, ok := readDaemonSpawnStatus(); ok {
		switch {
		case rec.NotOurs:
			return fmt.Sprintf("Not reachable — %s (log: %s)", rec.SpawnError, rec.LogPath)
		case rec.WatchdogGaveUp:
			return fmt.Sprintf("Not running — ssg serve's watchdog tried %d times to restart it and gave up. Governance is OFF. Check the log (%s), then run: ssg daemon", rec.WatchdogAttempts, rec.LogPath)
		case rec.SpawnError != "":
			return fmt.Sprintf("Not running — ssg serve tried to auto-start it and the spawn failed: %s (log: %s)", rec.SpawnError, rec.LogPath)
		default:
			return fmt.Sprintf("Not running — ssg serve started it (pid %d) but it never answered. Check the log (%s), then run: ssg daemon", rec.PID, rec.LogPath)
		}
	}
	if dashboardAlive {
		return "Not running — the dashboard (ssg serve) is up but did not auto-start it. Run: ssg daemon"
	}
	return "Not running (start with: ssg serve)"
}

func probeDashboard() (bool, string) {
	port := serveDefaultPort
	if p, ok := serveOwnerRecordPort(); ok {
		port = p
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	client := &net.Dialer{Timeout: time.Second}
	conn, err := client.Dial("tcp", addr)
	if err != nil {
		return false, "Not running (start with: ssg serve)"
	}
	conn.Close()
	return true, "Running on http://" + addr
}

func readModeState() string {
	p := config.Path("mode-state.json")
	data, err := os.ReadFile(p)
	if err != nil {
		return "on"
	}
	var state struct {
		Mode string `json:"mode"`
	}
	if json.Unmarshal(data, &state) == nil && state.Mode != "" {
		return state.Mode
	}
	return "on"
}

func readDaemonPID() int {
	return readDaemonPIDAt(config.DaemonPIDPath())
}

func readDaemonPIDAt(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	first := strings.SplitN(strings.TrimSpace(string(data)), "\n", 2)[0]
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return 0
	}
	return pid
}

func procAlive(pid int) bool {
	return lifecycle.OwnerStillAlive(pid, "", "")
}

func fmtUptime(ms int64) string {
	switch {
	case ms >= 3_600_000:
		h := ms / 3_600_000
		m := (ms % 3_600_000) / 60_000
		return fmt.Sprintf("%dh%dm", h, m)
	case ms >= 60_000:
		return fmt.Sprintf("%dm", ms/60_000)
	default:
		return fmt.Sprintf("%ds", ms/1000)
	}
}

var executablePath = os.Executable

var lookPath = func(name string) (string, error) {
	return lookPathImpl(name)
}

func lookPathImpl(name string) (string, error) {
	exts := lookPathExts(name)
	paths := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range paths {
		for _, ext := range exts {
			candidate := filepath.Join(dir, name+ext)
			if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("%q: not found in PATH", name)
}

func lookPathExts(name string) []string {
	if runtime.GOOS != "windows" || filepath.Ext(name) != "" {
		return []string{""}
	}
	exts := strings.FieldsFunc(strings.ToLower(os.Getenv("PATHEXT")), func(r rune) bool { return r == ';' })
	if len(exts) == 0 {
		exts = []string{".com", ".exe", ".bat", ".cmd"}
	}
	return append(exts, "")
}
