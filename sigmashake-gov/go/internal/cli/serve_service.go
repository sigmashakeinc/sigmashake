package cli

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const serveServiceTaskName = "SigmaShakeSsgServe"

//goperf:ignore GP001 wire key order
type serveServiceResult struct {
	Enabled          bool   `json:"enabled"`
	Running          bool   `json:"running"`
	TaskEnabled      bool   `json:"taskEnabled"`
	TaskName         string `json:"taskName"`
	Message          string `json:"message"`
	Platform         string `json:"platform"`
	Mechanism        string `json:"mechanism"`
	ReferencedBinary string `json:"referencedBinary"`
	Consented        bool   `json:"consented"`
	Drift            bool   `json:"drift"`
	Health           string `json:"health"`
}

func newServeServiceCmd() *cobra.Command {
	var jsonOut bool

	run := func(action string) error {
		return serveServiceRun(action, jsonOut)
	}

	cmd := &cobra.Command{
		Use:   "serve-service [enable|disable|repair|status|quiesce|resume]",
		Short: "Install/remove a dedicated `ssg serve` background service that survives the Desktop app closing (opt-in)",
		Long: "Install/remove/repair/status a DEDICATED `ssg serve` OS background service —\n" +
			"distinct from `ssg autostart` (which runs `ssg daemon`, eval-only). This keeps the\n" +
			"full dashboard + eval daemon reachable even with no SigmaShake Desktop window open.\n\n" +
			"Windows: Task Scheduler entry SigmaShakeSsgServe (real clean-exit supervision via a\n" +
			"repeating trigger + IgnoreNew, not RestartOnFailure alone).\n" +
			"macOS: LaunchAgent com.sigmashake.ssg-serve (~/Library/LaunchAgents), RunAtLoad +\n" +
			"KeepAlive=true. The agent runs a standby wrapper that waits while another serve holds\n" +
			"the port and runs serve when the port is free, so there is no exit loop.\n" +
			"Linux is not yet supported — use `ssg autostart enable` for the eval-only daemon.\n\n" +
			"  enable   Explicitly opt in: install + start the service (idempotent). Never\n" +
			"           run automatically — this is the only action that can turn it on.\n\n" +
			"  disable  Stop + remove the service AND clear the recorded consent.\n\n" +
			"  repair   Re-install if drifted (stale binary path) or stopped — but ONLY when\n" +
			"           a prior `enable` was recorded; never silently turns the service on.\n\n" +
			"  status   Print enabled/running/consented + health. Default if no subcommand.\n\n" +
			"  quiesce  Disable the trigger THEN stop the running instance, so an installer\n" +
			"           can safely replace binaries without a mid-upgrade respawn. Does NOT\n" +
			"           clear consent — `resume` re-arms it afterward.\n\n" +
			"  resume   Re-enable the trigger + restart, but ONLY if consent is still on\n" +
			"           record (never re-arms a service the user turned off).",
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			sub := "status"
			if len(args) > 0 {
				sub = args[0]
			}
			switch sub {
			case "enable", "disable", "repair", "status", "quiesce", "resume":
				return run(sub)
			default:
				fmt.Fprint(os.Stderr, "Usage: ssg serve-service <enable|disable|repair|status|quiesce|resume>\n")
				osExit(2)
				return nil
			}
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	for _, s := range []struct{ name, short string }{
		{"enable", "Explicitly opt in: install + start the service (idempotent)"},
		{"disable", "Stop + remove the service AND clear the recorded consent"},
		{"repair", "Re-install if drifted/stopped — only when previously consented"},
		{"status", "Report enabled/running/consented + health"},
		{"quiesce", "Disable the trigger + stop the running instance (pre-upgrade)"},
		{"resume", "Re-enable the trigger + restart — only if consent is on record"},
	} {
		sub := s.name
		child := &cobra.Command{
			Use:   sub,
			Short: s.short,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return run(sub)
			},
		}
		child.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
		cmd.AddCommand(child)
	}
	cmd.AddCommand(newServeServiceSuperviseCmd())
	return cmd
}

func serveServiceRun(action string, jsonOut bool) error {
	result := serveServiceDispatch(action)
	if jsonOut {
		b, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("serve-service: %w", err)
		}
		fmt.Println(string(b))
	} else {
		icon := "○"
		if result.Running {
			icon = "✓"
		} else if result.Enabled {
			icon = "⚠"
		}
		fmt.Fprintf(os.Stderr, "[ssg] %s serve-service %s: %s\n", icon, action, result.Message)
	}
	failing := result.Enabled && (action != "disable") && result.Mechanism != "unsupported" && !result.Running
	if failing {
		osExit(1)
	}
	return nil
}

func serveServiceDispatch(action string) serveServiceResult {
	switch action {
	case "enable":
		return serveServiceEnable()
	case "disable":
		return serveServiceDisable()
	case "repair":
		return serveServiceRepair()
	case "quiesce":
		return serveServiceQuiesce()
	case "resume":
		return serveServiceResume()
	default:
		return serveServiceStatus()
	}
}

func serveServiceDryRunEnvSet() bool {
	return os.Getenv("SSG_SERVE_SERVICE_DRY_RUN") == "1"
}

func serveServiceDryRun() bool {
	return serveServiceDryRunEnvSet() || testing.Testing()
}

type serveServicePref struct {
	Enabled     bool   `json:"enabled"`
	ConsentedAt string `json:"consented_at,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
}

func serveServicePrefPath() string { return config.Path("serve-service-pref.json") }

func serveServiceReadPref() serveServicePref {
	raw, err := os.ReadFile(serveServicePrefPath())
	if err != nil {
		return serveServicePref{Enabled: false}
	}
	var parsed serveServicePref
	if json.Unmarshal(raw, &parsed) != nil {
		return serveServicePref{Enabled: false}
	}
	return parsed
}

func serveServiceRecordConsent(enabled bool) error {
	prev := serveServiceReadPref()
	p := serveServicePref{Enabled: enabled, UpdatedAt: time.Now().UnixMilli()}
	if enabled {
		if prev.ConsentedAt != "" {
			p.ConsentedAt = prev.ConsentedAt
		} else {
			p.ConsentedAt = time.Now().UTC().Format(time.RFC3339)
		}
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(serveServicePrefPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(serveServicePrefPath(), b, 0o600)
}

func serveServiceUnsupported() serveServiceResult {
	pref := serveServiceReadPref()
	return serveServiceResult{
		TaskName:  serveServiceTaskName,
		Mechanism: "unsupported",
		Platform:  autostartPlatformName(),
		Consented: pref.Enabled,
		Health:    "unsupported",
		Message: "Not implemented for this platform yet: " + autostartPlatformName() +
			". A dedicated `ssg serve` background service currently ships for Windows " +
			"(Task Scheduler) and macOS (launchd) only. Run `ssg serve` in a terminal, or " +
			"use `ssg autostart enable` for the eval-only daemon.",
	}
}

func serveServiceStatus() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsStatus()
	case "darwin":
		return serveServiceDarwinStatus()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceEnable() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsEnable()
	case "darwin":
		return serveServiceDarwinEnable()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceDisable() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsDisable()
	case "darwin":
		return serveServiceDarwinDisable()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceQuiesce() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsQuiesce()
	case "darwin":
		return serveServiceDarwinQuiesce()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceResume() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsResume()
	case "darwin":
		return serveServiceDarwinResume()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceRepair() serveServiceResult {
	switch runtime.GOOS {
	case "windows":
		return serveServiceWindowsRepair()
	case "darwin":
		return serveServiceDarwinRepair()
	default:
		return serveServiceUnsupported()
	}
}

func serveServiceWindowsLauncher() string {
	ssgPath := autostartSSGBinary()
	if w := autostartWindowsHookwSibling(ssgPath); w != "" {
		return w
	}
	return ssgPath
}

var serveServiceTaskRunRe = lazyRe(`(?i)Task To Run:\s*(.+)`)
var serveServiceStateRe = lazyRe(`(?i)Scheduled Task State:\s*(\S+)`)
var serveServiceArgRe = lazyRe(`(?i)\s+(?:serve-service\s+supervise\s+--\s+)?serve\s*$`)

var serveServiceWrapperArgRe = lazyRe(`(?i)\s+serve-service\s+supervise\s+--\s+serve\s*$`)

func serveServiceTaskRunsLegacyArgs(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if m := serveServiceTaskRunRe().FindStringSubmatch(line); len(m) >= 2 && strings.TrimSpace(m[1]) != "" {
			return !serveServiceWrapperArgRe().MatchString(strings.TrimSpace(m[1]))
		}
	}
	return false
}

func serveServiceStripServeArg(cmd string) string {
	c := strings.TrimSpace(serveServiceArgRe().ReplaceAllString(cmd, ""))
	if (strings.HasPrefix(c, `"`) && strings.HasSuffix(c, `"`)) ||
		(strings.HasPrefix(c, "'") && strings.HasSuffix(c, "'")) {
		c = c[1 : len(c)-1]
	}
	return strings.TrimSpace(c)
}

func serveServiceParseTaskBinary(content string) string {
	for _, line := range strings.Split(content, "\n") {
		if m := serveServiceTaskRunRe().FindStringSubmatch(line); len(m) >= 2 && m[1] != "" {
			return serveServiceStripServeArg(strings.TrimSpace(m[1]))
		}
	}
	return ""
}

func serveServiceNormPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	return strings.ToLower(strings.TrimRight(p, "/"))
}

func serveServiceLauncherDrift(referenced, expected string, exists func(string) bool) bool {
	if referenced == "" {
		return false
	}
	if !exists(referenced) {
		return true
	}
	if expected == "" {
		return false
	}
	return serveServiceNormPath(referenced) != serveServiceNormPath(expected)
}

var (
	serveServiceExpectedLauncher = serveServiceWindowsLauncher
	serveServiceInstalledSSG     = serveServiceWindowsInstalledSSG
)

func serveServiceWindowsInstalledSSG() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	var candidates []string
	if envBin := os.Getenv("SSG_BIN"); envBin != "" {
		candidates = append(candidates, envBin)
	}
	whichCmd := exec.Command("where", "ssg")
	winhide.Hide(whichCmd)
	if out, err := whichCmd.Output(); err == nil {
		candidates = append(candidates, strings.Split(string(out), "\n")...)
	}
	return autostartPickWindowsLauncher(candidates, autostartFileExists)
}

func serveServiceStrayConsoleDrift(referenced, installed string, exists func(string) bool) bool {
	referenced = strings.TrimSpace(referenced)
	if referenced == "" || installed == "" {
		return false
	}
	cut := strings.LastIndexAny(referenced, `\/`)
	if !strings.EqualFold(referenced[cut+1:], "ssg.exe") ||
		serveServiceNormPath(referenced) == serveServiceNormPath(installed) {
		return false
	}
	return !exists(referenced[:cut+1] + "ssg-hookw.exe")
}

func serveServiceParseTaskState(content string) bool {
	m := serveServiceStateRe().FindStringSubmatch(content)
	if len(m) < 2 {
		return true
	}
	return strings.EqualFold(m[1], "Enabled")
}

func serveServiceXMLEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

const serveServiceTaskXMLTemplate = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>SigmaShake dedicated &quot;ssg serve&quot; background service (opt-in; survives the Desktop app being closed; removed by ssg uninstall)</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <Repetition>
        <Interval>PT1M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`

func serveServiceTaskXML(launcher string) string {
	return fmt.Sprintf(serveServiceTaskXMLTemplate, serveServiceXMLEscape(launcher),
		serveServiceXMLEscape(strings.Join(serveServiceSuperviseLead, " ")))
}

func serveServiceEncodeUTF16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	buf := make([]byte, 0, 2+2*len(units))
	buf = append(buf, 0xFF, 0xFE)
	for _, u := range units {
		buf = append(buf, byte(u), byte(u>>8))
	}
	return buf
}

func serveServiceWriteTaskXML(launcher string) (path string, cleanup func(), err error) {
	data := serveServiceEncodeUTF16LE(serveServiceTaskXML(launcher))
	f, cErr := os.CreateTemp("", "sigmashake-serve-service-*.xml")
	if cErr != nil {
		return "", func() {}, cErr
	}
	path = f.Name()
	noop := func() {}
	if _, wErr := f.Write(data); wErr != nil {
		f.Close()
		os.Remove(path)
		return "", noop, wErr
	}
	if cErr := f.Close(); cErr != nil {
		os.Remove(path)
		return "", noop, cErr
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func serveServiceRunQuiet(name string, args ...string) {
	c := exec.Command(name, args...)
	winhide.Hide(c)
	_ = c.Run()
}

func serveServiceHealth(enabled, drift, taskEnabled, running bool) string {
	switch {
	case !enabled:
		return "disabled"
	case drift:
		return "degraded"
	case !taskEnabled:
		return "quiesced"
	case !running:
		return "degraded"
	}
	return "healthy"
}

func serveServiceWindowsQuery() (enabled, running, taskEnabled bool, referenced, text string) {
	taskEnabled = true
	q := exec.Command("schtasks", "/Query", "/TN", serveServiceTaskName, "/V", "/FO", "LIST")
	winhide.Hide(q)
	out, _ := q.Output()
	text = string(out)
	if strings.Contains(text, serveServiceTaskName) {
		enabled = true
		running = regexp.MustCompile(`(?i)Status:\s+Running`).MatchString(text)
		referenced = serveServiceParseTaskBinary(text)
		taskEnabled = serveServiceParseTaskState(text)
	}
	return
}

func serveServiceWindowsDrift(enabled bool, referenced, text string) bool {
	if !enabled {
		return false
	}
	expected := serveServiceExpectedLauncher()
	return serveServiceLauncherDrift(referenced, expected, autostartFileExists) ||
		serveServiceStrayConsoleDrift(referenced, serveServiceInstalledSSG(), autostartFileExists) ||
		serveServiceTaskRunsLegacyArgs(text)
}

func serveServiceWindowsMessage(enabled, running, taskEnabled, drift bool, referenced string) string {
	if !enabled {
		return "Not enabled. Run: ssg serve-service enable"
	}
	msg := fmt.Sprintf("Task %s present. Running=%t TaskEnabled=%t.", serveServiceTaskName, running, taskEnabled)
	if drift {
		msg += fmt.Sprintf(" Drift: the task runs %s, which differs from the task that enable writes (launcher or arguments). Run: ssg serve-service repair", referenced)
	}
	return msg
}

func serveServiceWindowsStatus() serveServiceResult {
	pref := serveServiceReadPref()
	enabled, running, taskEnabled, referenced, text := serveServiceWindowsQuery()
	drift := serveServiceWindowsDrift(enabled, referenced, text)
	return serveServiceResult{
		Enabled:          enabled,
		Running:          running,
		TaskEnabled:      taskEnabled,
		TaskName:         serveServiceTaskName,
		Mechanism:        "schtasks",
		Platform:         autostartPlatformName(),
		ReferencedBinary: referenced,
		Consented:        pref.Enabled,
		Drift:            drift,
		Health:           serveServiceHealth(enabled, drift, taskEnabled, running),
		Message:          serveServiceWindowsMessage(enabled, running, taskEnabled, drift, referenced),
	}
}

func serveServiceWindowsEnable() serveServiceResult {
	_ = serveServiceRecordConsent(true)

	if serveServiceDryRun() {
		return serveServiceWindowsStatus()
	}

	launcher := serveServiceWindowsLauncher()
	xmlPath, cleanup, xErr := serveServiceWriteTaskXML(launcher)
	if xErr != nil {
		r := serveServiceWindowsStatus()
		r.Message = "Failed to write Task Scheduler XML definition: " + xErr.Error()
		return r
	}
	defer cleanup()

	serveServiceRunQuiet("schtasks", "/Delete", "/TN", serveServiceTaskName, "/F")
	create := exec.Command("schtasks", "/Create", "/TN", serveServiceTaskName, "/XML", xmlPath, "/F")
	winhide.Hide(create)
	out, cErr := create.CombinedOutput()
	if cErr != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = "schtasks /Create /XML failed: " + cErr.Error()
		}
		r := serveServiceWindowsStatus()
		r.Message = "schtasks failed: " + detail
		return r
	}
	serveServiceRunQuiet("schtasks", "/Run", "/TN", serveServiceTaskName)
	return serveServiceWindowsStatus()
}

func serveServiceWindowsDisable() serveServiceResult {
	_ = serveServiceRecordConsent(false)
	if !serveServiceDryRun() {
		serveServiceRunQuiet("schtasks", "/End", "/TN", serveServiceTaskName)
		serveServiceRunQuiet("schtasks", "/Delete", "/TN", serveServiceTaskName, "/F")
	}
	r := serveServiceWindowsStatus()
	r.Message = "Disabled. Removed the " + serveServiceTaskName + " task."
	return r
}

func serveServiceWindowsQuiesce() serveServiceResult {
	if !serveServiceDryRun() {
		serveServiceRunQuiet("schtasks", "/Change", "/TN", serveServiceTaskName, "/DISABLE")
		serveServiceRunQuiet("schtasks", "/End", "/TN", serveServiceTaskName)
	}
	r := serveServiceWindowsStatus()
	r.Message = "Quiesced: trigger disabled and running instance stopped (safe to replace binaries). Resume with: ssg serve-service resume"
	return r
}

func serveServiceWindowsResume() serveServiceResult {
	pref := serveServiceReadPref()
	if !pref.Enabled {
		r := serveServiceWindowsStatus()
		r.Message = "Not resuming: no consent on record (never enabled, or explicitly disabled). Run: ssg serve-service enable"
		return r
	}
	if !serveServiceDryRun() {
		serveServiceRunQuiet("schtasks", "/Change", "/TN", serveServiceTaskName, "/ENABLE")
		serveServiceRunQuiet("schtasks", "/Run", "/TN", serveServiceTaskName)
	}
	r := serveServiceWindowsStatus()
	r.Message = "Resumed: trigger re-enabled and service restarted."
	return r
}

func serveServiceWindowsRepair() serveServiceResult {
	pref := serveServiceReadPref()
	if !pref.Enabled {
		r := serveServiceWindowsStatus()
		r.Message = "Not enabled (no prior consent recorded) — repair is a no-op. Run: ssg serve-service enable"
		return r
	}
	before := serveServiceWindowsStatus()
	needsRepair := !before.Enabled || before.Drift || (before.TaskEnabled && !before.Running)
	if needsRepair {
		after := serveServiceWindowsEnable()
		switch {
		case !before.Enabled:
			after.Message = "Repair: reinstalled (was not present despite prior consent). " + after.Message
		case before.Drift:
			after.Message = "Repair: rewrote task (referenced binary " + before.ReferencedBinary + " is missing or is not the installed launcher). " + after.Message
		default:
			after.Message = "Repair: re-kicked stopped service. " + after.Message
		}
		return after
	}
	return before
}

func serveServiceUninstallCleanup() (attempted, removed bool) {
	if runtime.GOOS == "darwin" {
		return serveServiceDarwinUninstallCleanup()
	}
	if runtime.GOOS != "windows" {
		return false, false
	}
	pref := serveServiceReadPref()
	hadConsent := pref.Enabled
	_ = serveServiceRecordConsent(false)
	if serveServiceDryRun() {
		return true, hadConsent
	}
	serveServiceRunQuiet("schtasks", "/End", "/TN", serveServiceTaskName)
	del := exec.Command("schtasks", "/Delete", "/TN", serveServiceTaskName, "/F")
	winhide.Hide(del)
	err := del.Run()
	return true, err == nil || hadConsent
}
