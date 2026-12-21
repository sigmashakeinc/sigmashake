package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	autostartPlistLabel      = "com.sigmashake.daemon"
	autostartServiceName     = "sigmashake-daemon"
	autostartTaskName        = "SigmaShakeDaemon"
	autostartWindowsRunKey   = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	autostartWindowsRunValue = autostartTaskName
)

type autostartMechanism string

const (
	autostartMechLaunchd     autostartMechanism = "launchd"
	autostartMechSystemd     autostartMechanism = "systemd"
	autostartMechSchtasks    autostartMechanism = "schtasks"
	autostartMechRegistryRun autostartMechanism = "registry-run"
	autostartMechUnsupported autostartMechanism = "unsupported"
)

//goperf:ignore GP001 wire key order
type autostartResult struct {
	Enabled          bool               `json:"enabled"`
	Loaded           bool               `json:"loaded"`
	Running          bool               `json:"running"`
	UnitPath         string             `json:"unitPath"`
	Message          string             `json:"message"`
	Platform         string             `json:"platform"`
	Mechanism        autostartMechanism `json:"mechanism"`
	ReferencedBinary string             `json:"referencedBinary"`
	ResolvedBinary   string             `json:"resolvedBinary"`
	Drift            bool               `json:"drift"`
	Health           string             `json:"health"`
	envDrift         bool
	unclear          string
}

func autostartSupervisedProbe() (alive bool, unclear string) {
	state, detail := probeDaemonTri(false)
	switch state {
	case daemonProbeUp:
		return true, ""
	case daemonProbeUnclear:
		return false, detail
	}
	return false, ""
}

func autostartWithUnclear(msg, unclear string) string {
	if unclear == "" {
		return msg
	}
	return msg + " " + unclear
}

func autostartRepairNeeded(before autostartResult) bool {
	if !before.Enabled || before.Drift {
		return true
	}
	if before.unclear != "" {
		return false
	}
	return !before.Running
}

const autostartUsageText = "Usage: ssg autostart <enable|disable|repair|status>\n\n" +
	"  enable   Install + start the daemon as an OS-level auto-start service.\n" +
	"           macOS: ~/Library/LaunchAgents/com.sigmashake.daemon.plist (launchd)\n" +
	"           Linux: ~/.config/systemd/user/sigmashake-daemon.service (systemd user)\n" +
	"           Windows: HKCU ...\\CurrentVersion\\Run value SigmaShakeDaemon\n" +
	"                    (Task Scheduler /SC ONLOGON via SSG_AUTOSTART_MECHANISM=schtasks)\n\n" +
	"  disable  Stop + remove the auto-start service.\n\n" +
	"  repair   Re-install when the unit drifted (stale binary path) or stopped.\n\n" +
	"  status   Print enabled/loaded/running + health. Default if no subcommand.\n"

func autostartKnownSub(sub string) bool {
	switch sub {
	case "enable", "disable", "repair", "status":
		return true
	}
	return false
}

func autostartRunAction(action string, jsonOut bool) error {
	result := autostartDispatch(action)
	if jsonOut {
		b, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("autostart: %w", err)
		}
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stderr, "[ssg] %s autostart %s: %s\n", autostartStatusIcon(result), action, result.Message)
	}
	failing := result.Enabled && (action != "disable") && !result.Running
	if failing {
		osExit(1)
	}
	return nil
}

func autostartStatusIcon(result autostartResult) string {
	if result.Running {
		return "✓"
	}
	if result.Enabled {
		return "⚠"
	}
	return "○"
}

func newAutostartCmd() *cobra.Command {
	var jsonOut bool

	run := func(action string) error {
		return autostartRunAction(action, jsonOut)
	}

	cmd := &cobra.Command{
		Use:   "autostart [enable|disable|repair|status]",
		Short: "Install/remove the ssg daemon as an OS-level auto-start service",
		Long: "Install/remove/repair/status the ssg daemon as an OS-level auto-start service.\n\n" +
			"  enable   Install + start the daemon as an OS-level auto-start service.\n" +
			"           macOS: ~/Library/LaunchAgents/com.sigmashake.daemon.plist (launchd)\n" +
			"           Linux: ~/.config/systemd/user/sigmashake-daemon.service (systemd user)\n" +
			"           Windows: HKCU ...\\CurrentVersion\\Run value SigmaShakeDaemon\n" +
			"                    (Task Scheduler /SC ONLOGON via SSG_AUTOSTART_MECHANISM=schtasks)\n\n" +
			"  disable  Stop + remove the auto-start service.\n\n" +
			"  repair   Re-install when the unit drifted (stale binary path) or stopped.\n\n" +
			"  status   Print enabled/loaded/running + health. Default if no subcommand.",
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			sub := "status"
			if len(args) > 0 {
				sub = args[0]
			}
			if !autostartKnownSub(sub) {
				fmt.Fprint(os.Stderr, autostartUsageText)
				osExit(2)
				return nil
			}
			return run(sub)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	for _, s := range []struct{ name, short string }{
		{"enable", "Install + start the daemon as an OS-level auto-start service (idempotent)"},
		{"disable", "Stop + remove the auto-start service (idempotent)"},
		{"repair", "Re-install when the unit drifted (stale binary path) or stopped"},
		{"status", "Report installed/loaded/running + health"},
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
	return cmd
}

func autostartDispatch(action string) autostartResult {
	switch action {
	case "enable":
		return autostartEnable()
	case "disable":
		return autostartDisable()
	case "repair":
		return autostartRepair()
	default:
		return autostartStatus()
	}
}

func autostartDryRunEnvSet() bool {
	return os.Getenv("SSG_AUTOSTART_DRY_RUN") == "1"
}

func autostartDryRun() bool {
	return autostartDryRunEnvSet() || testing.Testing()
}

func autostartHome() string {
	return config.Home()
}

func autostartSSGBinary() string {
	if exe, err := os.Executable(); err == nil {
		if strings.HasSuffix(exe, "/ssg") || strings.HasSuffix(strings.ToLower(exe), "\\ssg.exe") {
			return exe
		}
	}
	if runtime.GOOS == "windows" {
		return autostartWindowsSSGBinary()
	}
	whichCmd := exec.Command("which", "ssg")
	winhide.Hide(whichCmd)
	out, err := whichCmd.Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			t := strings.TrimSpace(line)
			if t != "" {
				return t
			}
		}
	}
	return "/usr/local/bin/ssg"
}

func autostartIsValidWindowsLauncher(p string) bool {
	return strings.HasSuffix(strings.ToLower(p), ".exe") && autostartFileExists(p)
}

func autostartPickWindowsLauncher(candidates []string, exists func(string) bool) string {
	for _, c := range candidates {
		t := strings.TrimSpace(c)
		if t != "" && strings.HasSuffix(strings.ToLower(t), ".exe") && exists(t) {
			return t
		}
	}
	return ""
}

var osExecutable = os.Executable

var autostartCommand = exec.Command

func autostartWindowsSSGBinary() string {
	var candidates []string
	if exe, err := osExecutable(); err == nil {
		candidates = append(candidates, exe)
	}
	if envBin := os.Getenv("SSG_BIN"); envBin != "" {
		candidates = append(candidates, envBin)
	}
	whichCmd := autostartCommand("where", "ssg")
	winhide.Hide(whichCmd)
	if out, err := whichCmd.Output(); err == nil {
		candidates = append(candidates, strings.Split(string(out), "\n")...)
	}
	return autostartPickWindowsLauncher(candidates, autostartFileExists)
}

func autostartWindowsPreferredMechanism() autostartMechanism {
	if os.Getenv("SSG_AUTOSTART_MECHANISM") == "schtasks" {
		return autostartMechSchtasks
	}
	return autostartMechRegistryRun
}

func autostartResolvedLauncher(mech autostartMechanism) string {
	if mech == autostartMechSchtasks || mech == autostartMechRegistryRun {
		if w := autostartWindowsHookwSibling(autostartSSGBinary()); w != "" {
			return w
		}
		return autostartSSGBinary()
	}
	if mech == autostartMechUnsupported {
		return ""
	}
	return autostartSSGBinary()
}

var autostartExecStartRe = lazyRe(`(?m)^ExecStart=(.+)$`)
var autostartPlistArgRe = lazyRe(`(?s)<key>\s*ProgramArguments\s*</key>\s*<array>\s*<string>([^<]+)</string>`)
var autostartTaskRunRe = lazyRe(`(?i)Task To Run:\s*(.+)`)
var autostartDaemonArgRe = lazyRe(`(?i)\s+daemon\s*$`)

func autostartParseUnitBinary(content string, mech autostartMechanism) string {
	if content == "" {
		return ""
	}
	switch mech {
	case autostartMechSystemd:
		return autostartStripDaemonArg(strings.TrimSpace(autostartFirstCapture(autostartExecStartRe(), content)))
	case autostartMechLaunchd:
		return strings.TrimSpace(autostartFirstCapture(autostartPlistArgRe(), content))
	case autostartMechSchtasks:
		return autostartParseTaskRunLine(content)
	case autostartMechRegistryRun:
		return autostartStripDaemonArg(strings.TrimSpace(content))
	}
	return ""
}

func autostartFirstCapture(re *regexp.Regexp, content string) string {
	m := re.FindStringSubmatch(content)
	if len(m) < 2 || m[1] == "" {
		return ""
	}
	return m[1]
}

func autostartParseTaskRunLine(content string) string {
	for _, line := range strings.Split(content, "\n") {
		m := autostartTaskRunRe().FindStringSubmatch(line)
		if len(m) >= 2 && m[1] != "" {
			return autostartStripDaemonArg(strings.TrimSpace(m[1]))
		}
	}
	return ""
}

var autostartRegSzRe = lazyRe(`(?m)REG_SZ\s+(.+?)\s*$`)

func autostartParseRegRunData(regQueryOut string) string {
	if regQueryOut == "" {
		return ""
	}
	m := autostartRegSzRe().FindStringSubmatch(regQueryOut)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func autostartWindowsRunKeyEntry() string {
	q := autostartCommand("reg", "query", autostartWindowsRunKey, "/v", autostartWindowsRunValue)
	winhide.Hide(q)
	out, err := q.Output()
	if err != nil {
		return ""
	}
	text := string(out)
	if !strings.Contains(text, autostartWindowsRunValue) {
		return ""
	}
	return autostartParseRegRunData(text)
}

func autostartStripDaemonArg(cmd string) string {
	c := strings.TrimSpace(autostartDaemonArgRe().ReplaceAllString(cmd, ""))
	if (strings.HasPrefix(c, `"`) && strings.HasSuffix(c, `"`)) ||
		(strings.HasPrefix(c, "'") && strings.HasSuffix(c, "'")) {
		c = c[1 : len(c)-1]
	}
	return strings.TrimSpace(c)
}

func autostartFinalize(base autostartResult) autostartResult {
	referenced := base.ReferencedBinary
	resolved := autostartResolvedLauncher(base.Mechanism)
	brokenWinLauncher := autostartBrokenWinLauncher(base.Mechanism, referenced)
	binDrift := referenced != "" && (!autostartFileExists(referenced) || brokenWinLauncher)
	drift := base.Enabled && (binDrift || base.envDrift)
	health := autostartHealthOf(base, drift)
	base.Platform = autostartPlatformName()
	base.ReferencedBinary = referenced
	base.ResolvedBinary = resolved
	base.Drift = drift
	base.Health = health
	return base
}

func autostartBrokenWinLauncher(mech autostartMechanism, referenced string) bool {
	winMech := mech == autostartMechRegistryRun || mech == autostartMechSchtasks
	return winMech && referenced != "" &&
		!strings.HasSuffix(strings.ToLower(referenced), ".exe")
}

func autostartHealthOf(base autostartResult, drift bool) string {
	switch {
	case base.Mechanism == autostartMechUnsupported:
		return "unsupported"
	case !base.Enabled:
		return "disabled"
	case drift || !base.Running:
		return "degraded"
	default:
		return "healthy"
	}
}

func autostartPlatformName() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	default:
		return runtime.GOOS
	}
}

func autostartFileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func autostartMacosPlistPath() string {
	return filepath.Join(autostartHome(), "Library", "LaunchAgents", autostartPlistLabel+".plist")
}

func autostartMacosPlistContent(ssgPath, projectDir string) string {
	home := autostartHome()
	sigmashakeDir := filepath.Join(home, ".sigmashake")
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + autostartPlistLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + ssgPath + `</string>
    <string>daemon</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
    <key>Crashed</key>
    <true/>
  </dict>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>` + sigmashakeDir + `/launchd-daemon.log</string>
  <key>StandardErrorPath</key>
  <string>` + sigmashakeDir + `/launchd-daemon.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>` + home + `</string>
    <key>PATH</key>
    <string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
    <key>SSG_PROJECT_CWD</key>
    <string>` + projectDir + `</string>
  </dict>
</dict>
</plist>
`
}

var autostartPlistWorkingDirRe = lazyRe(`(?s)<key>\s*WorkingDirectory\s*</key>`)
var autostartPlistProjectCWDRe = lazyRe(`(?s)<key>\s*SSG_PROJECT_CWD\s*</key>\s*<string>([^<]*)</string>`)
var autostartPlistWorkspaceNSRe = lazyRe(`(?s)<key>\s*SSG_WORKSPACE_NS\s*</key>\s*<string>([^<]*)</string>`)

func autostartMacosPlistEnvDrift(content string) bool {
	if content == "" {
		return false
	}
	if autostartPlistWorkingDirRe().MatchString(content) {
		return true
	}
	cwdMatch := autostartPlistProjectCWDRe().FindStringSubmatch(content)
	if len(cwdMatch) < 2 || strings.TrimSpace(cwdMatch[1]) == "" {
		return true
	}
	if nsMatch := autostartPlistWorkspaceNSRe().FindStringSubmatch(content); len(nsMatch) >= 2 && nsMatch[1] != "" {
		if !strings.EqualFold(nsMatch[1], config.WorkspaceHashFor(cwdMatch[1])) {
			return true
		}
	}
	return false
}

func autostartRefused(unitPath string, mechanism autostartMechanism, err error) autostartResult {
	return autostartFinalize(autostartResult{UnitPath: unitPath, Mechanism: mechanism, Message: err.Error()})
}

func autostartMacosEnable() autostartResult {
	plistPath := autostartMacosPlistPath()
	if err := config.GuardAutostartWrite(plistPath); err != nil {
		return autostartRefused(plistPath, autostartMechLaunchd, err)
	}
	ssgPath := autostartSSGBinary()
	projectDir := config.ProjectRoot()
	_ = os.MkdirAll(filepath.Dir(plistPath), 0o755)
	_ = os.MkdirAll(filepath.Join(autostartHome(), ".sigmashake"), 0o755)
	if err := os.WriteFile(plistPath, []byte(autostartMacosPlistContent(ssgPath, projectDir)), 0o644); err != nil {
		return autostartFinalize(autostartResult{
			Enabled:          false,
			UnitPath:         plistPath,
			Mechanism:        autostartMechLaunchd,
			ReferencedBinary: ssgPath,
			Message:          "Failed to write " + plistPath + ": " + err.Error(),
		})
	}

	if autostartDryRun() {
		return autostartMacosStatus()
	}

	uid := os.Getuid()
	domain := fmt.Sprintf("gui/%d", uid)
	autostartRunQuiet("launchctl", "bootout", domain, plistPath)
	bootstrap := exec.Command("launchctl", "bootstrap", domain, plistPath)
	if err := bootstrap.Run(); err != nil {
		autostartRunQuiet("launchctl", "unload", "-w", plistPath)
		load := exec.Command("launchctl", "load", "-w", plistPath)
		if lerr := load.Run(); lerr != nil {
			return autostartFinalize(autostartResult{
				Enabled:          true,
				UnitPath:         plistPath,
				Mechanism:        autostartMechLaunchd,
				ReferencedBinary: ssgPath,
				Message: "Wrote " + plistPath + " but launchctl load failed: " + lerr.Error() +
					". Run manually: launchctl load -w \"" + plistPath + "\"",
			})
		}
	} else {
		autostartRunQuiet("launchctl", "enable", fmt.Sprintf("%s/%s", domain, autostartPlistLabel))
		autostartRunQuiet("launchctl", "kickstart", fmt.Sprintf("%s/%s", domain, autostartPlistLabel))
	}

	return autostartMacosStatus()
}

func autostartMacosDisable() autostartResult {
	plistPath := autostartMacosPlistPath()
	if err := config.GuardAutostartWrite(plistPath); err != nil {
		return autostartRefused(plistPath, autostartMechLaunchd, err)
	}
	if !autostartFileExists(plistPath) {
		return autostartFinalize(autostartResult{
			UnitPath:  plistPath,
			Mechanism: autostartMechLaunchd,
			Message:   "Already disabled (no plist).",
		})
	}
	if !autostartDryRun() {
		uid := os.Getuid()
		domain := fmt.Sprintf("gui/%d", uid)
		autostartRunQuiet("launchctl", "bootout", domain, plistPath)
		autostartRunQuiet("launchctl", "unload", "-w", plistPath)
	}
	_ = os.Remove(plistPath)
	return autostartFinalize(autostartResult{
		UnitPath:  plistPath,
		Mechanism: autostartMechLaunchd,
		Message:   "Disabled. Removed plist + unloaded from launchd.",
	})
}

func autostartMacosStatus() autostartResult {
	plistPath := autostartMacosPlistPath()
	enabled := autostartFileExists(plistPath)
	loaded := false
	running := false
	pid := ""
	referenced := ""
	envDrift := false
	if enabled {
		referenced, envDrift = autostartMacosReadPlistState(plistPath)
		if !autostartDryRun() {
			loaded, running, pid = autostartMacosLaunchctlState()
		}
	}
	supervisedNote := false
	unclear := ""
	if enabled && !running {
		var alive bool
		if alive, unclear = autostartSupervisedProbe(); alive {
			running = true
			supervisedNote = true
		}
	}
	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = autostartWithUnclear(autostartMacosPresentMessage(plistPath, loaded, running, pid, supervisedNote), unclear)
	}
	return autostartFinalize(autostartResult{
		Enabled:          enabled,
		Loaded:           loaded,
		Running:          running,
		UnitPath:         plistPath,
		Mechanism:        autostartMechLaunchd,
		ReferencedBinary: referenced,
		envDrift:         envDrift,
		unclear:          unclear,
		Message:          msg,
	})
}

func autostartMacosReadPlistState(plistPath string) (referenced string, envDrift bool) {
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return "", false
	}
	return autostartParseUnitBinary(string(data), autostartMechLaunchd), autostartMacosPlistEnvDrift(string(data))
}

func autostartMacosLaunchctlText() string {
	uid := os.Getuid()
	out, _ := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", uid, autostartPlistLabel)).Output()
	text := string(out)
	if strings.TrimSpace(text) != "" {
		return text
	}
	listOut, _ := exec.Command("launchctl", "list").Output()
	for _, line := range strings.Split(string(listOut), "\n") {
		if strings.Contains(line, autostartPlistLabel) {
			return line
		}
	}
	return text
}

func autostartMacosPidFromText(text string) string {
	if m := regexp.MustCompile(`pid\s*=\s*(\d+)`).FindStringSubmatch(text); m != nil {
		return m[1]
	}
	if m := regexp.MustCompile(`^(\d+)\s`).FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		return m[1]
	}
	return ""
}

func autostartMacosLaunchctlState() (loaded, running bool, pid string) {
	text := autostartMacosLaunchctlText()
	if len(strings.TrimSpace(text)) == 0 {
		return false, false, ""
	}
	pid = autostartMacosPidFromText(text)
	if pid != "" && pid != "-" && pid != "0" {
		return true, true, pid
	}
	return true, false, ""
}

func autostartMacosPresentMessage(plistPath string, loaded, running bool, pid string, supervisedNote bool) string {
	pidNote := ""
	if pid != "" {
		pidNote = fmt.Sprintf(" (pid %s)", pid)
	}
	if supervisedNote {
		pidNote = " (daemon socket)"
	}
	return fmt.Sprintf("Plist present at %s. Loaded=%t Running=%t%s.", plistPath, loaded, running, pidNote)
}

func autostartLinuxUnitPath() string {
	return filepath.Join(autostartHome(), ".config", "systemd", "user", autostartServiceName+".service")
}

func autostartLinuxUnitContent(ssgPath string) string {
	return `[Unit]
Description=SigmaShake Governance Daemon
After=network.target

[Service]
ExecStart=` + ssgPath + ` daemon
Restart=on-failure
RestartSec=10
StandardOutput=append:%h/.sigmashake/systemd-daemon.log
StandardError=append:%h/.sigmashake/systemd-daemon.log

[Install]
WantedBy=default.target
`
}

func autostartLinuxEnable() autostartResult {
	unitPath := autostartLinuxUnitPath()
	if err := config.GuardAutostartWrite(unitPath); err != nil {
		return autostartRefused(unitPath, autostartMechSystemd, err)
	}
	ssgPath := autostartSSGBinary()
	_ = os.MkdirAll(filepath.Dir(unitPath), 0o755)
	_ = os.MkdirAll(filepath.Join(autostartHome(), ".sigmashake"), 0o755)
	if err := os.WriteFile(unitPath, []byte(autostartLinuxUnitContent(ssgPath)), 0o644); err != nil {
		return autostartFinalize(autostartResult{
			Enabled:          false,
			UnitPath:         unitPath,
			Mechanism:        autostartMechSystemd,
			ReferencedBinary: ssgPath,
			Message:          "Failed to write " + unitPath + ": " + err.Error(),
		})
	}
	if autostartDryRun() {
		return autostartLinuxStatus()
	}
	if err := exec.Command("systemctl", "--user", "daemon-reload").Run(); err == nil {
		err = exec.Command("systemctl", "--user", "enable", "--now", autostartServiceName+".service").Run()
		if err != nil {
			return autostartFinalize(autostartResult{
				Enabled:          true,
				UnitPath:         unitPath,
				Mechanism:        autostartMechSystemd,
				ReferencedBinary: ssgPath,
				Message: "Wrote " + unitPath + " but systemctl failed: " + err.Error() +
					". The unit may still load on next login. To survive logout: sudo loginctl enable-linger $USER",
			})
		}
	} else {
		return autostartFinalize(autostartResult{
			Enabled:          true,
			UnitPath:         unitPath,
			Mechanism:        autostartMechSystemd,
			ReferencedBinary: ssgPath,
			Message: "Wrote " + unitPath + " but systemctl failed: " + err.Error() +
				". The unit may still load on next login. To survive logout: sudo loginctl enable-linger $USER",
		})
	}
	return autostartLinuxStatus()
}

func autostartLinuxDisable() autostartResult {
	unitPath := autostartLinuxUnitPath()
	if err := config.GuardAutostartWrite(unitPath); err != nil {
		return autostartRefused(unitPath, autostartMechSystemd, err)
	}
	if !autostartFileExists(unitPath) {
		return autostartFinalize(autostartResult{
			UnitPath:  unitPath,
			Mechanism: autostartMechSystemd,
			Message:   "Already disabled (no service unit).",
		})
	}
	if !autostartDryRun() {
		autostartRunQuiet("systemctl", "--user", "disable", "--now", autostartServiceName+".service")
	}
	_ = os.Remove(unitPath)
	if !autostartDryRun() {
		autostartRunQuiet("systemctl", "--user", "daemon-reload")
	}
	return autostartFinalize(autostartResult{
		UnitPath:  unitPath,
		Mechanism: autostartMechSystemd,
		Message:   "Disabled. Removed unit + systemctl daemon-reload.",
	})
}

func autostartLinuxStatus() autostartResult {
	unitPath := autostartLinuxUnitPath()
	enabled := autostartFileExists(unitPath)
	loaded := false
	running := false
	referenced := ""
	if enabled {
		if data, err := os.ReadFile(unitPath); err == nil {
			referenced = autostartParseUnitBinary(string(data), autostartMechSystemd)
		}
		if !autostartDryRun() {
			out, _ := exec.Command("systemctl", "--user", "is-active", autostartServiceName+".service").Output()
			loaded = true
			running = strings.TrimSpace(string(out)) == "active"
		}
	}
	supervised := false
	unclear := ""
	if enabled && !running {
		var alive bool
		if alive, unclear = autostartSupervisedProbe(); alive {
			running = true
			supervised = true
		}
	}
	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = fmt.Sprintf("Unit present at %s. Active=%t.", unitPath, running)
		if supervised {
			msg = fmt.Sprintf("Unit present at %s. Active=%t (daemon socket).", unitPath, running)
		}
		msg = autostartWithUnclear(msg, unclear)
	}
	return autostartFinalize(autostartResult{
		Enabled:          enabled,
		Loaded:           loaded,
		Running:          running,
		UnitPath:         unitPath,
		Mechanism:        autostartMechSystemd,
		ReferencedBinary: referenced,
		unclear:          unclear,
		Message:          msg,
	})
}

func autostartWindowsHookwSibling(ssgPath string) string {
	sibling := filepath.Join(filepath.Dir(ssgPath), "ssg-hookw.exe")
	if autostartFileExists(sibling) {
		return sibling
	}
	if envBin := os.Getenv("SSG_HOOKW_BIN"); envBin != "" && autostartFileExists(envBin) {
		return envBin
	}
	return ""
}

func autostartWindowsTaskRunArg(launcher string) string {
	return `"` + launcher + `" daemon`
}

func autostartWindowsEnable() autostartResult {
	launcher := autostartResolvedLauncher(autostartMechRegistryRun)
	runUnit := autostartWindowsRunKey + `\` + autostartWindowsRunValue
	if !autostartIsValidWindowsLauncher(launcher) {
		return autostartFinalize(autostartResult{
			Enabled:   false,
			UnitPath:  runUnit,
			Mechanism: autostartMechRegistryRun,
			Message: "Could not resolve ssg.exe for autostart (checked the running " +
				"executable, SSG_BIN, and PATH). Set SSG_BIN to the full path of ssg.exe " +
				"and retry: ssg autostart enable",
		})
	}
	if autostartDryRun() {
		return autostartWindowsStatus()
	}
	runData := autostartWindowsTaskRunArg(launcher)
	autostartRunQuiet("schtasks", "/Delete", "/TN", autostartTaskName, "/F")

	if autostartWindowsPreferredMechanism() == autostartMechSchtasks {
		create := exec.Command("schtasks",
			"/Create", "/TN", autostartTaskName, "/SC", "ONLOGON", "/F",
			"/TR", runData)
		winhide.Hide(create)
		out, err := create.CombinedOutput()
		if err == nil {
			autostartRunQuiet("schtasks", "/Run", "/TN", autostartTaskName)
			return autostartWindowsStatus()
		}
		schtasksErr := strings.TrimSpace(string(out))
		if schtasksErr == "" {
			schtasksErr = err.Error()
		}
		add := exec.Command("reg", "add", autostartWindowsRunKey, "/v", autostartWindowsRunValue,
			"/t", "REG_SZ", "/d", runData, "/f")
		winhide.Hide(add)
		if aout, aerr := add.CombinedOutput(); aerr != nil {
			regErr := strings.TrimSpace(string(aout))
			if regErr == "" {
				regErr = aerr.Error()
			}
			return autostartFinalize(autostartResult{
				Enabled:   false,
				UnitPath:  runUnit,
				Mechanism: autostartMechRegistryRun,
				Message:   "Task Scheduler denied (" + schtasksErr + ") and the HKCU Run fallback failed: " + regErr,
			})
		}
		return autostartWindowsStatus()
	}

	add := exec.Command("reg", "add", autostartWindowsRunKey, "/v", autostartWindowsRunValue,
		"/t", "REG_SZ", "/d", runData, "/f")
	winhide.Hide(add)
	if out, err := add.CombinedOutput(); err != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = err.Error()
		}
		return autostartFinalize(autostartResult{
			Enabled:   false,
			UnitPath:  runUnit,
			Mechanism: autostartMechRegistryRun,
			Message:   "HKCU Run registration failed: " + detail,
		})
	}
	return autostartWindowsStatus()
}

func autostartWindowsDisable() autostartResult {
	if !autostartDryRun() {
		autostartRunQuiet("schtasks", "/Delete", "/TN", autostartTaskName, "/F")
		autostartRunQuiet("reg", "delete", autostartWindowsRunKey, "/v", autostartWindowsRunValue, "/f")
	}
	return autostartFinalize(autostartResult{
		UnitPath:  autostartTaskName,
		Mechanism: autostartMechRegistryRun,
		Message:   "Disabled. Removed the HKCU Run value and Task Scheduler entry.",
	})
}

func autostartWindowsRunKeyStatus() (autostartResult, bool) {
	runData := autostartWindowsRunKeyEntry()
	if runData == "" {
		return autostartResult{}, false
	}
	return autostartFinalize(autostartResult{
		Enabled:          true,
		Loaded:           true,
		Running:          true,
		UnitPath:         autostartWindowsRunKey + `\` + autostartWindowsRunValue,
		Mechanism:        autostartMechRegistryRun,
		ReferencedBinary: autostartParseUnitBinary(runData, autostartMechRegistryRun),
		Message:          fmt.Sprintf("Registered to launch at login via the HKCU Run value %s.", autostartWindowsRunValue),
	}), true
}

func autostartWindowsSchtasksStatus() (autostartResult, bool) {
	q := autostartCommand("schtasks", "/Query", "/TN", autostartTaskName, "/V", "/FO", "LIST")
	winhide.Hide(q)
	out, _ := q.Output()
	text := string(out)
	if !strings.Contains(text, autostartTaskName) {
		return autostartResult{}, false
	}
	running := regexp.MustCompile(`(?i)Status:\s+Running`).MatchString(text)
	referenced := autostartParseUnitBinary(text, autostartMechSchtasks)
	supervised := false
	unclear := ""
	if !running {
		var alive bool
		if alive, unclear = autostartSupervisedProbe(); alive {
			running = true
			supervised = true
		}
	}
	broken := referenced != "" && !strings.HasSuffix(strings.ToLower(referenced), ".exe")
	var msg string
	switch {
	case broken:
		msg = fmt.Sprintf("Task %s present but points at a non-executable (%s); it will not launch at login. Run: ssg autostart repair", autostartTaskName, referenced)
	case supervised:
		msg = fmt.Sprintf("Task %s present. Running=%t (daemon socket).", autostartTaskName, running)
	default:
		msg = fmt.Sprintf("Task %s present. Running=%t.", autostartTaskName, running)
	}
	return autostartFinalize(autostartResult{
		Enabled:          true,
		Loaded:           true,
		Running:          running,
		UnitPath:         autostartTaskName,
		Mechanism:        autostartMechSchtasks,
		ReferencedBinary: referenced,
		unclear:          unclear,
		Message:          autostartWithUnclear(msg, unclear),
	}), true
}

func autostartWindowsStatus() autostartResult {
	preferSchtasks := autostartWindowsPreferredMechanism() == autostartMechSchtasks

	if !autostartDryRun() {
		if r, ok := autostartWindowsLiveStatus(preferSchtasks); ok {
			return r
		}
	}
	unit := autostartWindowsRunKey + `\` + autostartWindowsRunValue
	mech := autostartMechRegistryRun
	if preferSchtasks {
		unit = autostartTaskName
		mech = autostartMechSchtasks
	}
	return autostartFinalize(autostartResult{
		UnitPath:  unit,
		Mechanism: mech,
		Message:   "Not enabled. Run: ssg autostart enable",
	})
}

func autostartWindowsLiveStatus(preferSchtasks bool) (autostartResult, bool) {
	first, second := autostartWindowsRunKeyStatus, autostartWindowsSchtasksStatus
	if preferSchtasks {
		first, second = second, first
	}
	if r, ok := first(); ok {
		return r, true
	}
	return second()
}

type autostartSelfHealAction int

const (
	autostartSelfHealNoop autostartSelfHealAction = iota
	autostartSelfHealRepair
	autostartSelfHealLeaveInPlace
)

func autostartSelfHealDecide(runValueData, resolvedLauncher string) (action autostartSelfHealAction, oldLauncher, newLauncher, reason string) {
	if runValueData == "" {
		return autostartSelfHealNoop, "", "", ""
	}
	old := autostartParseUnitBinary(runValueData, autostartMechRegistryRun)
	if autostartIsValidWindowsLauncher(old) {
		return autostartSelfHealNoop, old, "", ""
	}
	if !autostartIsValidWindowsLauncher(resolvedLauncher) {
		reason = "could not resolve a valid ssg.exe/ssg-hookw.exe launcher (checked the running executable, SSG_BIN, and PATH) — set SSG_BIN and run `ssg autostart repair`"
		return autostartSelfHealLeaveInPlace, old, "", reason
	}
	return autostartSelfHealRepair, old, resolvedLauncher, ""
}

func autostartWindowsDaemonSelfHeal() {
	if autostartDryRun() {
		return
	}
	runValueData := autostartWindowsRunKeyEntry()
	resolvedLauncher := autostartResolvedLauncher(autostartMechRegistryRun)
	action, old, newLauncher, reason := autostartSelfHealDecide(runValueData, resolvedLauncher)
	switch action {
	case autostartSelfHealRepair:
		autostartWindowsEnable()
		fmt.Fprintf(os.Stderr, "daemon: autostart: repaired stale launcher %s -> %s\n", autostartSelfHealDisplay(old), newLauncher)
	case autostartSelfHealLeaveInPlace:
		fmt.Fprintf(os.Stderr, "daemon: autostart: stale launcher left in place — %s (was: %s)\n", reason, autostartSelfHealDisplay(old))
	case autostartSelfHealNoop:
	}
}

func autostartSelfHealDisplay(old string) string {
	if old == "" {
		return "(unparseable value)"
	}
	return old
}

var autostartSelfHealGOOS = runtime.GOOS

func autostartDaemonSelfHeal() {
	defer func() { _ = recover() }()
	if autostartSelfHealGOOS != "windows" {
		return
	}
	if os.Getenv("SSG_MAS") == "1" {
		return
	}
	autostartWindowsDaemonSelfHeal()
}

func autostartUnsupported() autostartResult {
	return autostartFinalize(autostartResult{
		UnitPath:  "",
		Mechanism: autostartMechUnsupported,
		Message: "Unsupported platform: " + autostartPlatformName() +
			". Manually start the daemon with: ssg daemon",
	})
}

func autostartStatus() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosStatus()
	case "linux":
		return autostartLinuxStatus()
	case "windows":
		return autostartWindowsStatus()
	}
	return autostartUnsupported()
}

func autostartEnable() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosEnable()
	case "linux":
		return autostartLinuxEnable()
	case "windows":
		return autostartWindowsEnable()
	}
	return autostartUnsupported()
}

func autostartDisable() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosDisable()
	case "linux":
		return autostartLinuxDisable()
	case "windows":
		return autostartWindowsDisable()
	}
	return autostartUnsupported()
}

func autostartRepair() autostartResult {
	before := autostartStatus()
	if before.Mechanism == autostartMechUnsupported {
		return before
	}
	if autostartRepairNeeded(before) {
		after := autostartEnable()
		switch {
		case !before.Enabled:
			after.Message = "Repair: installed (was not enabled). " + after.Message
		case before.envDrift:
			after.Message = "Repair: rewrote unit (stale WorkingDirectory/SSG_WORKSPACE_NS or missing SSG_PROJECT_CWD). " + after.Message
		case before.Drift:
			after.Message = "Repair: rewrote unit (referenced binary " + before.ReferencedBinary + " was missing). " + after.Message
		default:
			after.Message = "Repair: re-kicked stopped service. " + after.Message
		}
		return after
	}
	return before
}

func autostartRunQuiet(name string, args ...string) {
	c := exec.Command(name, args...)
	winhide.Hide(c)
	_ = c.Run()
}

var autostartStartDaemonHook = autostartSpawnDaemonNow

func autostartSpawnDaemonNow(ssgPath string) error {
	if autostartDryRun() {
		return nil
	}
	if ssgPath == "" {
		return fmt.Errorf("no ssg binary resolved to start")
	}
	sigmashakeDir := filepath.Join(autostartHome(), ".sigmashake")
	_ = os.MkdirAll(sigmashakeDir, 0o755)
	cmd := exec.Command(ssgPath, "daemon")
	winhide.Hide(cmd)
	cmd.Stdin = nil
	if logF, err := os.OpenFile(filepath.Join(sigmashakeDir, "daemon-autostart.log"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		cmd.Stdout = logF
		cmd.Stderr = logF
		defer logF.Close()
	}
	serveDetach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func doctorAutostartDriftCheck() doctorCheck {
	st := autostartStatus()
	if !st.Enabled {
		return doctorCheck{
			Name: "Autostart", Status: "skip", Detail: "Not installed",
			Fix: "Optional: run ssg autostart enable to start the daemon at login",
		}
	}
	if st.Drift {
		return doctorCheck{
			Name: "Autostart", Status: "warn",
			Detail: fmt.Sprintf("%s unit drifted (stale binary or environment)", st.Mechanism),
			Fix:    "Run: ssg autostart repair",
		}
	}
	return doctorCheck{Name: "Autostart", Status: "ok", Detail: fmt.Sprintf("%s unit healthy", st.Mechanism)}
}
