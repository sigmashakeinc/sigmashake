package parity

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/micgate"
	"github.com/sigmashakeinc/ssg-desktop/internal/shellguard"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"github.com/sigmashakeinc/ssg-desktop/internal/update"
)

const SchemaVersion = "1"

const FlatpakInfoPath = "/.flatpak-info"

type Row struct {
	Status   string `json:"status"`
	Evidence string `json:"evidence"`
}

type BinaryInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
}

type RuntimeInfo struct {
	FlatpakSandboxed bool                   `json:"flatpakSandboxed"`
	FlatpakInfoPath  string                 `json:"flatpakInfoPath"`
	Engine           *shellguard.EngineInfo `json:"engine,omitempty"`
}

type Payload struct {
	SchemaVersion string         `json:"schemaVersion"`
	Binary        BinaryInfo     `json:"binary"`
	Runtime       RuntimeInfo    `json:"runtime"`
	Rows          map[string]Row `json:"rows"`
	Note          string         `json:"note"`
}

const noteText = "SigmaShake Desktop is open source (Apache-2.0) and free. The payload has no entitlement row because no entitlement exists. The rows store-purchase-compliance and store-iap-upgrade-discoverable are retired because the product has no purchase or upgrade path. The row store-account-deletion-path reports the free posture."

func unknownRow(evidence string) Row {
	return Row{Status: "unknown", Evidence: evidence}
}

func rowSelfContainedNoRemoteCode() Row {
	return Row{
		Status: "pass",
		Evidence: fmt.Sprintf(
			"dashboard content is served only from a loopback ssg serve instance this process spawns/adopts (candidate ports %v, all bound to 127.0.0.1 — daemon.DefaultPorts); the setup/wizard chrome is compiled into the binary via go:embed, not fetched; the only non-loopback network egress is the pinned, hash+signature-verified update channel at %s (update.UPDATE_BASE_URL; release assets come from github.com and *.githubusercontent.com) — no remote script or eval is ever loaded into the WebView",
			daemon.DefaultPorts, update.UPDATE_BASE_URL,
		),
	}
}

var readFlatpakInfo = func() ([]byte, error) { return os.ReadFile(FlatpakInfoPath) }

var forbiddenFlatpakGrants = []struct{ key, value string }{
	{"filesystems", "host"},
	{"devices", "all"},
	{"sockets", "session-bus"},
}

func flatpakContext(raw string) (ctx map[string][]string, ok bool) {
	ctx = map[string][]string{}
	group := ""
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if g, isGroup := flatpakGroupHeader(line); isGroup {
			group = g
			if group == "Application" || group == "Instance" {
				ok = true
			}
			continue
		}
		if group == "Context" {
			addFlatpakContextLine(ctx, line)
		}
	}
	return ctx, ok
}

func flatpakGroupHeader(line string) (string, bool) {
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return line[1 : len(line)-1], true
	}
	return "", false
}

func addFlatpakContextLine(ctx map[string][]string, line string) {
	k, v, found := strings.Cut(line, "=")
	if !found {
		return
	}
	k = strings.TrimSpace(k)
	for _, item := range strings.Split(v, ";") {
		item, _, _ = strings.Cut(strings.TrimSpace(item), ":")
		if item != "" && !strings.HasPrefix(item, "!") {
			ctx[k] = append(ctx[k], item)
		}
	}
}

func rowSandboxMinimalEntitlements(flatpakSandboxed bool) Row {
	if !flatpakSandboxed {
		return unknownRow(fmt.Sprintf(
			"%s absent — not running inside a Flatpak sandbox at self-check time; sandbox entitlements can only be observed from inside the sandboxed process itself, not from a bare/tarball install. Run `flatpak run --command=... com.sigmashake.Desktop -- --parity-selfcheck --json` to get runtime evidence for this row.",
			FlatpakInfoPath,
		))
	}
	raw, err := readFlatpakInfo()
	if err != nil {
		return unknownRow(fmt.Sprintf(
			"%s is present but could not be read (%v) — the effective finish-args are unverified, so this row cannot pass",
			FlatpakInfoPath, err,
		))
	}
	ctx, ok := flatpakContext(string(raw))
	if !ok {
		return unknownRow(fmt.Sprintf(
			"%s is present but has no [Application] or [Instance] group — the file is not a valid Flatpak info file, so the effective finish-args are unverified and this row cannot pass",
			FlatpakInfoPath,
		))
	}
	var found []string
	for _, g := range forbiddenFlatpakGrants {
		for _, v := range ctx[g.key] {
			if v == g.value {
				found = append(found, g.key+"="+v)
			}
		}
	}
	if len(found) > 0 {
		return Row{
			Status: "fail",
			Evidence: fmt.Sprintf(
				"%s [Context] grants entitlements the least-privilege set forbids: %s",
				FlatpakInfoPath, strings.Join(found, ", "),
			),
		}
	}
	return Row{
		Status: "pass",
		Evidence: fmt.Sprintf(
			"read the effective [Context] of %s inside the Flatpak sandbox: sockets=%v devices=%v filesystems=%v shared=%v — none of filesystem=host, device=all, socket=session-bus is granted. This row checks only those three grants; the full finish-args review is in docs/store/flathub-guidelines-ledger.md",
			FlatpakInfoPath, ctx["sockets"], ctx["devices"], ctx["filesystems"], ctx["shared"],
		),
	}
}

func rowAutolaunchConsent() Row {
	fileExists, consentFlag, path := daemon.AutostartConsentState()
	state, _, reason := daemon.AutostartEntryState()
	mechanism := "XDG autostart .desktop file (host install)"
	if daemon.AutostartUsesPortal() {
		mechanism = "org.freedesktop.portal.Background.RequestBackground (Flatpak sandbox; the portal shows the consent dialog)"
	}
	evidence := fmt.Sprintf(
		"autostart is consent-gated by construction: daemon.SetAutostart is invoked only from an explicit user-initiated tray/settings toggle, never automatically at first-run or from the setup wizard; autostart mechanism on this install: %s; observed current state via daemon.AutostartConsentState() (read-only: an os.Stat plus, on a host install, a read of the XDG autostart .desktop file's X-GNOME-Autostart-enabled key — no write/create/remove ever performed): artifact path=%q fileExists=%v consentFlag=%v; entry state via daemon.AutostartEntryState()=%s",
		mechanism, path, fileExists, consentFlag, state,
	)
	if state == daemon.AutostartEntryUnconfirmed {
		return unknownRow(evidence + " — UNVERIFIED: " + reason)
	}
	return Row{Status: "pass", Evidence: evidence}
}

var retiredTrayActions = []tray.Action{"account", "delete-account", "license"}

const freePostureNote = "SigmaShake Desktop is open source (Apache-2.0) and free. It has no payment, subscription, license or in-app purchase code path."

var checkMicMatrix = micgate.CheckMatrix

func rowPrivacyPermissionsPurpose() Row {
	checked, failed := checkMicMatrix()
	if len(failed) > 0 {
		return Row{
			Status: "fail",
			Evidence: fmt.Sprintf(
				"internal/micgate fail-closed decision matrix: %d of %d cases returned the wrong decision: %v",
				len(failed), checked, failed,
			),
		}
	}
	return Row{
		Status: "partial",
		Evidence: fmt.Sprintf(
			"headless half proven: the fail-closed microphone decision in internal/micgate (the code internal/webview calls) returned the expected result for all %d matrix cases — audio-only from the exact dashboard origin is allowed; camera-only, audio+video, other permission kinds, other ports/hosts/schemes, prefix-spoofed origins, an empty origin and an unset dashboard origin are all denied. NOT observed: the live WebKitGTK permission dialog and its purpose text, which exist only in a running, displayed session — verify that half against a live session. The Flatpak finish-args half (why --socket=pulseaudio is declared) is covered by store-sandbox-minimal-entitlements",
			checked,
		),
	}
}

func rowAccountDeletionPath() Row {
	return accountDeletionRow(tray.BuildMenuModel(), tray.TargetForAction)
}

func accountDeletionRow(items []tray.MenuItem, target func(tray.Action) string) Row {
	var found []string
	for _, action := range retiredTrayActions {
		if label, present := trayItemLabel(items, action); present {
			found = append(found, fmt.Sprintf("row %s=%q", action, label))
		}
		if t := target(action); t != "" {
			found = append(found, fmt.Sprintf("target %s=%q", action, t))
		}
	}
	if len(found) > 0 {
		return Row{
			Status:   "fail",
			Evidence: fmt.Sprintf("%s The shell must offer no account row and no account target: %s", freePostureNote, strings.Join(found, ", ")),
		}
	}
	return Row{
		Status:   "pass",
		Evidence: freePostureNote + " The product has no account service. The tray menu has no account row, no license row and no delete-account row, and no tray action opens an account page, so there is no account to delete.",
	}
}

func trayItemLabel(items []tray.MenuItem, action tray.Action) (string, bool) {
	for _, it := range items {
		if it.Action == action {
			return it.Label, true
		}
	}
	return "", false
}

func BuildPayload(binaryName, version string) Payload {
	flatpakSandboxed := update.IsFlatpak()
	return Payload{
		SchemaVersion: SchemaVersion,
		Binary: BinaryInfo{
			Name:    binaryName,
			Version: version,
			OS:      runtime.GOOS,
		},
		Runtime: RuntimeInfo{
			FlatpakSandboxed: flatpakSandboxed,
			FlatpakInfoPath:  FlatpakInfoPath,
			Engine:           engineInfo(),
		},
		Rows: map[string]Row{
			"store-self-contained-no-remote-code": rowSelfContainedNoRemoteCode(),
			"store-sandbox-minimal-entitlements":  rowSandboxMinimalEntitlements(flatpakSandboxed),
			"store-autolaunch-consent":            rowAutolaunchConsent(),
			"store-privacy-permissions-purpose":   rowPrivacyPermissionsPurpose(),
			"store-account-deletion-path":         rowAccountDeletionPath(),
		},
		Note: noteText,
	}
}

func unknownPayload(binaryName, version, reason string) Payload {
	p := Payload{
		SchemaVersion: SchemaVersion,
		Binary: BinaryInfo{
			Name:    binaryName,
			Version: version,
			OS:      runtime.GOOS,
		},
		Runtime: RuntimeInfo{
			FlatpakInfoPath: FlatpakInfoPath,
		},
		Rows: map[string]Row{},
		Note: noteText,
	}
	for _, id := range []string{
		"store-self-contained-no-remote-code",
		"store-sandbox-minimal-entitlements",
		"store-autolaunch-consent",
		"store-privacy-permissions-purpose",
		"store-account-deletion-path",
	} {
		p.Rows[id] = unknownRow(reason)
	}
	return p
}

func RunSelfCheck(binaryName, version string, w io.Writer) (exitCode int) {
	defer func() {
		if r := recover(); r != nil {
			fallback := unknownPayload(binaryName, version, fmt.Sprintf("internal panic during self-check: %v", r))
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			_ = enc.Encode(fallback)
			exitCode = 1
		}
	}()

	payload := BuildPayload(binaryName, version)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		fallback := unknownPayload(binaryName, version, fmt.Sprintf("failed to encode self-check payload: %v", err))
		enc2 := json.NewEncoder(w)
		enc2.SetIndent("", "  ")
		_ = enc2.Encode(fallback)
		return 1
	}
	return 0
}

func BinaryNameFromArgv0(argv0 string) string {
	return filepath.Base(argv0)
}

var EngineVersion func() (version string, ok bool)

func engineInfo() *shellguard.EngineInfo {
	if EngineVersion == nil {
		return nil
	}
	version, ok := EngineVersion()
	if !ok {
		return nil
	}
	info := shellguard.CheckEngine(version).Info
	return &info
}
