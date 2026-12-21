package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	autostartGateRuleID = "autostart-persistence-gate"

	autostartPlistLabel = "com.sigmashake.daemon"

	autostartServiceName = "sigmashake-daemon"

	autostartTaskName = "SigmaShakeDaemon"

	autostartWindowsRunKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

	autostartInputMaxRunes = 32768
)

type autostartMechanism = string

const (
	autostartMechanismLaunchd     autostartMechanism = "launchd"
	autostartMechanismSystemd     autostartMechanism = "systemd"
	autostartMechanismSchtasks    autostartMechanism = "schtasks"
	autostartMechanismRegistryRun autostartMechanism = "registry-run"
	autostartMechanismUnsupported autostartMechanism = "unsupported"
)

type autostartHealth = string

const (
	autostartHealthHealthy     autostartHealth = "healthy"
	autostartHealthDegraded    autostartHealth = "degraded"
	autostartHealthDisabled    autostartHealth = "disabled"
	autostartHealthUnsupported autostartHealth = "unsupported"
)

type autostartResult struct { //goperf:ignore GP001 wire key order
	Enabled          bool   `json:"enabled"`
	Loaded           bool   `json:"loaded"`
	Running          bool   `json:"running"`
	UnitPath         string `json:"unitPath"`
	Message          string `json:"message"`
	Platform         string `json:"platform"`
	Mechanism        string `json:"mechanism"`
	ReferencedBinary string `json:"referencedBinary"`
	ResolvedBinary   string `json:"resolvedBinary"`
	Drift            bool   `json:"drift"`
	Health           string `json:"health"`
	envDrift         bool
	failed           bool
	timedOut         bool
	unclear          bool
	unclearWhy       string
}

func autostartSupervisedProbe() (alive, unclear bool, why string) {
	alive, unclear, why = supervisedDaemonLiveness()
	return alive, unclear && !alive, why
}

func autostartMarkUnclear(res autostartResult, unclear bool, why string) autostartResult {
	res.unclear, res.unclearWhy = unclear, why
	return res
}

func autostartDryRun() bool {
	return os.Getenv("SSG_AUTOSTART_DRY_RUN") == "1"
}

var autostartLaunchctlExec = autostartLaunchctlExecReal

func autostartLaunchctlExecReal(args ...string) ([]byte, error) {
	if config.RunningFromTestBinary() {
		return nil, fmt.Errorf("autostart: refusing real launchctl exec (args=%v) from a go test binary; substitute autostartLaunchctlExec with a recording fake in tests", args)
	}
	cmd := exec.Command("launchctl", args...)
	winhide.Hide(cmd)
	return cmd.Output()
}

var autostartSystemctlRun = autostartSystemctlRunReal

func autostartSystemctlRunReal(args ...string) error {
	if testing.Testing() {
		return fmt.Errorf("autostart: refusing real systemctl --user %v under go test; substitute autostartSystemctlRun with a recording fake in tests", args)
	}
	return exec.Command("systemctl", append([]string{"--user"}, args...)...).Run()
}

func autostartHome() string {
	if h := homeFromEnv(); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "~"
}

func autostartSsgBinaryPath() string {
	if exe, err := os.Executable(); err == nil {
		base := filepath.Base(exe)
		if base == "ssg" || base == "ssg.exe" {
			return exe
		}
	}
	lookCmd := "which"
	if runtime.GOOS == "windows" {
		lookCmd = "where"
	}
	cmd := exec.Command(lookCmd, "ssg")
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err == nil {
		if line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]; line != "" {
			return strings.TrimSpace(line)
		}
	}
	return "/usr/local/bin/ssg"
}

func autostartResolvedLauncher(mechanism string) string {
	if mechanism == autostartMechanismUnsupported {
		return ""
	}
	if mechanism == autostartMechanismSchtasks || mechanism == autostartMechanismRegistryRun {
		ssg := autostartSsgBinaryPath()
		sibling := filepath.Join(filepath.Dir(ssg), "ssg-hookw.exe")
		if _, err := os.Stat(sibling); err == nil {
			return sibling
		}
		if envBin := os.Getenv("SSG_HOOKW_BIN"); envBin != "" {
			if _, err := os.Stat(envBin); err == nil {
				return envBin
			}
		}
		return ssg
	}
	return autostartSsgBinaryPath()
}

func autostartDriftHealth(enabled, running bool, ref string, envDrift bool, mechanism string) (drift bool, health string) {
	binDrift := false
	if enabled && ref != "" {
		if _, err := os.Stat(ref); os.IsNotExist(err) {
			binDrift = true
		}
	}
	drift = enabled && (binDrift || envDrift)
	switch {
	case mechanism == autostartMechanismUnsupported:
		health = autostartHealthUnsupported
	case !enabled:
		health = autostartHealthDisabled
	case drift || !running:
		health = autostartHealthDegraded
	default:
		health = autostartHealthHealthy
	}
	return drift, health
}

func autostartFinalize(base struct {
	enabled          bool
	loaded           bool
	running          bool
	unitPath         string
	message          string
	mechanism        string
	referencedBinary string
	envDrift         bool
}) autostartResult {
	ref := base.referencedBinary
	resolved := autostartResolvedLauncher(base.mechanism)

	drift, health := autostartDriftHealth(base.enabled, base.running, ref, base.envDrift, base.mechanism)

	return autostartResult{
		Enabled:          base.enabled,
		Loaded:           base.loaded,
		Running:          base.running,
		UnitPath:         base.unitPath,
		Message:          base.message,
		Platform:         runtime.GOOS,
		Mechanism:        base.mechanism,
		ReferencedBinary: ref,
		ResolvedBinary:   resolved,
		Drift:            drift,
		Health:           health,
		envDrift:         base.envDrift,
	}
}

func autostartParseUnitBinary(content, mechanism string) string {
	if content == "" {
		return ""
	}
	switch mechanism {
	case autostartMechanismSystemd:
		return autostartParseSystemdBinary(content)
	case autostartMechanismLaunchd:
		return autostartParseLaunchdBinary(content)
	case autostartMechanismSchtasks:
		return autostartParseSchtasksBinary(content)
	case autostartMechanismRegistryRun:
		return autostartStripDaemonArg(strings.TrimSpace(content))
	}
	return ""
}

func autostartParseSystemdBinary(content string) string {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "ExecStart=") {
			rest := strings.TrimSpace(line[len("ExecStart="):])
			return autostartStripDaemonArg(rest)
		}
	}
	return ""
}

func autostartParseLaunchdBinary(content string) string {
	idx := strings.Index(content, "ProgramArguments")
	if idx < 0 {
		return ""
	}
	after := content[idx:]
	strIdx := strings.Index(after, "<string>")
	if strIdx < 0 {
		return ""
	}
	after = after[strIdx+len("<string>"):]
	endIdx := strings.Index(after, "</string>")
	if endIdx < 0 {
		return ""
	}
	return strings.TrimSpace(after[:endIdx])
}

func autostartParseSchtasksBinary(content string) string {
	for _, line := range strings.Split(content, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "task to run:") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				return autostartStripDaemonArg(strings.TrimSpace(parts[1]))
			}
		}
	}
	return ""
}

func autostartStripDaemonArg(cmd string) string {
	lower := strings.ToLower(cmd)
	if strings.HasSuffix(lower, " daemon") {
		cmd = strings.TrimSpace(cmd[:len(cmd)-len(" daemon")])
	}
	if len(cmd) >= 2 {
		if (cmd[0] == '"' && cmd[len(cmd)-1] == '"') ||
			(cmd[0] == '\'' && cmd[len(cmd)-1] == '\'') {
			cmd = cmd[1 : len(cmd)-1]
		}
	}
	return strings.TrimSpace(cmd)
}

func autostartMacosPlistPath() string {
	return filepath.Join(autostartHome(), "Library", "LaunchAgents", autostartPlistLabel+".plist")
}

func autostartMacosPlistContent(ssgPath, projectDir string) string {
	home := autostartHome()
	sigmashakeDir := filepath.Join(home, ".sigmashake")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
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
  <string>%s/launchd-daemon.log</string>
  <key>StandardErrorPath</key>
  <string>%s/launchd-daemon.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>%s</string>
    <key>PATH</key>
    <string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
    <key>SSG_PROJECT_CWD</key>
    <string>%s</string>
  </dict>
</dict>
</plist>
`, autostartPlistLabel, ssgPath, sigmashakeDir, sigmashakeDir, home, projectDir)
}

func autostartMacosPlistDictString(content, key string) string {
	idx := strings.Index(content, "<key>"+key+"</key>")
	if idx < 0 {
		return ""
	}
	after := content[idx:]
	strIdx := strings.Index(after, "<string>")
	if strIdx < 0 {
		return ""
	}
	after = after[strIdx+len("<string>"):]
	endIdx := strings.Index(after, "</string>")
	if endIdx < 0 {
		return ""
	}
	return strings.TrimSpace(after[:endIdx])
}

func autostartWorkspaceHashFor(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:])[:12]
}

func autostartMacosPlistEnvDrift(content string) bool {
	if content == "" {
		return false
	}
	if strings.Contains(content, "<key>WorkingDirectory</key>") {
		return true
	}
	cwd := autostartMacosPlistDictString(content, "SSG_PROJECT_CWD")
	if strings.TrimSpace(cwd) == "" {
		return true
	}
	if ns := autostartMacosPlistDictString(content, "SSG_WORKSPACE_NS"); ns != "" {
		if !strings.EqualFold(ns, autostartWorkspaceHashFor(cwd)) {
			return true
		}
	}
	return false
}

func autostartMacosStatus() autostartResult {
	plistPath := autostartMacosPlistPath()
	enabled := false
	if _, err := os.Stat(plistPath); err == nil {
		enabled = true
	}
	loaded := false
	running := false
	ref := ""
	envDrift := false
	if enabled {
		ref, envDrift = autostartMacosPlistFacts(plistPath)
		loaded, running = autostartLaunchctlState()
	}

	supervisedNote, unclear, why := false, false, ""
	if enabled && !running {
		supervisedNote, unclear, why = autostartSupervisedProbe()
		running = supervisedNote
	}

	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = fmt.Sprintf("Plist present at %s. Loaded=%v Running=%v.", plistPath, loaded, running)
		if supervisedNote {
			msg = fmt.Sprintf("Plist present at %s. Loaded=%v Running=%v (daemon socket).", plistPath, loaded, running)
		}
	}
	return autostartMarkUnclear(autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		enabled:          enabled,
		loaded:           loaded,
		running:          running,
		unitPath:         plistPath,
		message:          msg,
		mechanism:        autostartMechanismLaunchd,
		referencedBinary: ref,
		envDrift:         envDrift,
	}), unclear, why)
}

func autostartMacosPlistFacts(plistPath string) (ref string, envDrift bool) {
	if data, err := os.ReadFile(plistPath); err == nil {
		ref = autostartParseUnitBinary(string(data), autostartMechanismLaunchd)
		envDrift = autostartMacosPlistEnvDrift(string(data))
	}
	return ref, envDrift
}

func autostartLaunchctlState() (loaded, running bool) {
	out, err := autostartLaunchctlExec("list")
	if err != nil || !strings.Contains(string(out), autostartPlistLabel) {
		return false, false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, autostartPlistLabel) {
			fields := strings.Fields(line)
			if len(fields) >= 1 && fields[0] != "-" && fields[0] != "0" {
				running = true
			}
			break
		}
	}
	return true, running
}

func autostartRefused(unitPath, mechanism string, err error) autostartResult {
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		unitPath:  unitPath,
		mechanism: mechanism,
		message:   err.Error(),
	})
}

func autostartMacosEnable() autostartResult {
	plistPath := autostartMacosPlistPath()
	if err := config.GuardAutostartWrite(plistPath); err != nil {
		return autostartRefused(plistPath, autostartMechanismLaunchd, err)
	}
	ssgPath := autostartSsgBinaryPath()
	projectDir := config.ProjectRoot()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  plistPath,
			mechanism: autostartMechanismLaunchd,
			message:   "Failed to create LaunchAgents dir: " + err.Error(),
		})
	}
	_ = os.MkdirAll(filepath.Join(autostartHome(), ".sigmashake"), 0o755)
	if err := os.WriteFile(plistPath, []byte(autostartMacosPlistContent(ssgPath, projectDir)), 0o644); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  plistPath,
			mechanism: autostartMechanismLaunchd,
			message:   "Failed to write plist: " + err.Error(),
		})
	}
	_, _ = autostartLaunchctlExec("bootout", fmt.Sprintf("gui/%d", os.Getuid()), plistPath)
	if _, err := autostartLaunchctlExec("bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), plistPath); err != nil {
		_, _ = autostartLaunchctlExec("unload", "-w", plistPath)
		if _, err2 := autostartLaunchctlExec("load", "-w", plistPath); err2 != nil {
			return autostartFinalize(struct {
				enabled          bool
				loaded           bool
				running          bool
				unitPath         string
				message          string
				mechanism        string
				referencedBinary string
				envDrift         bool
			}{
				enabled:          true,
				loaded:           false,
				running:          false,
				unitPath:         plistPath,
				mechanism:        autostartMechanismLaunchd,
				referencedBinary: ssgPath,
				message: fmt.Sprintf(
					"Wrote %s but launchctl load failed: %v. Run manually: launchctl load -w %q",
					plistPath, err2, plistPath),
			})
		}
	}
	_, _ = autostartLaunchctlExec("enable", fmt.Sprintf("gui/%d/%s", os.Getuid(), autostartPlistLabel))
	_, _ = autostartLaunchctlExec("kickstart", fmt.Sprintf("gui/%d/%s", os.Getuid(), autostartPlistLabel))
	return autostartMacosStatus()
}

func autostartMacosDisable() autostartResult {
	plistPath := autostartMacosPlistPath()
	if err := config.GuardAutostartWrite(plistPath); err != nil {
		return autostartRefused(plistPath, autostartMechanismLaunchd, err)
	}
	if _, err := os.Stat(plistPath); os.IsNotExist(err) {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  plistPath,
			mechanism: autostartMechanismLaunchd,
			message:   "Already disabled (no plist).",
		})
	}
	_, _ = autostartLaunchctlExec("bootout", fmt.Sprintf("gui/%d", os.Getuid()), plistPath)
	_, _ = autostartLaunchctlExec("unload", "-w", plistPath)
	_ = os.Remove(plistPath)
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		unitPath:  plistPath,
		mechanism: autostartMechanismLaunchd,
		message:   "Disabled. Removed plist + unloaded from launchd.",
	})
}

func autostartLinuxUnitPath() string {
	return filepath.Join(autostartHome(), ".config", "systemd", "user", autostartServiceName+".service")
}

func autostartLinuxUnitContent(ssgPath string) string {
	return fmt.Sprintf(`[Unit]
Description=SigmaShake Governance Daemon
After=network.target

[Service]
ExecStart=%s daemon
Restart=on-failure
RestartSec=10
StandardOutput=append:%%h/.sigmashake/systemd-daemon.log
StandardError=append:%%h/.sigmashake/systemd-daemon.log

[Install]
WantedBy=default.target
`, ssgPath)
}

func autostartLinuxStatus() autostartResult {
	unitPath := autostartLinuxUnitPath()
	enabled := false
	if _, err := os.Stat(unitPath); err == nil {
		enabled = true
	}
	loaded := false
	running := false
	ref := ""
	if enabled {
		if data, err := os.ReadFile(unitPath); err == nil {
			ref = autostartParseUnitBinary(string(data), autostartMechanismSystemd)
		}
		out, err := exec.Command("systemctl", "--user", "is-active", autostartServiceName+".service").Output()
		if err == nil {
			loaded = true
			running = strings.TrimSpace(string(out)) == "active"
		} else {
			loaded = false
		}
	}
	supervisedNote, unclear, why := false, false, ""
	if enabled && !running {
		supervisedNote, unclear, why = autostartSupervisedProbe()
		running = supervisedNote
	}
	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = fmt.Sprintf("Unit present at %s. Active=%v.", unitPath, running)
		if supervisedNote {
			msg = fmt.Sprintf("Unit present at %s. Active=%v (daemon socket).", unitPath, running)
		}
	}
	return autostartMarkUnclear(autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		enabled:          enabled,
		loaded:           loaded,
		running:          running,
		unitPath:         unitPath,
		message:          msg,
		mechanism:        autostartMechanismSystemd,
		referencedBinary: ref,
	}), unclear, why)
}

func autostartLinuxEnable() autostartResult {
	unitPath := autostartLinuxUnitPath()
	if err := config.GuardAutostartWrite(unitPath); err != nil {
		return autostartRefused(unitPath, autostartMechanismSystemd, err)
	}
	ssgPath := autostartSsgBinaryPath()
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  unitPath,
			mechanism: autostartMechanismSystemd,
			message:   "Failed to create systemd unit dir: " + err.Error(),
		})
	}
	_ = os.MkdirAll(filepath.Join(autostartHome(), ".sigmashake"), 0o755)
	if err := os.WriteFile(unitPath, []byte(autostartLinuxUnitContent(ssgPath)), 0o644); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  unitPath,
			mechanism: autostartMechanismSystemd,
			message:   "Failed to write unit file: " + err.Error(),
		})
	}
	if autostartDryRun() {
		return autostartLinuxStatus()
	}
	_ = autostartSystemctlRun("daemon-reload")
	if err := autostartSystemctlRun("enable", "--now", autostartServiceName+".service"); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			enabled:          true,
			loaded:           false,
			running:          false,
			unitPath:         unitPath,
			mechanism:        autostartMechanismSystemd,
			referencedBinary: ssgPath,
			message: fmt.Sprintf(
				"Wrote %s but systemctl failed: %v. The unit may load on next login. To survive logout: sudo loginctl enable-linger $USER",
				unitPath, err),
		})
	}
	return autostartLinuxStatus()
}

func autostartLinuxDisable() autostartResult {
	unitPath := autostartLinuxUnitPath()
	if err := config.GuardAutostartWrite(unitPath); err != nil {
		return autostartRefused(unitPath, autostartMechanismSystemd, err)
	}
	if _, err := os.Stat(unitPath); os.IsNotExist(err) {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  unitPath,
			mechanism: autostartMechanismSystemd,
			message:   "Already disabled (no service unit).",
		})
	}
	if !autostartDryRun() {
		_ = autostartSystemctlRun("disable", "--now", autostartServiceName+".service")
	}
	_ = os.Remove(unitPath)
	if !autostartDryRun() {
		_ = autostartSystemctlRun("daemon-reload")
	}
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		unitPath:  unitPath,
		mechanism: autostartMechanismSystemd,
		message:   "Disabled. Removed unit + systemctl daemon-reload.",
	})
}

func autostartWindowsStatus() autostartResult {
	if res, ok := autostartWindowsTaskStatus(); ok {
		return res
	}
	if res, ok := autostartWindowsRegistryStatus(); ok {
		return res
	}
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		unitPath:  autostartTaskName,
		mechanism: autostartMechanismSchtasks,
		message:   "Not enabled. Run: ssg autostart enable",
	})
}

func autostartWindowsTaskStatus() (autostartResult, bool) {
	queryCmd := exec.Command("schtasks", "/Query", "/TN", autostartTaskName, "/V", "/FO", "LIST")
	winhide.Hide(queryCmd)
	out, err := queryCmd.Output()
	if err != nil || !strings.Contains(string(out), autostartTaskName) {
		return autostartResult{}, false
	}
	content := string(out)
	running := autostartSchtasksRunning(content)
	msg := fmt.Sprintf("Task %s present. Running=%v.", autostartTaskName, running)
	unclear, why := false, ""
	if !running {
		var alive bool
		alive, unclear, why = autostartSupervisedProbe()
		if alive {
			running = true
			msg = fmt.Sprintf("Task %s present. Running=%v (daemon socket).", autostartTaskName, running)
		}
	}
	return autostartMarkUnclear(autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		enabled:          true,
		loaded:           true,
		running:          running,
		unitPath:         autostartTaskName,
		mechanism:        autostartMechanismSchtasks,
		referencedBinary: autostartParseUnitBinary(content, autostartMechanismSchtasks),
		message:          msg,
	}), unclear, why), true
}

func autostartSchtasksRunning(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(strings.ToLower(line), "status:") && strings.Contains(strings.ToLower(line), "running") {
			return true
		}
	}
	return false
}

func autostartWindowsRegistryStatus() (autostartResult, bool) {
	regQueryCmd := exec.Command("reg", "query", autostartWindowsRunKey, "/v", autostartTaskName)
	winhide.Hide(regQueryCmd)
	regOut, regErr := regQueryCmd.Output()
	if regErr != nil || !strings.Contains(string(regOut), autostartTaskName) {
		return autostartResult{}, false
	}
	runData := autostartParseRegRunData(string(regOut))
	if runData == "" {
		return autostartResult{}, false
	}
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		enabled:          true,
		loaded:           true,
		running:          true,
		unitPath:         autostartWindowsRunKey + `\` + autostartTaskName,
		mechanism:        autostartMechanismRegistryRun,
		referencedBinary: autostartParseUnitBinary(runData, autostartMechanismRegistryRun),
		message: fmt.Sprintf(
			"Registered to launch at login via the HKCU Run value %s (Task Scheduler is unavailable for this account).",
			autostartTaskName),
	}), true
}

func autostartWindowsEnable() autostartResult {
	if testing.Testing() {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  autostartWindowsRunKey + `\` + autostartTaskName,
			mechanism: autostartMechanismRegistryRun,
			message:   "schtasks/reg mutation suppressed under go test",
		})
	}
	ssgPath := autostartSsgBinaryPath()
	launcher := ssgPath
	sibling := filepath.Join(filepath.Dir(ssgPath), "ssg-hookw.exe")
	if _, err := os.Stat(sibling); err == nil {
		launcher = sibling
	}
	deleteCmd := exec.Command("schtasks", "/Delete", "/TN", autostartTaskName, "/F")
	winhide.Hide(deleteCmd)
	_ = deleteCmd.Run()
	trArg := `"` + launcher + `" daemon`
	createCmd := exec.Command("schtasks", "/Create", "/TN", autostartTaskName, "/SC", "ONLOGON", "/F", "/TR", trArg)
	winhide.Hide(createCmd)
	if err := createCmd.Run(); err == nil {
		runCmd := exec.Command("schtasks", "/Run", "/TN", autostartTaskName)
		winhide.Hide(runCmd)
		_ = runCmd.Run()
		return autostartWindowsStatus()
	}
	regAddCmd := exec.Command("reg", "add", autostartWindowsRunKey, "/v", autostartTaskName, "/t", "REG_SZ", "/d", trArg, "/f")
	winhide.Hide(regAddCmd)
	if err := regAddCmd.Run(); err != nil {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  autostartWindowsRunKey + `\` + autostartTaskName,
			mechanism: autostartMechanismRegistryRun,
			message:   "Task Scheduler denied and the HKCU Run fallback also failed: " + err.Error(),
		})
	}
	return autostartWindowsStatus()
}

func autostartWindowsDisable() autostartResult {
	if testing.Testing() {
		return autostartFinalize(struct {
			enabled          bool
			loaded           bool
			running          bool
			unitPath         string
			message          string
			mechanism        string
			referencedBinary string
			envDrift         bool
		}{
			unitPath:  autostartTaskName,
			mechanism: autostartMechanismSchtasks,
			message:   "Disabled. Removed the Task Scheduler entry and HKCU Run fallback.",
		})
	}
	deleteCmd := exec.Command("schtasks", "/Delete", "/TN", autostartTaskName, "/F")
	winhide.Hide(deleteCmd)
	_ = deleteCmd.Run()
	regDeleteCmd := exec.Command("reg", "delete", autostartWindowsRunKey, "/v", autostartTaskName, "/f")
	winhide.Hide(regDeleteCmd)
	_ = regDeleteCmd.Run()
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		unitPath:  autostartTaskName,
		mechanism: autostartMechanismSchtasks,
		message:   "Disabled. Removed the Task Scheduler entry and HKCU Run fallback.",
	})
}

func autostartParseRegRunData(regQueryOut string) string {
	for _, line := range strings.Split(regQueryOut, "\n") {
		idx := strings.Index(strings.ToUpper(line), "REG_SZ")
		if idx < 0 {
			continue
		}
		data := strings.TrimSpace(line[idx+len("REG_SZ"):])
		if data != "" {
			return data
		}
	}
	return ""
}

func autostartUnsupported() autostartResult {
	return autostartFinalize(struct {
		enabled          bool
		loaded           bool
		running          bool
		unitPath         string
		message          string
		mechanism        string
		referencedBinary string
		envDrift         bool
	}{
		mechanism: autostartMechanismUnsupported,
		message:   fmt.Sprintf("Unsupported platform: %s. Manually start the daemon with: ssg daemon", runtime.GOOS),
	})
}

var autostartRunCtx = autostartRunCtxReal

func autostartRunCtxReal(ctx context.Context, name string, args ...string) (string, error) {
	if config.RunningFromTestBinary() {
		return "", fmt.Errorf("autostart: refusing real %s exec from a go test binary; substitute autostartRunCtx with a fake in tests", name)
	}
	return autostartExecCtx(ctx, name, args...)
}

const autostartExecWaitDelay = 500 * time.Millisecond

func autostartExecCtx(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = autostartExecWaitDelay
	winhide.Hide(cmd)
	out, err := cmd.Output()
	return string(out), err
}

const autostartCtxFileCap = 64 << 10

func autostartSupervisedCtx(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	done := make(chan bool, 1)
	go func() { done <- supervisedDaemonAlive() }()
	select {
	case alive := <-done:
		return alive
	case <-ctx.Done():
		return false
	}
}

func autostartResultCtx(enabled, loaded, running, failed bool, unitPath, msg, mechanism, ref string, envDrift bool) autostartResult {
	drift, health := autostartDriftHealth(enabled, running, ref, envDrift, mechanism)
	return autostartResult{
		Enabled: enabled, Loaded: loaded, Running: running, UnitPath: unitPath,
		Message: msg, Platform: factoryGOOS, Mechanism: mechanism,
		ReferencedBinary: ref, Drift: drift, Health: health,
		envDrift: envDrift, failed: failed,
	}
}

func autostartStatusCtx(ctx context.Context) autostartResult {
	var res autostartResult
	switch factoryGOOS {
	case "darwin":
		res = autostartMacosStatusCtx(ctx)
	case "linux":
		res = autostartLinuxStatusCtx(ctx)
	case "windows":
		res = autostartWindowsStatusCtx(ctx)
	default:
		res = autostartUnsupported()
	}
	if ctx.Err() != nil {
		res.timedOut = true
		res.Message = "autostart status timed out"
	}
	return res
}

func autostartLinuxStatusCtx(ctx context.Context) autostartResult {
	unitPath := autostartLinuxUnitPath()
	_, statErr := os.Stat(unitPath)
	enabled := statErr == nil
	loaded, running, failed := false, false, false
	ref := ""
	if enabled {
		if data, err := factoryReadCapped(unitPath, autostartCtxFileCap); err == nil {
			ref = autostartParseUnitBinary(string(data), autostartMechanismSystemd)
		}
		out, err := autostartRunCtx(ctx, "systemctl", "--user", "is-active", autostartServiceName+".service")
		state := strings.TrimSpace(out)
		loaded = err == nil
		running = state == "active"
		failed = state == "failed"
	}
	supervised := false
	if enabled && !running && !failed && autostartSupervisedCtx(ctx) {
		running, supervised = true, true
	}
	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = fmt.Sprintf("Unit present at %s. Active=%v.", unitPath, running)
		if supervised {
			msg = fmt.Sprintf("Unit present at %s. Active=%v (daemon socket).", unitPath, running)
		}
	}
	return autostartResultCtx(enabled, loaded, running, failed, unitPath, msg, autostartMechanismSystemd, ref, false)
}

func autostartMacosStatusCtx(ctx context.Context) autostartResult {
	plistPath := autostartMacosPlistPath()
	_, statErr := os.Stat(plistPath)
	enabled := statErr == nil
	loaded, running, failed, envDrift := false, false, false, false
	ref := ""
	if enabled {
		if data, err := factoryReadCapped(plistPath, autostartCtxFileCap); err == nil {
			ref = autostartParseUnitBinary(string(data), autostartMechanismLaunchd)
			envDrift = autostartMacosPlistEnvDrift(string(data))
		}
		out, err := autostartRunCtx(ctx, "launchctl", "print", "gui/"+strconv.Itoa(os.Getuid())+"/"+autostartPlistLabel)
		if err == nil {
			loaded = true
			running, failed = autostartParseLaunchctlPrint(out)
		}
	}
	supervised := false
	if enabled && !running && !failed && autostartSupervisedCtx(ctx) {
		running, supervised = true, true
	}
	msg := "Not enabled. Run: ssg autostart enable"
	if enabled {
		msg = fmt.Sprintf("Plist present at %s. Loaded=%v Running=%v.", plistPath, loaded, running)
		if supervised {
			msg = fmt.Sprintf("Plist present at %s. Loaded=%v Running=%v (daemon socket).", plistPath, loaded, running)
		}
	}
	return autostartResultCtx(enabled, loaded, running, failed, plistPath, msg, autostartMechanismLaunchd, ref, envDrift)
}

func autostartParseLaunchctlPrint(out string) (running, failed bool) {
	exitNonZero := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "state = running":
			running = true
		case strings.HasPrefix(line, "pid = "):
			if pid, err := strconv.Atoi(strings.TrimPrefix(line, "pid = ")); err == nil && pid > 0 {
				running = true
			}
		case strings.HasPrefix(line, "last exit code = "):
			if code, err := strconv.Atoi(strings.TrimPrefix(line, "last exit code = ")); err == nil && code != 0 {
				exitNonZero = true
			}
		}
	}
	return running, !running && exitNonZero
}

func autostartWindowsStatusCtx(ctx context.Context) autostartResult {
	out, err := autostartRunCtx(ctx, "schtasks", "/Query", "/TN", autostartTaskName, "/V", "/FO", "LIST")
	if err == nil && strings.Contains(out, autostartTaskName) {
		running, failed := autostartParseSchtasks(out)
		msg := fmt.Sprintf("Task %s present. Running=%v.", autostartTaskName, running)
		if !running && !failed && autostartSupervisedCtx(ctx) {
			running = true
			msg = fmt.Sprintf("Task %s present. Running=%v (daemon socket).", autostartTaskName, running)
		}
		return autostartResultCtx(true, true, running, failed, autostartTaskName, msg,
			autostartMechanismSchtasks, autostartParseUnitBinary(out, autostartMechanismSchtasks), false)
	}
	regOut, regErr := autostartRunCtx(ctx, "reg", "query", autostartWindowsRunKey, "/v", autostartTaskName)
	if regErr == nil && strings.Contains(regOut, autostartTaskName) {
		if runData := autostartParseRegRunData(regOut); runData != "" {
			running := autostartSupervisedCtx(ctx)
			msg := "Registered to launch at login via the HKCU Run value " + autostartTaskName + "."
			if running {
				msg = "Registered to launch at login via the HKCU Run value " + autostartTaskName + " (daemon socket)."
			}
			return autostartResultCtx(true, true, running, false, autostartWindowsRunKey+`\`+autostartTaskName,
				msg, autostartMechanismRegistryRun, autostartParseUnitBinary(runData, autostartMechanismRegistryRun), false)
		}
	}
	return autostartResultCtx(false, false, false, false, autostartTaskName,
		"Not enabled. Run: ssg autostart enable", autostartMechanismSchtasks, "", false)
}

func autostartParseSchtasks(out string) (running, failed bool) {
	lastBad := false
	for _, line := range strings.Split(out, "\n") {
		low := strings.ToLower(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(low, "status:") && strings.Contains(low, "running"):
			running = true
		case strings.HasPrefix(low, "last result:"):
			code, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(low, "last result:")), 10, 64)
			lastBad = err == nil && code != 0 && (code < 267008 || code > 267016)
		}
	}
	return running, !running && lastBad
}

func autostartStatus() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosStatus()
	case "linux":
		return autostartLinuxStatus()
	case "windows":
		return autostartWindowsStatus()
	default:
		return autostartUnsupported()
	}
}

func autostartEnable() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosEnable()
	case "linux":
		return autostartLinuxEnable()
	case "windows":
		return autostartWindowsEnable()
	default:
		return autostartUnsupported()
	}
}

func autostartDisable() autostartResult {
	switch runtime.GOOS {
	case "darwin":
		return autostartMacosDisable()
	case "linux":
		return autostartLinuxDisable()
	case "windows":
		return autostartWindowsDisable()
	default:
		return autostartUnsupported()
	}
}

func autostartRepair() autostartResult {
	before := autostartStatus()
	if before.Mechanism == autostartMechanismUnsupported {
		return before
	}
	if before.Enabled && !before.Drift && !before.Running && before.unclear {
		before.Message = "Repair: not re-kicked: the daemon socket is not shown to be free (" + before.unclearWhy + "). Run: ssg daemon --status"
		return before
	}
	if !before.Enabled || before.Drift || !before.Running {
		after := autostartEnable()
		after.Message = autostartRepairMessage(before, after)
		return after
	}
	return before
}

func autostartRepairMessage(before, after autostartResult) string {
	switch {
	case !before.Enabled:
		return "Repair: installed (was not enabled). " + after.Message
	case before.envDrift:
		return "Repair: rewrote unit (stale WorkingDirectory/SSG_WORKSPACE_NS or missing SSG_PROJECT_CWD). " + after.Message
	case before.Drift:
		return fmt.Sprintf("Repair: rewrote unit (referenced binary %s was missing). %s",
			before.ReferencedBinary, after.Message)
	default:
		return "Repair: re-kicked stopped service. " + after.Message
	}
}

func autostartPrompt(action string) string {
	switch action {
	case "disable":
		return "Disable SigmaShake persistence? This removes the OS login/boot service (launchd · systemd · Task Scheduler); the daemon will no longer launch automatically at startup."
	case "repair":
		return "Repair SigmaShake persistence? This reinstalls the OS login/boot service so the daemon launches at startup and stays running."
	default:
		return "Enable SigmaShake persistence? This installs an OS login/boot service (launchd · systemd · Task Scheduler) so the daemon launches at startup and stays running on the system."
	}
}

func autostartUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (r *Router) autostartRecordResolved(tool, input, ruleID, ruleMessage, prompt, decision, source string) {
	if r.db == nil {
		return
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return
	}
	id := source + "_" + autostartUUID()
	now := time.Now().Unix()

	runes := []rune(input)
	if len(runes) > autostartInputMaxRunes {
		input = string(runes[:autostartInputMaxRunes]) + "…[truncated]"
	}

	var promptVal any
	if prompt != "" {
		promptVal = prompt
	}

	_, _ = sqlDB.ExecContext(
		context.Background(),
		`INSERT OR IGNORE INTO pending_approvals
		 (id, tool, input, rule_id, rule_message, prompt, decision, created_at, resolved_at, source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, tool, db.SealSensitive(input), ruleID, ruleMessage, promptVal, decision, now, now, source,
	)
}

type autostartPostBody struct {
	Enabled *bool   `json:"enabled"`
	Action  *string `json:"action"`
	Confirm bool    `json:"confirm"`
}

func (r *Router) handleGetAutostart(w http.ResponseWriter, _ *http.Request) {
	status := autostartStatus()
	askMode := evalModeReadAskMode(evalModeDashboardConfigPath())

	resp := map[string]any{
		"enabled":          status.Enabled,
		"loaded":           status.Loaded,
		"running":          status.Running,
		"unitPath":         status.UnitPath,
		"message":          status.Message,
		"platform":         status.Platform,
		"mechanism":        status.Mechanism,
		"referencedBinary": status.ReferencedBinary,
		"resolvedBinary":   status.ResolvedBinary,
		"drift":            status.Drift,
		"health":           status.Health,
		"askMode":          askMode,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (r *Router) handlePostAutostart(w http.ResponseWriter, req *http.Request) {
	var body autostartPostBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	action, errMsg := autostartResolveAction(body)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}

	current := autostartStatus()
	if current.Mechanism == autostartMechanismUnsupported {
		resp := autostartStatusFields(current)
		resp["ok"] = false
		resp["status"] = "unsupported"
		writeJSON(w, http.StatusOK, resp)
		return
	}

	askMode := evalModeReadAskMode(evalModeDashboardConfigPath())
	prompt := autostartPrompt(action)

	if !body.Confirm {
		currentWithAsk := autostartStatusFields(current)
		currentWithAsk["askMode"] = askMode
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"status":  "ask",
			"askMode": askMode,
			"action":  action,
			"prompt":  prompt,
			"ruleId":  autostartGateRuleID,
			"current": currentWithAsk,
		})
		return
	}

	var result autostartResult
	switch action {
	case "enable":
		result = autostartEnable()
	case "disable":
		result = autostartDisable()
	default:
		result = autostartRepair()
	}

	inputJSON := fmt.Sprintf(`{"action":%q,"enabled":%v}`, action, action != "disable")
	source := "native"
	if askMode == "dashboard" {
		source = "dashboard"
	}
	r.autostartRecordResolved(
		"ssg.autostart",
		inputJSON,
		autostartGateRuleID,
		prompt,
		"",
		"allow",
		source,
	)

	r.announceAuditRows()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"status":  "applied",
		"askMode": askMode,
		"action":  action,
		"result":  result,
	})
}

func autostartResolveAction(body autostartPostBody) (action, errMsg string) {
	if body.Action != nil {
		a := *body.Action
		if a != "enable" && a != "disable" && a != "repair" {
			return "", `action must be "enable", "disable", or "repair"`
		}
		return a, ""
	}
	if body.Enabled == nil {
		return "", `provide {enabled:boolean} or {action:"enable"|"disable"|"repair"}`
	}
	if *body.Enabled {
		return "enable", ""
	}
	return "disable", ""
}

func autostartStatusFields(s autostartResult) map[string]any {
	return map[string]any{
		"enabled":          s.Enabled,
		"loaded":           s.Loaded,
		"running":          s.Running,
		"unitPath":         s.UnitPath,
		"message":          s.Message,
		"platform":         s.Platform,
		"mechanism":        s.Mechanism,
		"referencedBinary": s.ReferencedBinary,
		"resolvedBinary":   s.ResolvedBinary,
		"drift":            s.Drift,
		"health":           s.Health,
	}
}

func (r *Router) registerAutostart() {
	r.mux.HandleFunc("GET /api/json/autostart", r.handleGetAutostart)
	r.mux.HandleFunc("POST /api/json/autostart", r.handlePostAutostart)
}
