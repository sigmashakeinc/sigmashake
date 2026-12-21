package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetmanage"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	updateReleasesBase  = "https://github.com/sigmashakeinc/sigmashake/releases"
	updateInstallShURL  = updateReleasesBase + "/latest/download/install.sh"
	updateInstallPs1URL = updateReleasesBase + "/latest/download/install.ps1"
	updateInstallShCmd  = "curl -fsSL " + updateInstallShURL + " | sh"
	updateInstallPs1Cmd = "iwr -useb " + updateInstallPs1URL + " | iex"
)

var (
	updateCDNBase         = updateReleasesBase + "/download/updates"
	updateCDNLatestJSON   = updateCDNBase + "/cli-latest.json"
	updateCDNBinaryFmt    = updateReleasesBase + "/download/ssg-v%s/ssg-%s.tar.gz"
	updateCDNChecksumsFmt = updateReleasesBase + "/download/ssg-v%s/checksums.sha256"
	updateCDNHaltJSON     = updateReleasesBase + "/latest/download/halt.json"
)

var updateInstallDirOverride = ""

const updateCheckTimeoutMS = 3_000

var updateSemverRe = lazyRe(`^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$`)

var updateExactPinRe = lazyRe(`^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$`)

var updateStandalonePlatforms = map[string]bool{
	"win32-x64":    true,
	"linux-x64":    true,
	"linux-arm64":  true,
	"darwin-x64":   true,
	"darwin-arm64": true,
}

type updateInstallCommand struct {
	bin       string
	args      []string
	forceFlag string
}

var updateInstallCommands = map[string]updateInstallCommand{
	"npm":  {bin: "npm", args: []string{"install", "-g"}, forceFlag: " --force"},
	"pnpm": {bin: "pnpm", args: []string{"add", "-g"}, forceFlag: ""},
	"yarn": {bin: "yarn", args: []string{"global", "add"}, forceFlag: ""},
}

func newChannelCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "channel [stable|unstable]",
		Short: "Show or switch the release channel (stable / unstable)",
		Long: "Show or switch the release channel.\n\n" +
			"  ssg channel            — show current channel (default: stable)\n" +
			"  ssg channel stable     — switch to stable (CDN latest)\n" +
			"  ssg channel unstable   — switch to unstable (CDN: aliases to latest)",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				return updateSwitchChannel(args[0], jsonOut)
			}
			return updateShowChannel(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")

	for _, target := range []string{"stable", "unstable"} {
		t := target
		child := &cobra.Command{
			Use:   t,
			Short: "Switch to the " + t + " channel",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return updateSwitchChannel(t, jsonOut)
			},
		}
		child.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
		cmd.AddCommand(child)
	}
	return cmd
}

func updateSwitchChannel(target string, jsonOut bool) error {
	if target != "stable" && target != "unstable" {
		fmt.Fprintf(os.Stderr, "ssg channel: unknown channel '%s'. Valid values: stable, unstable\n", target)
		osExit(1)
		return nil
	}
	updateWriteChannel(target)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"channel": target, "switched": true})
		fmt.Println(string(b))
		return nil
	}
	if target == "unstable" {
		fmt.Printf("Switched to unstable channel.\n" +
			"Note: unstable channel is not available on the CDN; using latest.\n" +
			"Run `ssg update` to install the latest version.\n")
	} else {
		fmt.Printf("Switched to %s channel (CDN latest).\n"+
			"Run `ssg update` to install the latest %s version.\n", target, target)
	}
	return nil
}

func updateShowChannel(jsonOut bool) error {
	current := updateReadChannel()
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"channel": current})
		fmt.Println(string(b))
		return nil
	}
	cdnNote := ""
	if current == "unstable" {
		cdnNote = "\nNote: unstable channel is not available on the CDN; using latest."
	}
	fmt.Printf("Current channel: %s%s\n\n"+
		"  ssg channel stable    — track stable releases (default)\n"+
		"  ssg channel unstable  — track unstable/pre-release builds (CDN: aliases to latest)\n",
		current, cdnNote)
	return nil
}

func updateChannelPath() string { return config.Path("channel.json") }

func updateReadChannel() string {
	raw, err := os.ReadFile(updateChannelPath())
	if err != nil {
		return "stable"
	}
	var parsed struct {
		Channel string `json:"channel"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "stable"
	}
	if parsed.Channel == "stable" || parsed.Channel == "unstable" {
		return parsed.Channel
	}
	return "stable"
}

func updateWriteChannel(channel string) {
	path := updateChannelPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	b, _ := json.MarshalIndent(map[string]string{"channel": channel}, "", "  ")
	_ = os.WriteFile(path, append(b, '\n'), 0o644)
}

func updateResolveTarget(target, to string) (string, error) {
	if to == "" {
		return target, nil
	}
	if target != "" && target != to {
		return "", fmt.Errorf("--to and --target name different versions")
	}
	return to, nil
}

func updateFleetOnlyFlagsError(c *cobra.Command, floor string) error {
	if floor != "" || c.Flags().Changed("allow-dev-replace") {
		return fmt.Errorf("--floor and --allow-dev-replace are only for --fleet-task")
	}
	return nil
}

func newUpdateCmd() *cobra.Command {
	var fl updateCmdFlags
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update ssg to the latest published version",
		Long: "Update ssg to the latest version from the SigmaShake download CDN. " +
			"Checks the release channel (stable/unstable; the CDN has no unstable " +
			"pointer — unstable aliases to latest) and self-updates a standalone " +
			"install in place. npm/pnpm/yarn installs are updated via the " +
			"originating package manager, pinned to the CDN's latest version " +
			"(npm, PyPI, Homebrew, apt, Flatpak, Docker/GHCR, and winget are open " +
			"channels again — reopened 2026-07-01). brew/pip/Store installs print " +
			"the matching manual update command. Each successful update retains a " +
			"rollback point — run `ssg rollback` to restore the previous version. " +
			"Use --enable-auto / --disable-auto to opt into (or out of) background " +
			"auto-update when a newer version is noticed (dual gate: config + sentinel).",
		RunE: func(c *cobra.Command, _ []string) error {
			return updateCmdRun(c, &fl)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&fl.checkOnly, "check", false, "check only, do not install")
	f.BoolVarP(&fl.force, "force", "f", false, "reinstall even if already on latest")
	f.StringVar(&fl.target, "target", "", "install an exact ssg semver version")
	f.StringVar(&fl.to, "to", "", "same as --target")
	f.StringVar(&fl.fleetTask, "fleet-task", "", "(reserved) run a fleet-directed update for this task id")
	_ = f.MarkHidden("fleet-task")
	f.BoolVar(&fl.jsonOut, "json", false, "machine-readable result (with --fleet-task)")
	f.StringVar(&fl.fleetFloor, "floor", "", "(reserved) lowest version a fleet update may install")
	_ = f.MarkHidden("floor")
	f.BoolVar(&fl.allowDevRep, "allow-dev-replace", false, "(reserved) a fleet update may replace a dev build")
	_ = f.MarkHidden("allow-dev-replace")
	f.BoolVar(&fl.enableAuto, "enable-auto", false, "opt into background auto-update (config + sentinel)")
	f.BoolVar(&fl.disableAuto, "disable-auto", false, "opt out of background auto-update")
	f.BoolVar(&fl.auto, "auto", false, "(reserved) background scheduler update")
	_ = f.MarkHidden("auto")
	return cmd
}

type updateCmdFlags struct {
	target      string
	to          string
	fleetTask   string
	fleetFloor  string
	checkOnly   bool
	force       bool
	auto        bool
	enableAuto  bool
	disableAuto bool
	jsonOut     bool
	allowDevRep bool
}

func (fl *updateCmdFlags) anyApplyFlag() bool {
	return fl.checkOnly || fl.force || fl.auto || fl.enableAuto || fl.disableAuto
}

func (fl *updateCmdFlags) autoOptIn() bool {
	return fl.enableAuto || fl.disableAuto
}

func updateCmdRun(c *cobra.Command, fl *updateCmdFlags) error {
	target, err := updateResolveTarget(fl.target, fl.to)
	if err != nil {
		return err
	}
	if fl.fleetTask != "" {
		return updateFleetTaskCmd(c.OutOrStdout(), target, fl.fleetTask,
			updateFleetTaskOpts{Floor: fl.fleetFloor, AllowDevReplace: fl.allowDevRep},
			fl.anyApplyFlag())
	}
	if fl.jsonOut {
		return fmt.Errorf("--json is only for --fleet-task")
	}
	if err := updateFleetOnlyFlagsError(c, fl.fleetFloor); err != nil {
		return err
	}
	if fl.autoOptIn() {
		return updateAutoOptInRun(fl.enableAuto, fl.disableAuto, fl.checkOnly, fl.force, fl.auto, target)
	}
	return updateRun(fl.checkOnly, fl.force, fl.auto, target)
}

func updateAutoConfigTomlPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func updateWriteAutoConfig(enabled bool) error {
	configPath := updateAutoConfigTomlPath()
	newLine := fmt.Sprintf("auto = %t", enabled)

	data, err := os.ReadFile(configPath)
	if err != nil {
		if mkErr := os.MkdirAll(filepath.Dir(configPath), 0o755); mkErr != nil {
			return mkErr
		}
		return atomicWrite(configPath, fmt.Sprintf("[update]\n%s\n", newLine))
	}
	existing := string(data)
	lines := strings.Split(existing, "\n")
	secStart, secEnd := updateAutoSection(lines)
	if secStart == -1 {
		base := strings.TrimRight(existing, " \t\r\n")
		block := fmt.Sprintf("[update]\n%s\n", newLine)
		if base != "" {
			return atomicWrite(configPath, base+"\n\n"+block)
		}
		return atomicWrite(configPath, block)
	}
	if !updateReplaceAutoLine(lines, secStart, secEnd, newLine) {
		out := make([]string, 0, len(lines)+1)
		out = append(out, lines[:secStart+1]...)
		out = append(out, newLine)
		out = append(out, lines[secStart+1:]...)
		lines = out
	}
	return atomicWrite(configPath, strings.Join(lines, "\n"))
}

func updateAutoSection(lines []string) (secStart, secEnd int) {
	secStart = -1
	secEnd = len(lines)
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "[update]" {
			secStart = i
		} else if secStart != -1 && i > secStart && strings.HasPrefix(trimmed, "[") {
			secEnd = i
			break
		}
	}
	return secStart, secEnd
}

func updateReplaceAutoLine(lines []string, secStart, secEnd int, newLine string) bool {
	for i := secStart + 1; i < secEnd; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "auto") {
			key := strings.TrimSpace(lines[i])
			eq := strings.Index(key, "=")
			if eq < 0 {
				continue
			}
			if strings.TrimSpace(key[:eq]) != "auto" {
				continue
			}
			lines[i] = newLine
			return true
		}
	}
	return false
}

func updateAutoOptInRun(enableAuto, disableAuto, checkOnly, force, isAuto bool, target string) error {
	if err := updateAutoOptInConflict(enableAuto, disableAuto, checkOnly || force || isAuto || target != ""); err != nil {
		return err
	}
	if enableAuto {
		return updateAutoEnable()
	}
	if err := updateWriteAutoConfig(false); err != nil {
		return err
	}
	if err := os.Remove(config.AutoUpdateOKPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	fmt.Println("Auto-update disabled.")
	return nil
}

func updateAutoOptInConflict(enableAuto, disableAuto, applyFlag bool) error {
	if enableAuto && disableAuto {
		return fmt.Errorf("--enable-auto and --disable-auto are mutually exclusive")
	}
	if applyFlag {
		return fmt.Errorf("--enable-auto/--disable-auto cannot be combined with --check/--force/--target/--auto")
	}
	return nil
}

func updateAutoEnable() error {
	if err := updateWriteAutoConfig(true); err != nil {
		return err
	}
	sentinel := config.AutoUpdateOKPath()
	if err := os.MkdirAll(filepath.Dir(sentinel), 0o755); err != nil {
		return err
	}
	if err := atomicWriteMode(sentinel, "1\n", 0o600); err != nil {
		return err
	}
	fmt.Println("Auto-update enabled. To disable: ssg update --disable-auto")
	if config.AutoUpdateHold() {
		fmt.Printf("Rollback hold is active (pinned at %s); auto-update will not apply until you run `ssg update`.\n",
			config.AutoUpdateHoldVersion())
	}
	return nil
}

func updateRun(checkOnly, force, isAuto bool, targetVersion string) error {
	if isAuto && updateAutoRunRefused() {
		return nil
	}
	if targetVersion != "" {
		return updateRunTarget(checkOnly, force, isAuto, targetVersion)
	}

	updateRunAnnounceCheck()

	coordinatorLatest, err := updateFetchLatestVersion()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Update check failed: %s\n", err.Error())
		fmt.Fprint(os.Stderr, "[ssg] Check manually: "+updateCDNLatestJSON+"\n")
		osExit(1)
		return nil
	}

	installableLatest := updateFetchPlatformLatestVersion(coordinatorLatest)

	if updateRunDevBuildSkipped(force, installableLatest) {
		return nil
	}

	needsUpdate := updateIsNewerVersion(Version, installableLatest)

	if !needsUpdate && !force {
		return updateRunUpToDate(isAuto, installableLatest)
	}

	if checkOnly {
		updatePrintCheckResult(needsUpdate, installableLatest)
		return nil
	}

	return updateRunInstall(isAuto, force, coordinatorLatest, installableLatest)
}

func updateRunAnnounceCheck() {
	if updateReadChannel() == "unstable" {
		fmt.Fprint(os.Stderr, "[ssg] Note: unstable channel is not available on the CDN; using latest.\n")
	}

	fmt.Fprint(os.Stderr, "[ssg] Checking for updates...\n")
}

func updateRunDevBuildSkipped(force bool, installableLatest string) bool {
	if updateIsDevBuild() && !force {
		fmt.Printf("ssg %s is a dev build and is not updated by default.\n"+
			"Use --force to install release %s.\n", Version, installableLatest)
		return true
	}
	return false
}

func updateRunInstall(isAuto, force bool, coordinatorLatest, installableLatest string) error {
	execPath := updateExecPath()
	installMethod := updateDetectInstallMethod(execPath)

	if installMethod == "standalone" {
		err := updateStandalone(coordinatorLatest, force)
		if err == nil && !isAuto {
			updateClearAutoHold()
		}
		return err
	}

	if updateIsManualInstallMethod(installMethod) {
		return updateRunManualMethod(isAuto, installMethod, execPath, installableLatest)
	}

	if isAuto {
		osExit(0)
		return nil
	}
	err := updatePackageManagerUpdate(installMethod, installableLatest, force)
	if err == nil {
		updateClearAutoHold()
	}
	return err
}

func updateAutoRunRefused() bool {
	if os.Getenv("SSG_UPDATE_INVOKED_BY") != "scheduler" {
		fmt.Fprint(os.Stderr,
			"[ssg] --auto is reserved for the background update scheduler.\n"+
				"      Run `ssg update` (without --auto) to update interactively.\n")
		osExit(2)
		return true
	}
	if os.Getenv("SSG_AUTO_UPDATE_OK") != "1" {
		osExit(0)
		return true
	}
	if config.AutoUpdateHold() {
		osExit(0)
		return true
	}
	if updateIsDevBuild() {
		osExit(0)
		return true
	}
	return false
}

func updateRunTarget(checkOnly, force, isAuto bool, targetVersion string) error {
	if checkOnly {
		return fmt.Errorf("--target cannot be combined with --check")
	}
	if isAuto {
		osExit(0)
		return nil
	}
	if !updateSemverRe().MatchString(targetVersion) {
		return fmt.Errorf("refusing to install non-semver target version: %s", updateClip(targetVersion, 64))
	}
	installMethod := updateDetectInstallMethod(updateExecPath())
	if installMethod == "standalone" {
		return updateStandalone(targetVersion, force)
	}
	outcome := updatePerform(targetVersion, force)
	switch outcome.Status {
	case "updated":
		fmt.Printf("\nssg changed to %s (installed %s).\n", outcome.TargetVersion, outcome.InstalledVersion)
		restartPath := outcome.NewBinaryPath
		if restartPath == "" {
			restartPath = updateExecPath()
		}
		return updateRestartServeIfRunning(restartPath, outcome.TargetVersion)
	case "noop":
		fmt.Printf("\nssg is already on %s.\n", outcome.TargetVersion)
		return nil
	case "unsupported":
		return updateRollbackUnsupportedError(outcome.TargetVersion, outcome.InstallMethod)
	default:
		if outcome.Error != "" {
			return fmt.Errorf("failed to install ssg %s: %s", outcome.TargetVersion, outcome.Error)
		}
		return fmt.Errorf("failed to install ssg %s", outcome.TargetVersion)
	}
}

func updateRunUpToDate(isAuto bool, installableLatest string) error {
	if Version == installableLatest {
		fmt.Printf("ssg %s is already up to date.\n", Version)
	} else {
		fmt.Printf("ssg %s is already up to date (CDN latest: %s). "+
			"Use --force to reinstall.\n", Version, installableLatest)
	}
	if !isAuto {
		updateClearAutoHold()
	}
	return nil
}

func updatePrintCheckResult(needsUpdate bool, installableLatest string) {
	if needsUpdate && updateStandaloneSigningBlocked() {
		fmt.Printf("ssg %s is available (you have %s), but this build cannot verify updates.\nReinstall to update: %s\n",
			installableLatest, Version, updateSigningReinstallHint)
	} else if needsUpdate {
		fmt.Printf("ssg %s is available (you have %s).\nRun: ssg update\n", installableLatest, Version)
	} else {
		fmt.Printf("ssg %s is already up to date.\n", Version)
	}
}

func updateIsManualInstallMethod(installMethod string) bool {
	switch installMethod {
	case "brew", "pip", "store", "unknown":
		return true
	}
	return false
}

func updateRunManualMethod(isAuto bool, installMethod, execPath, installableLatest string) error {
	if isAuto {
		osExit(0)
		return nil
	}
	upgradeCmd := updateManualUpdateCommand(installMethod)
	fmt.Printf("\nssg %s is available (you have %s).\n"+
		"Detected %s-installed binary at %s.\n"+
		"Update with:\n  %s\n", installableLatest, Version, installMethod, execPath, upgradeCmd)
	return nil
}

var updatePerformFn = updatePerform

func updatePackageManagerUpdate(installMethod, cdnLatest string, force bool) error {
	if updateIsNewerVersion(Version, cdnLatest) {
		fmt.Printf("Updating ssg %s → %s via %s...\n", Version, cdnLatest, installMethod)
	} else {
		fmt.Printf("Reinstalling ssg %s via %s...\n", cdnLatest, installMethod)
	}
	outcome := updatePerformFn(cdnLatest, force)
	switch outcome.Status {
	case "updated":
		fmt.Printf("\nssg updated to %s.\n", updateOrUnknownParen(outcome.InstalledVersion))
		restartPath := outcome.NewBinaryPath
		if restartPath == "" {
			restartPath = updateExecPath()
		}
		return updateRestartServeIfRunning(restartPath, cdnLatest)
	case "noop":
		fmt.Printf("\nssg is already on %s.\n", outcome.TargetVersion)
		return nil
	default:
		cmd := updateInstallCommands[installMethod]
		retry := fmt.Sprintf("%s %s%s @sigmashake/ssg@%s",
			cmd.bin, strings.Join(cmd.args, " "), cmd.forceFlag, cdnLatest)
		reinstallHint := updateInstallShCmd
		if runtime.GOOS == "windows" {
			reinstallHint = updateInstallPs1Cmd
		}
		msg := outcome.Error
		if msg == "" {
			msg = "update failed (status: " + outcome.Status + ")"
		}
		fmt.Fprintf(os.Stderr,
			"\n[ssg] Update via %s failed: %s\n"+
				"[ssg] Try the package manager directly:\n"+
				"  %s\n"+
				"[ssg] Or reinstall via the CDN installer (note: a package-manager\n"+
				"      launcher earlier on PATH will shadow a CDN install):\n"+
				"  %s\n", installMethod, msg, retry, reinstallHint)
		osExit(1)
		return nil
	}
}

func updateOrUnknown(v string) string {
	if v == "" {
		return "(could not read)"
	}
	return v
}

func updateOrUnknownParen(v string) string {
	if v == "" {
		return "(unknown)"
	}
	return v
}

func updateRollbackUnsupportedError(targetVersion, installMethod string) error {
	if installMethod == "store" {
		return fmt.Errorf("rollback to %s is managed by the Microsoft Store; use the store update history to change versions", targetVersion)
	}
	return fmt.Errorf("rollback to %s is not supported for %s installs; reinstall from %s or your package manager", targetVersion, installMethod, updateInstallShURL)
}

func updateManualUpdateCommand(installMethod string) string {
	switch installMethod {
	case "brew":
		return "brew upgrade ssg"
	case "pip":
		return "pip install --upgrade ssg"
	case "store":
		return "This install is store-managed. Use the Microsoft Store update history to change versions."
	default:
		return "the SigmaShake installer at " + updateInstallShURL + "\n" +
			"         (SigmaShake Desktop users: update via the installer)"
	}
}

func updateExecPath() string {
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return config.SSGBinary()
}

func updatePlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return runtime.GOOS
	}
}

func updateArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	default:
		return runtime.GOARCH
	}
}

type updateParsedVersion struct {
	major, minor, patch int
	prerelease          string
	hasPrerelease       bool
}

func updateParseVersion(v string) updateParsedVersion {
	if plus := strings.IndexByte(v, '+'); plus != -1 {
		v = v[:plus]
	}
	dash := strings.IndexByte(v, '-')
	core := v
	pre := ""
	has := false
	if dash != -1 {
		core = v[:dash]
		pre = v[dash+1:]
		has = true
	}
	parts := strings.Split(core, ".")
	atoi := func(idx int) int {
		if idx >= len(parts) {
			return 0
		}
		n, _ := strconv.Atoi(parts[idx])
		return n
	}
	return updateParsedVersion{major: atoi(0), minor: atoi(1), patch: atoi(2), prerelease: pre, hasPrerelease: has}
}

var updatePrereleaseOrdinalRe = lazyRe(`\.(\d+)$`)

func updatePrereleaseOrdinal(pre string) int {
	m := updatePrereleaseOrdinalRe().FindStringSubmatch(pre)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func updateIsNewerVersion(current, latest string) bool {
	c := updateParseVersion(current)
	l := updateParseVersion(latest)
	if l.major != c.major {
		return l.major > c.major
	}
	if l.minor != c.minor {
		return l.minor > c.minor
	}
	if l.patch != c.patch {
		return l.patch > c.patch
	}
	if c.hasPrerelease && !l.hasPrerelease {
		return true
	}
	if !c.hasPrerelease && l.hasPrerelease {
		return false
	}
	if c.hasPrerelease && l.hasPrerelease {
		return updatePrereleaseOrdinal(l.prerelease) > updatePrereleaseOrdinal(c.prerelease)
	}
	return false
}

func updateIsDowngrade(current, target string) bool {
	return current != target && !updateIsNewerVersion(current, target)
}

func updateCheckHalt() string {
	body, err := updateHTTPGetJSON(updateCDNHaltJSON, updateCheckTimeoutMS)
	if err != nil {
		return ""
	}
	var h struct {
		Halt    bool   `json:"halt"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &h) != nil || !h.Halt {
		return ""
	}
	if strings.TrimSpace(h.Message) != "" {
		return h.Message
	}
	return "ssg update is temporarily halted by SigmaShake. Please try again shortly."
}

func updateFetchLatestVersion() (string, error) {
	body, err := updateHTTPGetJSON(updateCDNLatestJSON, updateCheckTimeoutMS)
	if err != nil {
		return "", err
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &m) != nil || m.Version == "" {
		return "", fmt.Errorf("CDN response missing version")
	}
	if !updateSemverRe().MatchString(m.Version) {
		return "", fmt.Errorf("CDN returned a non-semver version: %s", updateClip(m.Version, 64))
	}
	return m.Version, nil
}

func updateFetchPlatformLatestVersion(coordinatorFallback string) string {
	return coordinatorFallback
}

func updateHTTPGetJSON(url string, timeoutMS int) ([]byte, error) {
	client := &http.Client{Timeout: time.Duration(timeoutMS) * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func updateDetectInstallMethod(execPath string) string {
	if strings.Contains(strings.ToLower(execPath), `\windowsapps\`) {
		return "store"
	}
	if updatePathHasAny(execPath, "/Cellar/", "/opt/homebrew/", "/home/linuxbrew/") {
		return "brew"
	}
	if strings.Contains(execPath, "/site-packages/") {
		return "pip"
	}
	if updatePathIsPnpm(execPath) {
		return "pnpm"
	}
	if updatePathIsYarn(execPath) {
		return "yarn"
	}
	if updatePathIsNpm(execPath) {
		return "npm"
	}

	if updateProgramsSsgRe().MatchString(execPath) || strings.Contains(execPath, "/.local/bin/") {
		return "standalone"
	}
	return "unknown"
}

func updatePathHasAny(execPath string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(execPath, sub) {
			return true
		}
	}
	return false
}

func updatePathIsPnpm(execPath string) bool {
	if pnpmBin := updateResolvePnpmGlobalBin(); pnpmBin != "" && updatePathStartsWith(execPath, pnpmBin) {
		return true
	}
	if pnpmHome := os.Getenv("PNPM_HOME"); pnpmHome != "" && updatePathStartsWith(execPath, pnpmHome) {
		return true
	}
	return updatePathHasAny(execPath, "/.local/share/pnpm/", "/Library/pnpm/", `\pnpm\`, "/pnpm-global/")
}

func updatePathIsYarn(execPath string) bool {
	if yarnBin := updateResolveYarnGlobalBin(); yarnBin != "" && updatePathStartsWith(execPath, yarnBin) {
		return true
	}
	return updatePathHasAny(execPath, "/.yarn/bin/", "/.yarn/global/", "/.config/yarn/global/",
		`\Yarn\bin\`, `\Yarn\Data\global\`)
}

func updatePathIsNpm(execPath string) bool {
	if npmBin := updateResolveNpmGlobalBin(); npmBin != "" && updatePathStartsWith(execPath, npmBin) {
		return true
	}
	return updatePathHasAny(execPath, "/.npm-global/", `\.npm-global\`, "/npm/bin/", `\npm\node_modules\`) ||
		updateNodeModulesBinRe().MatchString(execPath)
}

var updateNodeModulesBinRe = lazyRe(`[/\\]node_modules[/\\](@[^/\\]+[/\\])?[^/\\]+[/\\]bin[/\\]`)
var updateProgramsSsgRe = lazyRe(`(?i)\\programs\\ssg\\`)

func updatePathStartsWith(execPath, dir string) bool {
	if dir == "" {
		return false
	}
	return strings.HasPrefix(execPath, dir+"/") ||
		strings.HasPrefix(execPath, dir+`\`) ||
		execPath == dir
}

func updateResolveNpmGlobalBin() string {
	c := exec.Command("npm", "prefix", "-g")
	winhide.Hide(c)
	out, err := c.Output()
	if err != nil {
		return ""
	}
	prefix := strings.TrimSpace(string(out))
	if prefix == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return prefix
	}
	return filepath.Join(prefix, "bin")
}

func updateResolvePnpmGlobalBin() string {
	c := exec.Command("pnpm", "bin", "-g")
	winhide.Hide(c)
	out, err := c.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func updateResolveYarnGlobalBin() string {
	c := exec.Command("yarn", "global", "bin")
	winhide.Hide(c)
	out, err := c.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func updateResolveNewBinary(manager string) string {
	var dir string
	switch manager {
	case "npm":
		dir = updateResolveNpmGlobalBin()
	case "pnpm":
		dir = updateResolvePnpmGlobalBin()
	case "yarn":
		dir = updateResolveYarnGlobalBin()
	}
	if dir == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"ssg.cmd", "ssg"} {
			candidate := filepath.Join(dir, name)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		return ""
	}
	candidate := filepath.Join(dir, "ssg")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

func updateParseVersionOutput(stdout string) string {
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	last := ""
	if len(lines) > 0 {
		last = strings.TrimSpace(lines[len(lines)-1])
	}
	m := regexp.MustCompile(`(\d+\.\d+\.\d+(?:-[\w.]+)?)`).FindStringSubmatch(last)
	if m == nil {
		return ""
	}
	return m[1]
}

func updateReadBinaryVersion(ssgBin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), updateVersionProbeTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, ssgBin, "--version")
	winhide.Hide(c)
	c.WaitDelay = time.Second
	out, err := c.Output()
	if err != nil {
		return updateParseVersionOutput(string(out))
	}
	return updateParseVersionOutput(string(out))
}

var updateVersionProbeTimeout = 15 * time.Second

var updateStandaloneVersionProbe = updateReadBinaryVersion

func updateCoordinatorRootFromLauncher(launcherPath string) string {
	root, _ := updateLauncherRoot(launcherPath)
	return root
}

func updateLauncherRoot(launcherPath string) (root string, flat bool) {
	real, err := filepath.EvalSymlinks(launcherPath)
	if err != nil {
		return "", false
	}
	parent := filepath.Dir(real)
	if filepath.Base(parent) != "bin" {
		return parent, true
	}
	return filepath.Clean(filepath.Join(parent, "..")), false
}

func updateFindNestedPlatformPkg(launcherPath, platformPkg string) string {
	root, flat := updateLauncherRoot(launcherPath)
	if root == "" {
		return ""
	}
	if flat {
		root = filepath.Join(root, "node_modules", "@sigmashake", "ssg")
	}
	nested := filepath.Join(root, "node_modules", platformPkg)
	if _, err := os.Stat(filepath.Join(nested, "package.json")); err == nil {
		return nested
	}
	return ""
}

func updateReadPlatformPkgVersion(pkgDir string) string {
	raw, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	return m.Version
}

func updateReadInstalledPlatformVersion(launcherPath, platformPkg string) string {
	root := updateCoordinatorRootFromLauncher(launcherPath)
	candidates := []string{}
	if root != "" {
		candidates = append(candidates,
			filepath.Join(root, "node_modules", platformPkg),
			filepath.Join(filepath.Dir(filepath.Dir(root)), platformPkg),
		)
	}
	best := ""
	for _, dir := range candidates {
		v := updateReadPlatformPkgVersion(dir)
		if v == "" {
			continue
		}
		if best == "" || updateIsNewerVersion(best, v) {
			best = v
		}
	}
	return best
}

func updateReadCoordinatorPlatformPin(launcherPath, platformPkg string) string {
	root := updateCoordinatorRootFromLauncher(launcherPath)
	if root == "" {
		return ""
	}
	manifestPath := filepath.Join(root, "package.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return ""
	}
	var manifest struct {
		Name                 string            `json:"name"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	if manifest.Name != "@sigmashake/ssg" {
		return ""
	}
	pin, ok := manifest.OptionalDependencies[platformPkg]
	if !ok {
		return ""
	}
	if updateExactPinRe().MatchString(pin) {
		return pin
	}
	return ""
}

func updateServePidPath() string {
	return config.ServePidPath()
}

const updateServeSystemdUnitName = lifecycle.ServeSystemdUnitName

func updateServeSystemdUnitPath() string {
	return filepath.Join(config.Home(), ".config", "systemd", "user", updateServeSystemdUnitName)
}

func updateServeStableLauncher(newBinaryPath string) string {
	shim := config.Path("bin", "ssg")
	if fi, err := os.Stat(shim); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
		return shim
	}
	if strings.TrimSpace(newBinaryPath) != "" {
		return newBinaryPath
	}
	return updateExecPath()
}

func updateSystemdExecArg(path string) string {
	if path == "" || strings.ContainsAny(path, "\r\n") {
		return ""
	}
	escapedPath := strings.ReplaceAll(path, "%", "%%")
	if !strings.ContainsAny(path, " \t\"\\") {
		return escapedPath
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(escapedPath)
	return `"` + escaped + `"`
}

func updateIsServeLauncherToken(token string) bool {
	if strings.HasPrefix(token, "-") || strings.HasPrefix(token, "+") ||
		strings.HasPrefix(token, "!") || strings.HasPrefix(token, "@") ||
		strings.HasPrefix(token, ":") {
		return false
	}
	base := filepath.Base(filepath.Clean(token))
	switch base {
	case "ssg", "ssg.exe", "ssg-go", "ssg-go.exe":
		return true
	}
	return false
}

func updateSystemdExecToken(value string, start int) (string, int, bool) {
	var st updateExecScanState
	i := start
	for i < len(value) {
		switch st.step(value[i]) {
		case updateExecScanFail:
			return "", i, false
		case updateExecScanDone:
			return st.b.String(), i, true
		}
		i++
	}
	if st.quote != 0 || st.escaped || st.b.Len() == 0 {
		return "", i, false
	}
	return st.b.String(), i, true
}

type updateExecScanResult int

const (
	updateExecScanMore updateExecScanResult = iota
	updateExecScanDone
	updateExecScanFail
)

type updateExecScanState struct {
	b       strings.Builder
	quote   byte
	escaped bool
}

func (s *updateExecScanState) step(c byte) updateExecScanResult {
	if s.escaped {
		s.b.WriteByte(c)
		s.escaped = false
		return updateExecScanMore
	}
	if s.quote != 0 {
		s.stepQuoted(c)
		return updateExecScanMore
	}
	switch c {
	case '\'', '"':
		s.quote = c
	case '\\':
		s.escaped = true
	case ' ', '\t':
		if s.b.Len() == 0 {
			return updateExecScanFail
		}
		return updateExecScanDone
	default:
		s.b.WriteByte(c)
	}
	return updateExecScanMore
}

func (s *updateExecScanState) stepQuoted(c byte) {
	switch {
	case c == '\\':
		s.escaped = true
	case c == s.quote:
		s.quote = 0
	default:
		s.b.WriteByte(c)
	}
}

func updateServeExecSuffix(execStartLine string) (string, bool) {
	value := strings.TrimSpace(strings.TrimPrefix(execStartLine, "ExecStart="))
	first, firstEnd, ok := updateSystemdExecToken(value, 0)
	if !ok || !updateIsServeLauncherToken(first) {
		return "", false
	}
	secondStart := firstEnd
	for secondStart < len(value) && (value[secondStart] == ' ' || value[secondStart] == '\t') {
		secondStart++
	}
	second, _, ok := updateSystemdExecToken(value, secondStart)
	if !ok || second != "serve" {
		return "", false
	}
	return value[firstEnd:], true
}

const updateSystemdSupervisorEnvLine = "Environment=SSG_SUPERVISOR=systemd-user"

func updateRepairServeSystemdUnit(newBinaryPath string) {
	if runtime.GOOS != "linux" {
		return
	}
	unitPath := updateServeSystemdUnitPath()
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	launcher := updateSystemdExecArg(updateServeStableLauncher(newBinaryPath))
	if launcher == "" {
		return
	}
	lines := strings.Split(string(raw), "\n")
	changed, execUnderstood := updateRewriteExecStartLine(lines, launcher)
	if execUnderstood {
		if newLines, envChanged := updateEnsureSupervisorEnvLine(lines); envChanged {
			lines = newLines
			changed = true
		}
	}
	if !changed {
		return
	}
	if err := atomicWrite(unitPath, strings.Join(lines, "\n")); err != nil {
		return
	}
	if os.Getenv("SIGMASHAKE_TEST_DIR") != "" {
		return
	}
	autostartRunQuiet("systemctl", "--user", "daemon-reload")
}

func updateRewriteExecStartLine(lines []string, launcher string) (changed, execUnderstood bool) {
	for i, line := range lines {
		if !strings.HasPrefix(line, "ExecStart=") {
			continue
		}
		suffix, ok := updateServeExecSuffix(line)
		if !ok {
			return false, false
		}
		normSuffix, _ := updateNormalizeExecSuffix(suffix)
		desired := "ExecStart=" + launcher + normSuffix
		if line != desired {
			lines[i] = desired
			changed = true
		}
		return changed, true
	}
	return false, false
}

func updateNormalizeExecSuffix(suffix string) (string, bool) {
	trimmed := strings.TrimLeft(suffix, " \t")
	var kept []string
	changed := false
	i := 0
	for i < len(trimmed) {
		token, end, ok := updateSystemdExecToken(trimmed, i)
		if !ok {
			return suffix, false
		}
		switch {
		case token == "--port":
			end = updatePortValueEnd(trimmed, end)
			changed = true
		case strings.HasPrefix(token, "--port="):
			changed = true
		default:
			kept = append(kept, token)
		}
		i = updateSkipBlanks(trimmed, end)
	}
	if !changed {
		return suffix, false
	}
	if len(kept) == 0 {
		return "", true
	}
	return " " + strings.Join(kept, " "), true
}

func updateSkipBlanks(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func updatePortValueEnd(trimmed string, end int) int {
	valStart := updateSkipBlanks(trimmed, end)
	if valStart < len(trimmed) {
		if _, valEnd, valOK := updateSystemdExecToken(trimmed, valStart); valOK {
			return valEnd
		}
	}
	return end
}

func updateEnsureSupervisorEnvLine(lines []string) ([]string, bool) {
	for i, line := range lines {
		if strings.HasPrefix(line, "Environment=SSG_SUPERVISOR=") {
			if line == updateSystemdSupervisorEnvLine {
				return lines, false
			}
			out := append([]string{}, lines[:i]...)
			out = append(out, updateSystemdSupervisorEnvLine)
			out = append(out, lines[i+1:]...)
			return out, true
		}
	}
	for i, line := range lines {
		if strings.HasPrefix(line, "ExecStart=") {
			out := append([]string{}, lines[:i]...)
			out = append(out, updateSystemdSupervisorEnvLine)
			out = append(out, lines[i:]...)
			return out, true
		}
	}
	return lines, false
}

func requestServeReexec(port int, operationID, binaryPath string) (ok bool, caveat string) {
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	payload, _ := json.Marshal(map[string]string{
		"operation_id": operationID,
		"binary_path":  binaryPath,
	})
	req, err := http.NewRequest(http.MethodPost, base+"/api/internal/reexec", bytes.NewReader(payload))
	if err != nil {
		return false, fmt.Sprintf("could not build reexec request for port %d: %v", port, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := dashReadTokenFile(); tok != nil && tok.Token != "" {
		req.Header.Set("X-SigmaShake-Token", tok.Token)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Sprintf("reexec endpoint on port %d unreachable: %v", port, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		caveat = fmt.Sprintf("reexec endpoint on port %d returned HTTP %d", port, resp.StatusCode)
		if detail := reexecRefusalDetail(resp.Body); detail != "" {
			caveat += " (" + detail + ")"
		}
		return false, caveat
	}
	return true, ""
}

func reexecRefusalDetail(body io.Reader) string {
	var refusal struct {
		Error string `json:"error"`
		Hint  string `json:"hint"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&refusal); err != nil {
		return ""
	}
	errText := updateSanitizeHint(refusal.Error)
	hintText := updateSanitizeHint(refusal.Hint)
	switch {
	case errText != "" && hintText != "":
		return errText + ": " + hintText
	case errText != "":
		return errText
	default:
		return hintText
	}
}

func updateServeHealthOK(port int) bool {
	_, ok := updateProbeServeHealth(port)
	return ok
}

func updateServeHealthPID(port int) (pid int, ok bool) {
	h, ok := updateProbeServeHealth(port)
	return h.pid, ok
}

func updateStandalone(cdnLatest string, force bool) error {
	previousVersion := Version
	platform := fmt.Sprintf("%s-%s", updatePlatform(), updateArch())
	reinstallHint := updateInstallShCmd
	if runtime.GOOS == "windows" {
		reinstallHint = updateInstallPs1Cmd
	}

	if !updateStandalonePlatforms[platform] {
		fmt.Fprintf(os.Stderr,
			"[ssg] No CDN binary is published for platform %s.\n"+
				"[ssg] Reinstall manually: %s\n", platform, reinstallHint)
		osExit(1)
		return errUpdateAborted
	}

	installDir := updateInstallDirOverride
	if installDir == "" {
		installDir = filepath.Dir(updateExecPath())
	}

	if stopped, aborted := updateStandaloneRefused(cdnLatest, force, platform); stopped {
		if aborted {
			return errUpdateAborted
		}
		return nil
	}

	if updateIsNewerVersion(Version, cdnLatest) {
		fmt.Printf("Updating ssg %s → %s (standalone install at %s)...\n", Version, cdnLatest, installDir)
	} else {
		fmt.Printf("Reinstalling ssg %s (standalone install at %s)...\n", cdnLatest, installDir)
	}

	run := &updateStandaloneRun{
		cdnLatest:       cdnLatest,
		platform:        platform,
		reinstallHint:   reinstallHint,
		installDir:      installDir,
		previousVersion: previousVersion,
	}
	archiveBytes, sigStatus, retainedBinary, ssgDst, ok := run.apply()
	if !ok {
		return errUpdateAborted
	}
	return run.finish(archiveBytes, sigStatus, retainedBinary, ssgDst)
}

func (r *updateStandaloneRun) apply() (archiveBytes []byte, sigStatus, retainedBinary, ssgDst string, ok bool) {
	if !r.makeWorkDir() {
		return nil, "", "", "", false
	}
	archiveBytes, sigStatus, ok = r.fetchVerified()
	if !ok {
		return nil, "", "", "", false
	}
	extract, ok := r.extract(archiveBytes)
	if !ok {
		return nil, "", "", "", false
	}
	retainedBinary, ssgDst, ok = r.place(extract)
	if !ok {
		return nil, "", "", "", false
	}
	return archiveBytes, sigStatus, retainedBinary, ssgDst, true
}

func updateStandaloneRefused(cdnLatest string, force bool, platform string) (stopped, aborted bool) {
	if updateIsDowngrade(Version, cdnLatest) && !force {
		fmt.Fprintf(os.Stderr,
			"[ssg] Refusing to downgrade ssg %s -> %s. Use --force to override.\n", Version, cdnLatest)
		osExit(1)
		return true, true
	}

	if !updateIsNewerVersion(Version, cdnLatest) && !force {
		fmt.Printf("ssg %s is the newest build available for %s.\n", Version, platform)
		return true, false
	}

	if updateSigningBlocked() {
		updateFleetLastFailure = "signature verification failed: " + updateSigningNoKeyReason
		fmt.Fprintf(os.Stderr,
			"\n[ssg] Update failed: signature verification failed: %s\n"+
				"[ssg] Your existing install is untouched.\n"+
				"[ssg] Reinstall manually: %s\n",
			updateSigningNoKeyReason, updateSigningReinstallHint)
		osExit(1)
		return true, true
	}

	if haltMsg := updateCheckHalt(); haltMsg != "" {
		updateFleetLastFailure = "halted: " + haltMsg
		fmt.Fprintf(os.Stderr, "[ssg] %s\n", haltMsg)
		osExit(1)
		return true, true
	}
	return false, false
}

var errUpdateAborted = errors.New("update aborted")

type updateStandaloneRun struct {
	cdnLatest       string
	platform        string
	reinstallHint   string
	installDir      string
	previousVersion string
	work            string
}

func (r *updateStandaloneRun) makeWorkDir() bool {
	r.work = filepath.Join(os.TempDir(), fmt.Sprintf("ssg-update-%d-%d", os.Getpid(), time.Now().UnixMilli()))
	if mkErr := os.MkdirAll(r.work, 0o755); mkErr != nil {
		fmt.Fprintf(os.Stderr, "\n[ssg] Update failed: %s\n[ssg] Your existing install is untouched.\n[ssg] Reinstall manually: %s\n",
			mkErr.Error(), r.reinstallHint)
		osExit(1)
		return false
	}
	return true
}

func (r *updateStandaloneRun) fail(msg string) {
	updateFleetLastFailure = msg
	_ = os.RemoveAll(r.work)
	fmt.Fprintf(os.Stderr,
		"\n[ssg] Update failed: %s\n[ssg] Your existing install is untouched.\n[ssg] Reinstall manually: %s\n",
		msg, r.reinstallHint)
	osExit(1)
}

func (r *updateStandaloneRun) fetchVerified() (archiveBytes []byte, sigStatus string, ok bool) {
	tarballURL := fmt.Sprintf(updateCDNBinaryFmt, r.cdnLatest, r.platform)
	checksumsURL := fmt.Sprintf(updateCDNChecksumsFmt, r.cdnLatest)
	archiveFilename := "ssg-" + r.platform + ".tar.gz"

	archiveBytes, dlErr := updateHTTPGetBytes(tarballURL, 120_000)
	if dlErr != nil {
		r.fail(dlErr.Error())
		return nil, "", false
	}

	checksumsBytes, csErr := updateHTTPGetBytes(checksumsURL, 30_000)
	if csErr != nil {
		r.fail("could not fetch checksums: " + csErr.Error())
		return nil, "", false
	}
	if vErr := updateVerifyCDNChecksum(archiveBytes, checksumsBytes, archiveFilename); vErr != nil {
		r.fail(vErr.Error())
		return nil, "", false
	}

	sigStatus, sigErr := updateVerifySignature(checksumsBytes, r.cdnLatest, r.platform)
	if sigErr != nil {
		r.fail("signature verification failed: " + sigErr.Error())
		return nil, "", false
	}
	return archiveBytes, sigStatus, true
}

func (r *updateStandaloneRun) extract(archiveBytes []byte) (string, bool) {
	archive := filepath.Join(r.work, "ssg.tgz")
	if wErr := os.WriteFile(archive, archiveBytes, 0o644); wErr != nil {
		r.fail(wErr.Error())
		return "", false
	}

	extract := filepath.Join(r.work, "x")
	if mkErr := os.MkdirAll(extract, 0o755); mkErr != nil {
		r.fail(mkErr.Error())
		return "", false
	}
	tar := exec.Command("tar", "xzf", "ssg.tgz", "-C", "x")
	winhide.Hide(tar)
	tar.Dir = r.work
	if tarOut, tErr := tar.CombinedOutput(); tErr != nil {
		r.fail(fmt.Sprintf("tar failed: %s: %s", tErr.Error(), strings.TrimSpace(string(tarOut))))
		return "", false
	}
	return extract, true
}

func (r *updateStandaloneRun) place(extract string) (retainedBinary, ssgDst string, ok bool) {
	ssgName := "ssg"
	if runtime.GOOS == "windows" {
		ssgName = "ssg.exe"
	}
	ssgSrc := filepath.Join(extract, ssgName)
	if _, sErr := os.Stat(ssgSrc); sErr != nil {
		r.fail("tarball missing " + ssgName + " at archive root (expected CDN layout: binary at root)")
		return "", "", false
	}
	ssgDst = filepath.Join(r.installDir, ssgName)

	if rp, rErr := updateRetainPreviousBinary(r.installDir, ssgName); rErr != nil {
		if updateFleetTaskActive {
			r.fail("could not keep the previous version for rollback: " + rErr.Error())
			return "", "", false
		}
		if !os.IsNotExist(rErr) {
			fmt.Fprintf(os.Stderr, "[ssg] Warning: could not retain previous version for rollback: %s\n", rErr.Error())
		}
	} else {
		retainedBinary = rp
	}

	if pErr := updatePlaceFileAtomically(ssgSrc, ssgDst); pErr != nil {
		r.fail(pErr.Error())
		return "", "", false
	}

	publicSrc := filepath.Join(extract, "public")
	if _, sErr := os.Stat(publicSrc); sErr == nil {
		publicDst := filepath.Join(r.installDir, "public")
		_ = os.RemoveAll(publicDst)
		_ = updateCopyDir(publicSrc, publicDst)
	}

	_ = os.RemoveAll(r.work)
	return retainedBinary, ssgDst, true
}

func (r *updateStandaloneRun) finish(archiveBytes []byte, sigStatus, retainedBinary, ssgDst string) error {
	updateSweepStaleArtifacts(r.installDir)

	installed := updateStandaloneVersionProbe(updateExecPath())
	if installed != r.cdnLatest {
		return r.versionMismatch(installed, retainedBinary, ssgDst)
	}

	fmt.Printf("\nssg updated to %s.\n", r.cdnLatest)

	if retainedBinary != "" {
		if wErr := updateWriteRollbackState(updateRollbackState{
			PreviousVersion: r.previousVersion,
			InstallMethod:   "standalone",
			RetainedBinary:  retainedBinary,
			RecordedAt:      time.Now().UTC(),
		}); wErr != nil {
			fmt.Fprintf(os.Stderr, "[ssg] Warning: could not record rollback state: %s\n", wErr.Error())
		}
	}

	archiveSum := sha256.Sum256(archiveBytes)
	reexecPID, serveBootID := updateHistoryRestartInfo()
	updateAppendHistory(updateHistoryEntry{
		TS:          time.Now().UTC().Format(time.RFC3339),
		OldVersion:  r.previousVersion,
		NewVersion:  r.cdnLatest,
		SHA256:      hex.EncodeToString(archiveSum[:]),
		SigVerified: sigStatus,
		ApplyMethod: "standalone",
		ReexecPID:   reexecPID,
		ServeBootID: serveBootID,
	})

	err := updateRestartServeFn(updateExecPath(), r.cdnLatest)
	if err != nil && updateFleetTaskActive {
		fmt.Fprintln(os.Stderr, "[ssg] the dashboard was not restarted; the daemon restarts itself")
		return nil
	}
	return err
}

func (r *updateStandaloneRun) versionMismatch(installed, retainedBinary, ssgDst string) error {
	msg := fmt.Sprintf("binary version mismatch after update: expected %s, installed %s", r.cdnLatest, updateOrUnknownParen(installed))
	if updateFleetTaskActive && retainedBinary != "" {
		if rErr := updatePlaceFileAtomically(retainedBinary, ssgDst); rErr != nil {
			msg += "; the previous binary was NOT restored: " + rErr.Error()
		} else {
			msg += "; the previous binary was restored"
		}
	}
	updateFleetLastFailure = msg
	fmt.Fprintf(os.Stderr,
		"\n[ssg] Update failed: %s\n[ssg] Dashboard was not restarted.\n[ssg] Reinstall manually: %s\n",
		msg, r.reinstallHint)
	return fmt.Errorf("%s", msg)
}

func updateURLLabel(rawURL string) string {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	trimmed := strings.TrimRight(u.Path, "/")
	if base := trimmed[strings.LastIndex(trimmed, "/")+1:]; base != "" {
		return base
	}
	return rawURL
}

func updateHTTPGetBytes(url string, timeoutMS int) ([]byte, error) {
	client := &http.Client{Timeout: time.Duration(timeoutMS) * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, updateURLLabel(url))
	}
	return io.ReadAll(resp.Body)
}

func updateVerifyCDNChecksum(archive, checksums []byte, archiveFilename string) error {
	want := ""
	for _, line := range strings.Split(strings.TrimSpace(string(checksums)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if fields[1] == archiveFilename {
			want = fields[0]
			break
		}
	}
	if want == "" {
		return fmt.Errorf("checksums file has no entry for %s — refusing to install", archiveFilename)
	}
	got := sha256.Sum256(archive)
	gotHex := hex.EncodeToString(got[:])
	if gotHex != want {
		return fmt.Errorf("SHA-256 mismatch for %s — refusing to install\n  expected: %s\n  got:      %s",
			archiveFilename, want, gotHex)
	}
	return nil
}

func updatePlaceFileAtomically(src, dest string) error {
	pid := os.Getpid()
	staged := fmt.Sprintf("%s.new-%d", dest, pid)
	if err := updateCopyFile(src, staged); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(dest); err == nil {
			if rErr := os.Rename(dest, fmt.Sprintf("%s.old-%d", dest, pid)); rErr != nil {
				_ = os.Remove(staged)
				return rErr
			}
		}
	}
	if err := os.Rename(staged, dest); err != nil {
		_ = os.Remove(staged)
		return err
	}
	return nil
}

func updateCopyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, cErr := io.Copy(out, in); cErr != nil {
		out.Close()
		return cErr
	}
	return out.Close()
}

func updateCopyDir(src, dest string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rErr := filepath.Rel(src, path)
		if rErr != nil {
			return rErr
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		return updateCopyFile(path, target)
	})
}

var updateStaleArtifactRe = lazyRe(`\.(new|old)-\d+$`)

func updateSweepStaleArtifacts(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if updateStaleArtifactRe().MatchString(e.Name()) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

type updateOutcome struct {
	Status           string `json:"status"`
	InstallMethod    string `json:"installMethod"`
	TargetVersion    string `json:"targetVersion"`
	InstalledVersion string `json:"installedVersion"`
	NewBinaryPath    string `json:"newBinaryPath"`
	Error            string `json:"error,omitempty"`
}

func updatePerform(targetVersion string, force bool) updateOutcome {
	installMethod := updateDetectInstallMethod(updateExecPath())

	if out, stop := updatePerformPrecheck(installMethod, targetVersion, force); stop {
		return out
	}

	cmd := updateInstallCommands[installMethod]

	coordArgs := append(updateManagerArgs(cmd, force), "@sigmashake/ssg@"+targetVersion)
	if ok, code, stderr := updateSpawnInstall(cmd.bin, coordArgs); !ok {
		return updateOutcome{
			Status:           "failed",
			InstallMethod:    installMethod,
			TargetVersion:    targetVersion,
			InstalledVersion: updateReadBinaryVersionSafe(installMethod),
			NewBinaryPath:    updateResolveNewBinary(installMethod),
			Error:            fmt.Sprintf("%s install failed (exit %d): %s", installMethod, code, updateClip(stderr, 300)),
		}
	}

	installedVersion, failure := updatePerformVerifyPlatform(installMethod, targetVersion, cmd, force)
	if failure != nil {
		return *failure
	}

	if wErr := updateWriteRollbackState(updateRollbackState{
		PreviousVersion: Version,
		InstallMethod:   installMethod,
		RecordedAt:      time.Now().UTC(),
	}); wErr != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not record rollback state: %s\n", wErr.Error())
	}

	reexecPID, serveBootID := updateHistoryRestartInfo()
	updateAppendHistory(updateHistoryEntry{
		TS:          time.Now().UTC().Format(time.RFC3339),
		OldVersion:  Version,
		NewVersion:  installedVersion,
		SigVerified: updateSigStatusInert,
		ApplyMethod: installMethod,
		ReexecPID:   reexecPID,
		ServeBootID: serveBootID,
	})

	return updateOutcome{
		Status:           "updated",
		InstallMethod:    installMethod,
		TargetVersion:    targetVersion,
		InstalledVersion: installedVersion,
		NewBinaryPath:    updateResolveNewBinary(installMethod),
	}
}

func updateManagerArgs(cmd updateInstallCommand, force bool) []string {
	args := append([]string{}, cmd.args...)
	if force && strings.TrimSpace(cmd.forceFlag) != "" {
		args = append(args, strings.TrimSpace(cmd.forceFlag))
	}
	return args
}

func updatePerformFailed(installMethod, targetVersion, errMsg string) updateOutcome {
	return updateOutcome{
		Status:           "failed",
		InstallMethod:    installMethod,
		TargetVersion:    targetVersion,
		InstalledVersion: Version,
		Error:            errMsg,
	}
}

func updatePerformPrecheck(installMethod, targetVersion string, force bool) (out updateOutcome, stop bool) {
	if !updateSemverRe().MatchString(targetVersion) {
		clip := targetVersion
		if len(clip) > 64 {
			clip = clip[:64]
		}
		return updatePerformFailed(installMethod, targetVersion, "refusing to install non-semver target version: "+clip), true
	}

	switch installMethod {
	case "brew", "pip", "store", "standalone", "unknown":
		return updateOutcome{
			Status:           "unsupported",
			InstallMethod:    installMethod,
			TargetVersion:    targetVersion,
			InstalledVersion: Version,
		}, true
	}

	if Version == targetVersion && !force {
		return updateOutcome{
			Status:           "noop",
			InstallMethod:    installMethod,
			TargetVersion:    targetVersion,
			InstalledVersion: Version,
			NewBinaryPath:    updateResolveNewBinary(installMethod),
		}, true
	}

	if updateIsDowngrade(Version, targetVersion) && !force {
		return updatePerformFailed(installMethod, targetVersion,
			fmt.Sprintf("refusing to downgrade ssg %s -> %s; use --force to override", Version, targetVersion)), true
	}

	if haltMsg := updateCheckHalt(); haltMsg != "" {
		return updatePerformFailed(installMethod, targetVersion, haltMsg), true
	}
	return updateOutcome{}, false
}

func updatePerformVerifyPlatform(installMethod, targetVersion string, cmd updateInstallCommand, force bool) (string, *updateOutcome) {
	platformPkg := fmt.Sprintf("@sigmashake/ssg-%s-%s", updatePlatform(), updateArch())
	launcher := updateResolveNewBinary(installMethod)
	expectedVersion := targetVersion
	if launcher != "" {
		if pin := updateReadCoordinatorPlatformPin(launcher, platformPkg); pin != "" {
			expectedVersion = pin
		}
	}
	installedVersion := updatePerformInstalledVersion(installMethod, launcher, platformPkg)
	if installedVersion == expectedVersion {
		return installedVersion, nil
	}
	healArgs := append(updateManagerArgs(cmd, force), platformPkg+"@"+expectedVersion)
	healOK, healCode, healStderr := updateSpawnInstall(cmd.bin, healArgs)
	if launcher != "" {
		if nested := updateFindNestedPlatformPkg(launcher, platformPkg); nested != "" {
			_ = os.RemoveAll(nested)
		}
	}
	installedVersion = updatePerformInstalledVersion(installMethod, launcher, platformPkg)
	if healOK && installedVersion == expectedVersion {
		return installedVersion, nil
	}
	errMsg := ""
	if healOK {
		reports := ""
		if installedVersion != "" {
			reports = fmt.Sprintf(" (reports %s)", installedVersion)
		}
		errMsg = fmt.Sprintf("binary did not reach %s%s", expectedVersion, reports)
	} else {
		errMsg = fmt.Sprintf("platform package install failed (exit %d): %s", healCode, updateClip(healStderr, 300))
	}
	return installedVersion, &updateOutcome{
		Status:           "failed",
		InstallMethod:    installMethod,
		TargetVersion:    targetVersion,
		InstalledVersion: installedVersion,
		NewBinaryPath:    launcher,
		Error:            errMsg,
	}
}

func updateSpawnInstall(bin string, args []string) (bool, int, string) {
	cmd := exec.Command(bin, args...)
	winhide.Hide(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return true, 0, stderr.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return false, ee.ExitCode(), stderr.String()
	}
	return false, -1, err.Error()
}

func updateReadBinaryVersionSafe(manager string) string {
	bin := updateResolveNewBinary(manager)
	if bin == "" {
		return ""
	}
	return updateReadBinaryVersion(bin)
}

func updatePerformInstalledVersion(manager, launcher, platformPkg string) string {
	if launcher != "" {
		if v := updateReadInstalledPlatformVersion(launcher, platformPkg); v != "" {
			return v
		}
	}
	return updateReadBinaryVersionSafe(manager)
}

func updateClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

type updateFleetTaskResult struct {
	FleetTask string `json:"fleet_task"`
	Status    string `json:"status"`
	Detail    string `json:"detail,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
	Message   string `json:"message,omitempty"`
}

var (
	updateFleetTaskIDRe = lazyRe(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	updateFleetTargetRe = lazyRe(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?$`)
)

type updateFleetTaskOpts struct {
	Floor           string
	AllowDevReplace bool
}

var updateFleetTaskActive bool

var updateFleetLastFailure string

var (
	updateStandaloneFn         = updateStandalone
	updateFleetInstallMethodFn = func() string { return updateDetectInstallMethod(updateExecPath()) }
	updateRestartServeFn       = updateRestartServeIfRunning
)

func init() {
	fleetmanage.SetSigningKeyCheck(func() bool { return strings.TrimSpace(UpdateSigningPublicKeyHex) != "" })
}

type updateFleetTaskExit struct{ code int }

func updateFleetFailureDetail(reason string) string {
	switch {
	case strings.HasPrefix(reason, "signature verification failed"):
		return "signature_failed"
	case strings.HasPrefix(reason, "halted"):
		return "halted"
	case strings.Contains(reason, "checksum"):
		return "checksum_failed"
	}
	return "update_failed"
}

func updateFleetEnvelopeRefusal(res *updateFleetTaskResult, target string, opts updateFleetTaskOpts) (detail, msg string) {
	switch {
	case !updateFleetTaskIDRe().MatchString(res.FleetTask):
		res.FleetTask = "invalid"
		return "update_failed", "the task id is not valid"
	case !updateFleetTargetRe().MatchString(target):
		return "bad_envelope", "the target is not a concrete semver version"
	case opts.Floor == "":
		return "", ""
	case !updateFleetTargetRe().MatchString(opts.Floor):
		return "bad_envelope", "the floor is not a concrete semver version"
	case updateIsDowngrade(opts.Floor, target):
		return "downgrade_refused", "the target is older than the floor version"
	}
	return "", ""
}

func updateFleetDevRefusal(opts updateFleetTaskOpts) (detail, msg string) {
	if updateIsDevBuild() && !opts.AllowDevReplace {
		return "dev_build", "the running build is a dev build and the directive does not allow a replace"
	}
	return "", ""
}

func updateFleetTaskRun(target, taskID string, opts updateFleetTaskOpts) (res updateFleetTaskResult) {
	res = updateFleetTaskResult{FleetTask: taskID, From: Version, To: target}
	failWith := func(detail, msg string) updateFleetTaskResult {
		res.Status, res.Detail, res.Message = "failed", detail, msg
		return res
	}
	if detail, msg := updateFleetEnvelopeRefusal(&res, target, opts); detail != "" {
		return failWith(detail, msg)
	}
	if strings.TrimSpace(UpdateSigningPublicKeyHex) == "" {
		return failWith("signing_key_absent", "this build cannot verify an update signature")
	}
	if m := updateFleetInstallMethodFn(); m != "standalone" {
		return failWith("install_method_unsupported", "a fleet update needs a standalone install, found: "+m)
	}
	switch {
	case updateIsDowngrade(Version, target):
		return failWith("downgrade_refused", "the target is older than the running version")
	case Version == target:
		res.Status, res.Detail = "applied", "applied"
		return res
	}
	if detail, msg := updateFleetDevRefusal(opts); detail != "" {
		return failWith(detail, msg)
	}

	updateFleetTaskActive = true
	updateFleetLastFailure = ""
	oldExit := osExit
	osExit = func(code int) { panic(updateFleetTaskExit{code: code}) }
	defer func() {
		osExit = oldExit
		updateFleetTaskActive = false
		if p := recover(); p != nil {
			res = updateFleetTaskRecovered(p, res)
		}
	}()
	if err := updateStandaloneFn(target, false); err != nil {
		return failWith(updateFleetFailureDetail(err.Error()), updateClip(err.Error(), 200))
	}
	res.Status, res.Detail = "applied", "applied"
	return res
}

func updateFleetTaskRecovered(p any, res updateFleetTaskResult) updateFleetTaskResult {
	ex, ok := p.(updateFleetTaskExit)
	if !ok {
		panic(p)
	}
	reason := updateClip(updateFleetLastFailure, 200)
	if reason == "" {
		reason = fmt.Sprintf("the update stopped with exit code %d", ex.code)
	}
	res.Status, res.Detail, res.Message = "failed", updateFleetFailureDetail(updateFleetLastFailure), reason
	return res
}

func updateFleetTaskCmd(out io.Writer, target, taskID string, opts updateFleetTaskOpts, otherModes bool) error {
	if otherModes {
		return fmt.Errorf("--fleet-task cannot be combined with --check, --force, --auto or the auto-update flags")
	}
	res := updateFleetTaskRun(target, taskID, opts)
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s\n", raw)
	if res.Status != "applied" {
		osExit(1)
	}
	return nil
}
