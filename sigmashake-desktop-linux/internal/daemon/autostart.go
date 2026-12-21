package daemon

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var osExecutable = os.Executable

func desktopExecQuote(path string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range path {
		switch r {
		case '"', '`', '$':
			b.WriteString(`\\`)
			b.WriteRune(r)
		case '\\':
			b.WriteString(`\\\\`)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func SetAutostart(enabled bool) error {
	switch goos {
	case "linux":
		return setAutostartLinux(enabled)
	case "darwin":
		return setAutostartMac(enabled)
	case "windows":
		return setAutostartWindows(enabled)
	default:
		return fmt.Errorf("autostart not supported on %s", goos)
	}
}

func IsAutostartEnabled() (bool, error) {
	switch goos {
	case "linux":
		if flatpakSandboxed() {
			return portalMarkerExists(), nil
		}
		p := xdgAutostartPath()
		if _, err := os.Stat(p); err == nil {
			return true, nil
		}
		return portalMarkerExists(), nil
	case "darwin":
		p := launchAgentPath()
		_, err := os.Stat(p)
		return err == nil, nil
	case "windows":
		return isAutostartEnabledWindows()
	default:
		return false, nil
	}
}

func AutostartConsentState() (fileExists bool, consentFlag bool, path string) {
	switch goos {
	case "linux":
		if flatpakSandboxed() {
			p := portalMarkerPath()
			exists := portalMarkerExists()
			return exists, exists, p
		}
		p := xdgAutostartPath()
		raw, err := os.ReadFile(p)
		if err != nil {
			if portalMarkerExists() {
				return true, true, portalMarkerPath()
			}
			return false, false, p
		}
		return true, xdgAutostartEnabledFlag(string(raw)), p
	case "darwin":
		p := launchAgentPath()
		_, err := os.Stat(p)
		exists := err == nil
		return exists, exists, p
	case "windows":
		enabled, err := isAutostartEnabledWindows()
		if err != nil {
			return false, false, ""
		}
		return enabled, enabled, "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run"
	default:
		return false, false, ""
	}
}

const (
	AutostartEntryConfirmed   = "confirmed"
	AutostartEntryAbsent      = "absent"
	AutostartEntryUnconfirmed = "unconfirmed"
)

func AutostartEntryState() (state, path, reason string) {
	switch goos {
	case "linux":
		return autostartEntryStateLinux()
	case "darwin":
		return autostartEntryStateDarwin()
	case "windows":
		return autostartEntryStateWindows()
	default:
		return AutostartEntryUnconfirmed, "", "autostart is not supported on " + goos
	}
}

func autostartEntryStateFlatpak() (state, path, reason string) {
	p := portalMarkerPath()
	if portalMarkerExists() {
		return AutostartEntryUnconfirmed, p, "the Background portal granted a request once (marker present), but the sandbox cannot read the host autostart entry; a revoke in the system settings is not visible here"
	}
	return AutostartEntryUnconfirmed, p, "no granted portal request is recorded, but the sandbox cannot read the host autostart entry to confirm that none exists"
}

func autostartEntryStateLinux() (state, path, reason string) {
	if flatpakSandboxed() {
		return autostartEntryStateFlatpak()
	}
	p := xdgAutostartPath()
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			if portalMarkerExists() {
				return AutostartEntryUnconfirmed, portalMarkerPath(), "the Background portal granted a request (marker present) and manages the host autostart entry itself; its file is not read here, and a revoke in the system settings is not visible"
			}
			return AutostartEntryAbsent, p, ""
		}
		return AutostartEntryUnconfirmed, p, "the XDG autostart entry could not be read: " + err.Error()
	}
	if xdgAutostartEnabledFlag(string(raw)) {
		return AutostartEntryConfirmed, p, ""
	}
	return AutostartEntryAbsent, p, ""
}

func autostartEntryStateDarwin() (state, path, reason string) {
	p := launchAgentPath()
	_, err := os.Stat(p)
	switch {
	case err == nil:
		return AutostartEntryConfirmed, p, ""
	case os.IsNotExist(err):
		return AutostartEntryAbsent, p, ""
	default:
		return AutostartEntryUnconfirmed, p, "the LaunchAgent plist could not be read: " + err.Error()
	}
}

func autostartEntryStateWindows() (state, path, reason string) {
	const key = "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run"
	enabled, err := isAutostartEnabledWindows()
	if err != nil {
		return AutostartEntryUnconfirmed, key, "the Run registry value could not be read: " + err.Error()
	}
	if enabled {
		return AutostartEntryConfirmed, key, ""
	}
	return AutostartEntryAbsent, key, ""
}

func xdgAutostartEnabledFlag(desktopFileContents string) bool {
	for _, line := range strings.Split(desktopFileContents, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "X-GNOME-Autostart-enabled") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		return strings.TrimSpace(parts[1]) != "false"
	}
	return true
}

func xdgAutostartPath() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return filepath.Join(v, "autostart", "sigmashake-desktop.desktop")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "autostart", "sigmashake-desktop.desktop")
}

func setAutostartLinux(enabled bool) error {
	p := xdgAutostartPath()
	if flatpakSandboxed() {
		if err := RequestBackground(enabled); err != nil {
			return err
		}
		return syncPortalMarker(enabled)
	}
	if err := guardAutostartPath(p); err != nil {
		return err
	}
	if !enabled {
		var removeErr error
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			removeErr = fmt.Errorf("autostart: cannot remove the entry %q: %w", p, err)
		}
		return errors.Join(removeErr, revokeHostPortalGrant())
	}
	if err := requestHostBackground(); err == nil {
		_ = os.Remove(p)
		return nil
	} else if !errors.Is(err, ErrPortalUnavailable) {
		return err
	}
	return writeHostAutostartEntry(p)
}

func requestHostBackground() error {
	if err := RequestBackground(true); err != nil {
		return err
	}
	return syncPortalMarker(true)
}

func revokeHostPortalGrant() error {
	if !portalMarkerExists() {
		return nil
	}
	if err := RequestBackground(false); err != nil {
		return err
	}
	return syncPortalMarker(false)
}

func writeHostAutostartEntry(p string) error {
	ex, err := osExecutable()
	if err != nil || ex == "" {
		return fmt.Errorf("autostart: cannot resolve the executable path: %v", err)
	}
	content := strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=SigmaShake Desktop",
		"Exec=" + desktopExecQuote(ex),
		"Hidden=false",
		"NoDisplay=false",
		"X-GNOME-Autostart-enabled=true",
		"Comment=AI governance and guardrails",
	}, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(content), 0o644)
}

func launchAgentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", "com.sigmashake.desktop.plist")
}

func setAutostartMac(enabled bool) error {
	p := launchAgentPath()
	if err := guardAutostartPath(p); err != nil {
		return err
	}
	if !enabled {
		_ = os.Remove(p)
		return nil
	}
	ex, err := osExecutable()
	if err != nil || ex == "" {
		return fmt.Errorf("autostart: cannot resolve the executable path: %v", err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.sigmashake.desktop</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEscape(ex) + `</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <false/>
</dict>
</plist>
`
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(plist), 0o644)
}
