package cli

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	posixpath "path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const serveServiceDarwinLabel = "com.sigmashake.ssg-serve"

func serveServiceDarwinPlistPath() string {
	return filepath.Join(config.Home(), "Library", "LaunchAgents", serveServiceDarwinLabel+".plist")
}

func serveServiceDarwinLauncher() string {
	return autostartSSGBinary()
}

func serveServiceDarwinUID() int { return os.Getuid() }

func serveServiceDarwinDomain() string {
	return fmt.Sprintf("gui/%d", serveServiceDarwinUID())
}

func serveServiceDarwinTarget() string {
	return fmt.Sprintf("%s/%s", serveServiceDarwinDomain(), serveServiceDarwinLabel)
}

func serveServiceDarwinArgs(port int) []string {
	return append(append([]string{}, serveServiceSuperviseLead...), "--port", strconv.Itoa(port), "--no-browser")
}

func serveServiceDarwinProjectRoot() (root string, isProject bool) {
	root = config.ProjectRoot()
	for _, marker := range []string{".git", ".sigmashake", ".claude"} {
		if _, err := os.Stat(filepath.Join(root, marker)); err == nil {
			return root, true
		}
	}
	return config.Home(), false
}

func serveServiceDarwinPlistRootDrift(plistPath string) bool {
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return false
	}
	want, isProject := serveServiceDarwinProjectRoot()
	if !isProject {
		return false
	}
	m := autostartPlistProjectCWDRe().FindStringSubmatch(string(data))
	if len(m) < 2 {
		return true
	}
	return html.UnescapeString(strings.TrimSpace(m[1])) != want
}

const serveServiceDarwinProcessType = "Interactive"

var serveServiceDarwinProcessTypeRe = lazyRe(`<key>\s*ProcessType\s*</key>\s*<string>([^<]*)</string>`)

func serveServiceDarwinPlistProcessTypeDrift(plistPath string) bool {
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return false
	}
	m := serveServiceDarwinProcessTypeRe().FindStringSubmatch(string(data))
	return len(m) >= 2 && strings.TrimSpace(m[1]) != serveServiceDarwinProcessType
}

const serveServiceDarwinBasePath = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"

func serveServiceDarwinPathValue(ssgPath string) string {
	dir := posixpath.Dir(ssgPath)
	if dir == "" || dir == "." {
		return serveServiceDarwinBasePath
	}
	for _, d := range strings.Split(serveServiceDarwinBasePath, ":") {
		if d == dir {
			return serveServiceDarwinBasePath
		}
	}
	return dir + ":" + serveServiceDarwinBasePath
}

var serveServiceDarwinPathRe = lazyRe(`<key>\s*PATH\s*</key>\s*<string>([^<]*)</string>`)

func serveServiceDarwinPlistPathDrift(plistPath string) bool {
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return false
	}
	bin := serveServiceDarwinParsePlistBinary(string(data))
	if bin == "" {
		return false
	}
	want := posixpath.Dir(html.UnescapeString(bin))
	m := serveServiceDarwinPathRe().FindStringSubmatch(string(data))
	if len(m) < 2 {
		return true
	}
	for _, d := range strings.Split(html.UnescapeString(strings.TrimSpace(m[1])), ":") {
		if d == want {
			return false
		}
	}
	return true
}

func serveServiceDarwinPlistContent(ssgPath string, port int) string {
	home := config.Home()
	logPath := filepath.Join(home, ".sigmashake", "logs", "ssg-serve.log")
	escapedSsg := serveServiceXMLEscape(ssgPath)
	escapedLog := serveServiceXMLEscape(logPath)
	escapedHome := serveServiceXMLEscape(home)
	projectRoot, _ := serveServiceDarwinProjectRoot()
	escapedRoot := serveServiceXMLEscape(projectRoot)
	escapedPath := serveServiceXMLEscape(serveServiceDarwinPathValue(ssgPath))
	var argStrings strings.Builder
	for _, a := range serveServiceDarwinArgs(port) {
		argStrings.WriteString("    <string>" + serveServiceXMLEscape(a) + "</string>\n")
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + serveServiceDarwinLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + escapedSsg + `</string>
` + argStrings.String() + `  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>` + serveServiceDarwinProcessType + `</string>
  <key>StandardOutPath</key>
  <string>` + escapedLog + `</string>
  <key>StandardErrorPath</key>
  <string>` + escapedLog + `</string>
  <key>WorkingDirectory</key>
  <string>` + escapedHome + `</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>` + escapedPath + `</string>
    <key>SSG_PROJECT_CWD</key>
    <string>` + escapedRoot + `</string>
  </dict>
</dict>
</plist>
`
}

var serveServiceDarwinProgramArgsRe = lazyRe(`(?s)<key>\s*ProgramArguments\s*</key>\s*<array>(.*?)</array>`)
var serveServiceDarwinStringRe = lazyRe(`<string>([^<]*)</string>`)

func serveServiceDarwinParsePlistArgs(plist string) []string {
	m := serveServiceDarwinProgramArgsRe().FindStringSubmatch(plist)
	if len(m) < 2 {
		return nil
	}
	var args []string
	for _, sm := range serveServiceDarwinStringRe().FindAllStringSubmatch(m[1], -1) {
		args = append(args, sm[1])
	}
	return args
}

func serveServiceDarwinParsePlistBinary(plist string) string {
	if args := serveServiceDarwinParsePlistArgs(plist); len(args) > 0 {
		return args[0]
	}
	return ""
}

func serveServiceDarwinArgvDrift(installed []string, port int) bool {
	if len(installed) == 0 {
		return false
	}
	want := serveServiceDarwinArgs(port)
	got := installed[1:]
	if len(got) != len(want) {
		return true
	}
	for i := range want {
		if got[i] != want[i] {
			return true
		}
	}
	return false
}

var serveServiceDarwinLaunchctl = func(args ...string) ([]byte, error) {
	if testing.Testing() {
		return nil, fmt.Errorf("launchctl is blocked under go test")
	}
	c := exec.Command("launchctl", args...)
	winhide.Hide(c)
	return c.CombinedOutput()
}

func serveServiceDarwinLaunchctlQuiet(args ...string) {
	_, _ = serveServiceDarwinLaunchctl(args...)
}

var serveServiceDarwinPidRe = lazyRe(`(?i)\bpid\s*=\s*(\d+)`)

func serveServiceDarwinPlist(plistPath string) (installedArgs []string, referenced string) {
	if data, rErr := os.ReadFile(plistPath); rErr == nil {
		installedArgs = serveServiceDarwinParsePlistArgs(string(data))
		if len(installedArgs) > 0 {
			referenced = installedArgs[0]
		}
	}
	return
}

func serveServiceDarwinProbe() (running, loaded bool) {
	out, pErr := serveServiceDarwinLaunchctl("print", serveServiceDarwinTarget())
	if pErr != nil {
		return false, false
	}
	if m := serveServiceDarwinPidRe().FindStringSubmatch(string(out)); len(m) >= 2 && m[1] != "0" {
		running = true
	}
	return running, true
}

func serveServiceDarwinMessage(enabled, running, taskEnabled, drift bool, plistPath string) string {
	if !enabled {
		return "Not enabled. Run: ssg serve-service enable"
	}
	msg := fmt.Sprintf("LaunchAgent %s present at %s. Running=%t Loaded=%t.",
		serveServiceDarwinLabel, plistPath, running, taskEnabled)
	if drift {
		msg += " Drift: the plist differs from the one that enable writes. Run: ssg serve-service repair"
	}
	return msg
}

func serveServiceDarwinStatus() serveServiceResult {
	pref := serveServiceReadPref()
	plistPath := serveServiceDarwinPlistPath()
	enabled := false
	running := false
	taskEnabled := true
	referenced := ""
	var installedArgs []string

	if _, err := os.Stat(plistPath); err == nil {
		enabled = true
		installedArgs, referenced = serveServiceDarwinPlist(plistPath)
		running, taskEnabled = serveServiceDarwinProbe()
	}
	drift := enabled && ((referenced != "" && !autostartFileExists(referenced)) ||
		serveServiceDarwinArgvDrift(installedArgs, serveDefaultPort) ||
		serveServiceDarwinPlistRootDrift(plistPath) ||
		serveServiceDarwinPlistProcessTypeDrift(plistPath) ||
		serveServiceDarwinPlistPathDrift(plistPath))
	return serveServiceResult{
		Enabled:          enabled,
		Running:          running,
		TaskEnabled:      taskEnabled,
		TaskName:         serveServiceDarwinLabel,
		Mechanism:        "launchd",
		Platform:         autostartPlatformName(),
		ReferencedBinary: referenced,
		Consented:        pref.Enabled,
		Drift:            drift,
		Health:           serveServiceHealth(enabled, drift, taskEnabled, running),
		Message:          serveServiceDarwinMessage(enabled, running, taskEnabled, drift, plistPath),
	}
}

func serveServiceDarwinEnable() serveServiceResult {
	_ = serveServiceRecordConsent(true)

	if serveServiceDryRun() {
		return serveServiceDarwinStatus()
	}

	plistPath := serveServiceDarwinPlistPath()
	logDir := filepath.Join(config.Home(), ".sigmashake", "logs")
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		r := serveServiceDarwinStatus()
		r.Message = "Failed to create " + filepath.Dir(plistPath) + ": " + err.Error()
		return r
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		r := serveServiceDarwinStatus()
		r.Message = "Failed to create " + logDir + ": " + err.Error()
		return r
	}

	ssgPath := serveServiceDarwinLauncher()
	content := serveServiceDarwinPlistContent(ssgPath, serveDefaultPort)
	if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
		r := serveServiceDarwinStatus()
		r.Message = "Failed to write " + plistPath + ": " + err.Error()
		return r
	}

	domain := serveServiceDarwinDomain()
	target := serveServiceDarwinTarget()
	serveServiceDarwinLaunchctlQuiet("bootout", target)
	out, bErr := serveServiceDarwinLaunchctl("bootstrap", domain, plistPath)
	if bErr != nil {
		serveServiceDarwinLaunchctlQuiet("unload", "-w", plistPath)
		if _, lErr := serveServiceDarwinLaunchctl("load", "-w", plistPath); lErr != nil {
			detail := string(out)
			if detail == "" {
				detail = bErr.Error()
			}
			r := serveServiceDarwinStatus()
			r.Message = "Wrote " + plistPath + " but launchctl bootstrap/load failed: " + detail +
				". Run manually: launchctl bootstrap " + domain + " \"" + plistPath + "\""
			return r
		}
	} else {
		serveServiceDarwinLaunchctlQuiet("enable", target)
		serveServiceDarwinLaunchctlQuiet("kickstart", "-k", target)
	}
	return serveServiceDarwinStatus()
}

func serveServiceDarwinDisable() serveServiceResult {
	_ = serveServiceRecordConsent(false)
	plistPath := serveServiceDarwinPlistPath()
	if !serveServiceDryRun() {
		target := serveServiceDarwinTarget()
		serveServiceDarwinLaunchctlQuiet("bootout", target)
		serveServiceDarwinLaunchctlQuiet("unload", "-w", plistPath)
	}
	_ = os.Remove(plistPath)
	r := serveServiceDarwinStatus()
	r.Message = "Disabled. Removed the " + serveServiceDarwinLabel + " LaunchAgent."
	return r
}

func serveServiceDarwinQuiesce() serveServiceResult {
	if !serveServiceDryRun() {
		serveServiceDarwinLaunchctlQuiet("bootout", serveServiceDarwinTarget())
	}
	r := serveServiceDarwinStatus()
	r.Message = "Quiesced: booted out of the launchd domain (plist left on disk; safe to replace binaries). Resume with: ssg serve-service resume"
	return r
}

func serveServiceDarwinResume() serveServiceResult {
	pref := serveServiceReadPref()
	if !pref.Enabled {
		r := serveServiceDarwinStatus()
		r.Message = "Not resuming: no consent on record (never enabled, or explicitly disabled). Run: ssg serve-service enable"
		return r
	}
	if !serveServiceDryRun() {
		plistPath := serveServiceDarwinPlistPath()
		domain := serveServiceDarwinDomain()
		target := serveServiceDarwinTarget()
		if _, err := serveServiceDarwinLaunchctl("bootstrap", domain, plistPath); err == nil {
			serveServiceDarwinLaunchctlQuiet("enable", target)
		}
		serveServiceDarwinLaunchctlQuiet("kickstart", "-k", target)
	}
	r := serveServiceDarwinStatus()
	r.Message = "Resumed: re-bootstrapped into the launchd domain and restarted."
	return r
}

func serveServiceDarwinRepair() serveServiceResult {
	pref := serveServiceReadPref()
	if !pref.Enabled {
		r := serveServiceDarwinStatus()
		r.Message = "Not enabled (no prior consent recorded) — repair is a no-op. Run: ssg serve-service enable"
		return r
	}
	before := serveServiceDarwinStatus()
	needsRepair := !before.Enabled || before.Drift || (before.TaskEnabled && !before.Running)
	if needsRepair {
		after := serveServiceDarwinEnable()
		switch {
		case !before.Enabled:
			after.Message = "Repair: reinstalled (was not present despite prior consent). " + after.Message
		case before.Drift:
			after.Message = "Repair: rewrote LaunchAgent (the plist differed from the current definition; referenced binary " + before.ReferencedBinary + "). " + after.Message
		default:
			after.Message = "Repair: re-kicked stopped service. " + after.Message
		}
		return after
	}
	return before
}

func serveServiceDarwinUninstallCleanup() (attempted, removed bool) {
	pref := serveServiceReadPref()
	hadConsent := pref.Enabled
	_ = serveServiceRecordConsent(false)
	plistPath := serveServiceDarwinPlistPath()
	if serveServiceDryRun() {
		return true, hadConsent
	}
	target := serveServiceDarwinTarget()
	serveServiceDarwinLaunchctlQuiet("bootout", target)
	serveServiceDarwinLaunchctlQuiet("unload", "-w", plistPath)
	err := os.Remove(plistPath)
	return true, err == nil || os.IsNotExist(err) || hadConsent
}
