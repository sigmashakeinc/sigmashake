package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/auditkeys"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	uninstallMaxWalkDepth     = 6
	uninstallMaxSettingsFiles = 200
)

var uninstallSkipDirs = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"node_modules": true, ".git": true, ".cache": true, ".npm": true,
		"dist": true, "build": true, ".venv": true, "__pycache__": true,
		".bun": true, ".cargo": true, "vendor": true, ".gradle": true,
		".m2": true, "target": true, ".next": true, ".nuxt": true,
	}
})

var uninstallGetwd = os.Getwd

var uninstallServeServiceCleanup = serveServiceUninstallCleanup

var (
	uninstallStopDaemonStep                    = uninstallStopDaemon
	uninstallDisableSystemdUnitStep            = uninstallDisableSystemdUnit
	uninstallDisableMacosAutostartStep         = uninstallDisableMacosAutostart
	uninstallRemoveWindowsDesktopAutostartStep = uninstallRemoveWindowsDesktopAutostart
	uninstallRemoveWindowsShortcutsStep        = uninstallRemoveWindowsShortcuts
	uninstallRemoveTmpFilesStep                = uninstallRemoveTmpAndSocketDirs
	uninstallRemoveSocketDirsStep              = config.RemoveAllFallbackSocketDirs
	uninstallRemoveMacosPathRegistrationStep   = uninstallRemoveMacosPathRegistration
	uninstallDetectCommandStep                 = uninstallDetectCommand
)

func init() {
	server.Ppb13UninstallLoginItemPlanned = func() bool {
		return uninstallDesktopLoginItemPlanned(uninstallDesktopGOOS)
	}
}

func uninstallDesktopLoginItemPlanned(goos string) bool {
	return goos == "darwin"
}

const uninstallLoginItemPlanNote = "run the installed SigmaShake Desktop app with " + uninstallDesktopUnregisterArg +
	" (skipped as root and for a Desktop build without the " + uninstallDesktopUnregisterPlistKey + " key)"

//goperf:ignore GP001 wire key order
type uninstallResult struct {
	DaemonStopped           bool     `json:"daemonStopped"`
	SystemdDisabled         bool     `json:"systemdDisabled"`
	AutostartRemoved        bool     `json:"autostartRemoved"`
	DesktopAutostartRemoved bool     `json:"desktopAutostartRemoved"`
	SettingsFiles           []string `json:"settingsFiles"`
	HooksRemoved            int      `json:"hooksRemoved"`
	PermissionsRemoved      int      `json:"permissionsRemoved"`
	MCPRemoved              bool     `json:"mcpRemoved"`
	OpenCodeRemoved         bool     `json:"opencodeRemoved"`
	ProjectFilesRemoved     int      `json:"projectFilesRemoved"`
	DataRemoved             bool     `json:"dataRemoved"`
	TmpRemoved              int      `json:"tmpRemoved"`
	PathRemoved             bool     `json:"pathRemoved"`
	ShortcutsRemoved        bool     `json:"shortcutsRemoved"`
	ServeServiceRemoved     bool     `json:"serveServiceRemoved"`
	DesktopLoginItemNote    string   `json:"desktopLoginItemNote,omitempty"`
	DesktopLoginItemPlanned bool     `json:"desktopLoginItemPlanned,omitempty"`
	DevkitEntries           []string `json:"devkitEntries,omitempty"`
	DryRun                  bool     `json:"dryRun,omitempty"`
	UninstallCmd            string   `json:"uninstallCmd"`
}

func newUninstallCmd() *cobra.Command {
	var (
		yes           bool
		keepData      bool
		paths         string
		jsonOut       bool
		dryRun        bool
		packageRemove bool
		port          int
	)
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Factory-reset: stop the daemon, strip hooks, remove ~/.sigmashake",
		Long: "Remove everything ssg init (and downstream usage) wrote: stops the daemon,\n" +
			"disables autostart, strips SSG hooks + permissions from .claude/settings.json files,\n" +
			"removes the ssg-governance MCP entries from Gemini/Codex/OpenCode configs, removes the\n" +
			"Playwright MCP entries that the devkit added to the AI host configs (it saves a backup\n" +
			"next to each file and keeps every entry that you wrote yourself), deletes the\n" +
			"SSG-created project files recorded in .sigmashake/install-manifest.json and ~/.sigmashake/\n" +
			"(unless --keep-data), and clears /tmp/ssg-* scratch files.\n\n" +
			"Use --dry-run to preview exactly what would be removed without changing anything.\n\n" +
			"  ssg uninstall --package-remove   data-preserving mode for package scripts (dist/desktop\n" +
			"                                   installers): strips hooks/autostart, stops the eval\n" +
			"                                   daemon + serve, but leaves ~/.sigmashake and project\n" +
			"                                   files untouched. Tracked by the lifecycle marker\n" +
			"                                   (NORMAL -> QUIESCING -> REMOVED); non-interactive.",
		RunE: func(_ *cobra.Command, _ []string) error {
			if packageRemove {
				return runUninstallPackageRemove(port, jsonOut)
			}
			return runUninstall(yes, keepData, paths, jsonOut, dryRun)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&yes, "yes", false, "Skip the interactive confirmation")
	f.BoolVar(&keepData, "keep-data", false, "Leave ~/.sigmashake/ and SSG-created project files in place")
	f.StringVar(&paths, "paths", "", "Comma-separated extra search dirs for settings discovery")
	f.BoolVar(&jsonOut, "json", false, "Machine-readable UninstallResult JSON")
	f.BoolVar(&dryRun, "dry-run", false, "Preview exactly what would be removed; change nothing")
	f.BoolVar(&packageRemove, "package-remove", false, "Data-preserving mode for package scripts (dist/desktop installers)")
	f.IntVar(&port, "port", 0, "serve's HTTP port, for --package-remove's serve-stop-attempt (default 5599; never inferred from PID metadata)")
	return cmd
}

func runUninstall(yes, keepData bool, pathsFlag string, jsonMode, dryRun bool) error {
	sigmashakeDir := config.Dir()
	home := config.Home()

	cwd, cwdErr := uninstallGetwd()
	if cwdErr != nil {
		return fmt.Errorf("uninstall: determine current project directory: %w", cwdErr)
	}
	if cwd == "" {
		return fmt.Errorf("uninstall: determine current project directory: empty path")
	}
	run := &uninstallRun{
		sigmashakeDir: sigmashakeDir,
		home:          home,
		cwd:           cwd,
		jsonMode:      jsonMode,
		keepData:      keepData,
	}
	run.discover(pathsFlag)

	if dryRun && jsonMode {
		return run.printDryRunJSON()
	}

	if !jsonMode && !run.printPlanAndConfirm(yes, dryRun) {
		return nil
	}

	run.result = uninstallResult{
		SettingsFiles: run.settingsFiles,
		UninstallCmd:  run.uninstallCmd,
	}

	if err := run.removeCodex(); err != nil {
		return err
	}
	run.disableAutostartAndServe()
	run.stopDaemonAndUnits()
	run.removeDesktopArtifacts()
	run.stripSettings()
	run.removeMcpAndWiring()

	run.result.DevkitEntries = uninstallDevkitApply(jsonMode)

	run.removeDataDir()
	run.removeProjectScaffold()

	run.result.TmpRemoved = uninstallRemoveTmpFilesStep()
	run.sayf(run.result.TmpRemoved > 0, "[ssg] Removed %d ssg-* scratch file(s) from %s\n", run.result.TmpRemoved, os.TempDir())

	return run.finish()
}

type uninstallRun struct {
	sigmashakeDir       string
	home                string
	cwd                 string
	jsonMode            bool
	keepData            bool
	settingsFiles       []string
	uninstallCmd        string
	devkitPlanned       []string
	createdProjectFiles []string
	openCodePaths       []string
	result              uninstallResult
	codexNative         codexNativeUninstallResult
}

func (r *uninstallRun) say(msg string) {
	if !r.jsonMode {
		fmt.Fprintln(os.Stderr, msg)
	}
}

func (r *uninstallRun) sayIf(cond bool, msg string) {
	if cond && !r.jsonMode {
		fmt.Fprintln(os.Stderr, msg)
	}
}

func (r *uninstallRun) sayf(cond bool, format string, args ...any) {
	if cond && !r.jsonMode {
		fmt.Fprintf(os.Stderr, format, args...)
	}
}

func (r *uninstallRun) sayStep(attempted, removed bool, removedMsg, absentMsg string) {
	if !attempted {
		return
	}
	if removed {
		r.say(removedMsg)
	} else {
		r.say(absentMsg)
	}
}

func (r *uninstallRun) discover(pathsFlag string) {
	r.createdProjectFiles = uninstallManifestCreatedProjectFiles(r.cwd)
	r.openCodePaths = uninstallOpenCodeCandidates(r.cwd)

	var extraPaths []string
	if pathsFlag != "" {
		for _, p := range strings.Split(pathsFlag, ",") {
			if p = strings.TrimSpace(p); p != "" {
				extraPaths = append(extraPaths, p)
			}
		}
	}

	r.settingsFiles = uninstallDiscoverSettingsFiles(extraPaths)
	r.uninstallCmd = uninstallDetectCommandStep()
	r.devkitPlanned = uninstallDevkitPaths(devkitUnwireHosts(io.Discard, false))
}

func (r *uninstallRun) printDryRunJSON() error {
	plan := uninstallResult{
		SettingsFiles:       r.settingsFiles,
		DevkitEntries:       r.devkitPlanned,
		OpenCodeRemoved:     !r.keepData && len(r.openCodePaths) > 0,
		ProjectFilesRemoved: 0,
		DryRun:              true,
		UninstallCmd:        r.uninstallCmd,
	}
	if uninstallDesktopLoginItemPlanned(uninstallDesktopGOOS) {
		plan.DesktopLoginItemPlanned = true
		plan.DesktopLoginItemNote = uninstallLoginItemPlanNote
	}
	if !r.keepData {
		plan.ProjectFilesRemoved = len(r.createdProjectFiles)
	}
	b, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fmt.Errorf("uninstall: %w", err)
	}
	fmt.Println(string(b))
	return nil
}

func (r *uninstallRun) printPlanAndConfirm(yes, dryRun bool) bool {
	uninstallPrintPlan(uninstallPlanView{
		sigmashakeDir:       r.sigmashakeDir,
		unitPath:            filepath.Join(r.home, ".config", "systemd", "user", "sigmashake-daemon.service"),
		autostartPath:       filepath.Join(r.home, ".config", "autostart", "sigmashake-desktop.desktop"),
		uninstallCmd:        r.uninstallCmd,
		settingsFiles:       r.settingsFiles,
		devkitPlanned:       r.devkitPlanned,
		openCodePaths:       r.openCodePaths,
		createdProjectFiles: r.createdProjectFiles,
		keepData:            r.keepData,
	})

	if dryRun {
		fmt.Fprintln(os.Stderr, "[ssg] (dry-run) Nothing was changed. Re-run without --dry-run to apply.")
		return false
	}

	return uninstallConfirm(yes)
}

func (r *uninstallRun) removeCodex() error {
	codexNative, codexErr := codexUninstallNativeTOML(r.cwd)
	if codexErr != nil {
		return fmt.Errorf("uninstall Codex configuration: %w", codexErr)
	}
	r.codexNative = codexNative
	r.result.HooksRemoved += codexNative.HooksRemoved
	r.result.MCPRemoved = codexNative.MCPRemoved
	return nil
}

func (r *uninstallRun) disableAutostartAndServe() {
	r.say("[ssg] Disabling autostart service...")
	if runtime.GOOS == "darwin" {
		r.result.AutostartRemoved = uninstallDisableMacosAutostartStep()
		r.sayIf(r.result.AutostartRemoved, "[ssg] Disabled SigmaShake launchd autostart")
	}

	ssAttempted, ssRemoved := uninstallServeServiceCleanup()
	r.result.ServeServiceRemoved = ssRemoved
	r.sayStep(ssAttempted, ssRemoved,
		"[ssg] Removed the ssg serve background service",
		"[ssg] The ssg serve background service is already absent")
}

func (r *uninstallRun) stopDaemonAndUnits() {
	r.say("[ssg] Stopping daemon...")
	r.result.DaemonStopped = uninstallStopDaemonStep()

	r.result.SystemdDisabled = uninstallDisableSystemdUnitStep(r.home)
	r.sayIf(r.result.SystemdDisabled, "[ssg] Disabled sigmashake-daemon.service")

	desktopEntryRemoved := uninstallRemoveAutostartEntry(r.home)
	r.result.AutostartRemoved = r.result.AutostartRemoved || desktopEntryRemoved
	r.sayIf(desktopEntryRemoved, "[ssg] Removed autostart entry")
}

func (r *uninstallRun) removeDesktopArtifacts() {
	winAttempted, winRemoved := uninstallRemoveWindowsDesktopAutostartStep()
	r.result.DesktopAutostartRemoved = winRemoved
	r.sayStep(winAttempted, winRemoved,
		"[ssg] Removed SigmaShake Desktop login autostart (HKCU Run)",
		"[ssg] SigmaShake Desktop login autostart already absent")

	macAttempted, macRemoved := uninstallRemoveMacosDesktopLoginItemStep(r.home)
	r.result.DesktopAutostartRemoved = r.result.DesktopAutostartRemoved || macRemoved
	r.sayStep(macAttempted, macRemoved,
		"[ssg] Removed SigmaShake Desktop login item",
		"[ssg] SigmaShake Desktop login item is absent or was not removed")

	r.result.ShortcutsRemoved = uninstallRemoveWindowsShortcutsStep(r.home)
	r.sayIf(r.result.ShortcutsRemoved, "[ssg] Removed SigmaShake Desktop shortcut(s)")

	r.result.PathRemoved = uninstallRemoveMacosPathRegistrationStep(r.home)
	r.sayIf(r.result.PathRemoved, "[ssg] Removed SigmaShake PATH entry and ~/.sigmashake/bin/ssg symlink")
}

func (r *uninstallRun) stripSettings() {
	r.say("[ssg] Stripping hooks and permissions...")
	for _, f := range r.settingsFiles {
		hooks := uninstallRemoveSsgHooksFromSettings(f)
		perms := uninstallUnmergeClaudeCodePermissions(f)
		r.result.HooksRemoved += hooks
		r.result.PermissionsRemoved += perms
		r.sayf(hooks > 0 || perms > 0, "  ✓ %s — %d hook(s), %d permission(s) removed\n", f, hooks, perms)
	}
}

func (r *uninstallRun) removeMcpAndWiring() {
	geminiRemoved := uninstallRemoveGeminiMcpEntry(r.home)
	r.result.MCPRemoved = geminiRemoved || r.result.MCPRemoved

	r.removeOpenCodeWiring()
	r.sayIf(geminiRemoved, "[ssg] Removed ssg-governance from ~/.gemini/settings.json")
	r.sayIf(r.codexNative.GlobalRemoved, "[ssg] Removed exact SSG-owned entries from the Codex user config.toml")
	r.sayIf(r.codexNative.ProjectRemoved, "[ssg] Removed exact SSG-owned entries from this project's .codex/config.toml")

	r.removeAdapterWiring()
}

func (r *uninstallRun) removeOpenCodeWiring() {
	if r.cwd == "" || len(r.openCodePaths) == 0 {
		return
	}
	if ocErr := uninstallOpenCode(r.cwd); ocErr == nil {
		r.result.OpenCodeRemoved = true
	} else {
		r.sayf(true, "[ssg] Warning: OpenCode cleanup: %v\n", ocErr)
	}
}

func (r *uninstallRun) removeAdapterWiring() {
	if r.cwd == "" {
		return
	}
	for _, name := range []string{"gemini", "cursor", "copilot", "antigravity", "replit", "pi", "aider"} {
		if aErr := initUninstallAdapter(name, r.cwd); aErr != nil {
			r.sayf(true, "[ssg] Warning: %s cleanup: %v\n", name, aErr)
		}
	}
}

func (r *uninstallRun) removeDataDir() {
	if r.keepData {
		r.sayf(true, "[ssg] --keep-data: %s retained\n", r.sigmashakeDir)
		return
	}
	if !uninstallExists(r.sigmashakeDir) {
		return
	}
	r.removeAuditKEK()
	if err := os.RemoveAll(r.sigmashakeDir); err != nil {
		r.sayf(true, "[ssg] Warning: could not remove %s: %v\n", r.sigmashakeDir, err)
		return
	}
	r.result.DataRemoved = true
	r.sayf(true, "[ssg] Removed %s\n", r.sigmashakeDir)
}

var uninstallDeleteKEKStep = func(ctx context.Context) error {
	return auditkeys.NewManager().DeleteKEK(ctx)
}

func (r *uninstallRun) removeAuditKEK() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := uninstallDeleteKEKStep(ctx)
	if err == nil {
		return
	}
	account := "(the account id in keys/audit-keyring.json)"
	if pub, rErr := auditcrypt.ReadPublic(auditkeys.KeyfilePath()); rErr == nil {
		account = pub.Account
	}
	r.say(fmt.Sprintf("[ssg] Warning: could not remove the audit key-encryption key from the key store (%v). Remove the item by hand: service %q, account %q", err, auditkeys.Service, account))
}

func (r *uninstallRun) removeProjectScaffold() {
	if r.keepData || r.cwd == "" || len(r.createdProjectFiles) == 0 {
		return
	}
	removed := 0
	for _, p := range r.createdProjectFiles {
		if os.Remove(p) == nil {
			removed++
			r.sayf(true, "[ssg] Removed %s\n", p)
		}
	}
	r.result.ProjectFilesRemoved = removed
	uninstallPruneScaffold(r.cwd)
	r.sayf(removed > 0, "[ssg] Removed %d SSG-created project file(s)\n", removed)
}

func uninstallPruneScaffold(cwd string) {
	for _, sub := range []string{".sigmashake/rules", ".sigmashake/presets", ".sigmashake"} {
		_ = os.Remove(filepath.Join(cwd, sub, ".gitkeep"))
	}
	_ = os.Remove(filepath.Join(cwd, manifestRelPath))
	for _, sub := range []string{".sigmashake/rules", ".sigmashake/presets", ".sigmashake"} {
		_ = os.Remove(filepath.Join(cwd, sub))
	}
}

func (r *uninstallRun) finish() error {
	if r.jsonMode {
		b, err := json.MarshalIndent(r.result, "", "  ")
		if err != nil {
			return fmt.Errorf("uninstall: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}
	r.printSummary()
	return nil
}

func (r *uninstallRun) printSummary() {
	result := r.result
	fmt.Fprintln(os.Stderr, "\n[ssg] ✓ Uninstall complete.")
	fmt.Fprintf(os.Stderr, "  %d hook(s) removed across %d file(s)\n", result.HooksRemoved, len(r.settingsFiles))
	if result.DaemonStopped {
		fmt.Fprintln(os.Stderr, "  Daemon stopped")
	}
	if result.SystemdDisabled {
		fmt.Fprintln(os.Stderr, "  sigmashake-daemon.service disabled and removed")
	}
	if result.AutostartRemoved {
		fmt.Fprintln(os.Stderr, "  Autostart entry removed")
	}
	if result.DesktopAutostartRemoved {
		fmt.Fprintln(os.Stderr, "  SigmaShake Desktop login autostart removed (HKCU Run)")
	}
	if result.ShortcutsRemoved {
		fmt.Fprintln(os.Stderr, "  SigmaShake Desktop shortcut(s) removed (Desktop / Start Menu)")
	}
	if result.OpenCodeRemoved {
		fmt.Fprintln(os.Stderr, "  OpenCode wiring removed (opencode.json, plugin, AGENTS.md block)")
	}
	if result.ProjectFilesRemoved > 0 {
		fmt.Fprintf(os.Stderr, "  %d SSG-created project file(s) removed (from %s)\n", result.ProjectFilesRemoved, manifestRelPath)
	}
	if result.DataRemoved {
		fmt.Fprintf(os.Stderr, "  %s removed\n", r.sigmashakeDir)
	}
	fmt.Fprintf(os.Stderr, "\nTo remove the ssg binary, run:\n  %s\n", r.uninstallCmd)
}

func uninstallDiscoverSettingsFiles(extraPaths []string) []string {
	w := &uninstallSettingsWalker{seen: map[string]bool{}}

	w.addIfExists(filepath.Join(config.Home(), ".claude", "settings.json"))
	if cwd, err := os.Getwd(); err == nil {
		w.addIfExists(filepath.Join(cwd, ".claude", "settings.json"))
	}

	roots := extraPaths
	if len(roots) == 0 {
		roots = []string{config.Home()}
	}

	for _, root := range roots {
		w.walk(root, 0)
		if len(w.results) >= uninstallMaxSettingsFiles {
			break
		}
	}
	return w.results
}

type uninstallSettingsWalker struct {
	seen    map[string]bool
	results []string
}

func (w *uninstallSettingsWalker) addIfExists(p string) {
	if !w.seen[p] && uninstallExists(p) {
		w.seen[p] = true
		w.results = append(w.results, p)
	}
}

func (w *uninstallSettingsWalker) walk(dir string, depth int) {
	if depth > uninstallMaxWalkDepth || len(w.results) >= uninstallMaxSettingsFiles {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if len(w.results) >= uninstallMaxSettingsFiles {
			return
		}
		name := e.Name()
		if uninstallSkipDirs()[name] {
			continue
		}
		full := filepath.Join(dir, name)
		if name == ".claude" {
			w.addIfExists(filepath.Join(full, "settings.json"))
			continue
		}
		if uninstallStatIsDir(full) {
			w.walk(full, depth+1)
		}
	}
}

func uninstallStatIsDir(full string) bool {
	fi, statErr := os.Stat(full)
	return statErr == nil && fi.IsDir()
}

func uninstallRemoveSsgHooksFromSettings(settingsPath string) int {
	settings := uninstallReadSettingsMap(settingsPath)
	if settings == nil {
		return 0
	}
	hooks, ok := settings["hooks"].(map[string]any)
	if !ok || hooks == nil {
		return 0
	}

	removed := 0
	for _, ev := range initClaudeHookEventsWithFailure() {
		entriesAny, ok := hooks[ev.EventKey].([]any)
		if !ok {
			continue
		}
		kept, n := uninstallPruneEventEntries(entriesAny, ev)
		removed += n
		if len(kept) == 0 {
			delete(hooks, ev.EventKey)
		} else {
			hooks[ev.EventKey] = kept
		}
	}

	if len(hooks) == 0 {
		delete(settings, "hooks")
	}

	if removed > 0 && !uninstallWriteSettingsMap(settingsPath, settings) {
		return 0
	}
	return removed
}

func uninstallReadSettingsMap(settingsPath string) map[string]any {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil
	}
	var settings map[string]any
	if jErr := json.Unmarshal(data, &settings); jErr != nil || settings == nil {
		return nil
	}
	return settings
}

func uninstallWriteSettingsMap(settingsPath string, settings map[string]any) bool {
	b, mErr := json.MarshalIndent(settings, "", "  ")
	if mErr != nil {
		return false
	}
	return atomicWrite(settingsPath, string(b)+"\n") == nil
}

func uninstallPruneEventEntries(entriesAny []any, ev initClaudeHookEvent) ([]any, int) {
	removed := 0
	kept := make([]any, 0, len(entriesAny))
	for _, e := range entriesAny {
		entry, keep, n := uninstallPruneEntry(e, ev)
		removed += n
		if keep {
			kept = append(kept, entry)
		}
	}
	return kept, removed
}

func uninstallPruneEntry(e any, ev initClaudeHookEvent) (kept any, keep bool, removed int) {
	entry, ok := e.(map[string]any)
	if !ok {
		return e, true, 0
	}
	inner, ok := entry["hooks"].([]any)
	if !ok {
		return e, true, 0
	}
	newInner, removed := uninstallPruneInnerHooks(inner, ev)
	if len(newInner) == 0 {
		return nil, false, removed
	}
	entry["hooks"] = newInner
	return entry, true, removed
}

func uninstallPruneInnerHooks(inner []any, ev initClaudeHookEvent) ([]any, int) {
	removed := 0
	newInner := make([]any, 0, len(inner))
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if ok {
			if cmd, _ := hm["command"].(string); initIsSsgHookCommandFor(cmd, ev.Event) {
				removed++
				continue
			}
		}
		newInner = append(newInner, h)
	}
	return newInner, removed
}

func uninstallUnmergeClaudeCodePermissions(settingsPath string) int {
	settings := uninstallReadSettingsMap(settingsPath)
	if settings == nil {
		return 0
	}
	perms, ok := settings["permissions"].(map[string]any)
	if !ok || perms == nil {
		return 0
	}

	removed := uninstallFilterPermList(perms, "allow", uninstallStringSet(initClaudeCodePermissions.Allow))
	removed += uninstallFilterPermList(perms, "deny", uninstallStringSet(initClaudeCodePermissions.Deny))

	if dm, _ := perms["defaultMode"].(string); dm == initClaudeCodePermissions.DefaultMode {
		delete(perms, "defaultMode")
		removed++
	}

	if _, hasAllow := perms["allow"]; !hasAllow {
		if _, hasDeny := perms["deny"]; !hasDeny && len(perms) == 0 {
			delete(settings, "permissions")
		}
	}

	if removed > 0 && !uninstallWriteSettingsMap(settingsPath, settings) {
		return 0
	}
	return removed
}

func uninstallStringSet(list []string) map[string]bool {
	set := map[string]bool{}
	for _, v := range list {
		set[v] = true
	}
	return set
}

func uninstallFilterPermList(perms map[string]any, key string, ssg map[string]bool) int {
	listAny, ok := perms[key].([]any)
	if !ok {
		return 0
	}
	before := len(listAny)
	filtered := make([]any, 0, before)
	for _, e := range listAny {
		if s, ok := e.(string); ok && ssg[s] {
			continue
		}
		filtered = append(filtered, e)
	}
	if len(filtered) == 0 {
		delete(perms, key)
	} else {
		perms[key] = filtered
	}
	return before - len(filtered)
}

func uninstallRemoveGeminiMcpEntry(home string) bool {
	settingsPath := filepath.Join(home, ".gemini", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return false
	}
	var settings map[string]any
	if jErr := json.Unmarshal(data, &settings); jErr != nil || settings == nil {
		return false
	}
	mcpServers, ok := settings["mcpServers"].(map[string]any)
	if !ok || mcpServers == nil {
		return false
	}
	if _, has := mcpServers["ssg-governance"]; !has {
		return false
	}
	delete(mcpServers, "ssg-governance")
	if len(mcpServers) == 0 {
		delete(settings, "mcpServers")
	}
	b, mErr := json.MarshalIndent(settings, "", "  ")
	if mErr != nil {
		return false
	}
	if wErr := atomicWrite(settingsPath, string(b)+"\n"); wErr != nil {
		return false
	}
	return true
}

func uninstallRemoveCodexMcpEntry(home string) bool {
	configPath := filepath.Join(home, ".codex", "config.toml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		return false
	}
	kept, removed := uninstallCodexMcpKeptLines(string(data))
	if !removed {
		return false
	}

	updated := strings.Join(kept, "\n")
	for strings.Contains(updated, "\n\n\n") {
		updated = strings.ReplaceAll(updated, "\n\n\n", "\n\n")
	}
	updated = strings.TrimSpace(updated)
	out := ""
	if len(updated) > 0 {
		out = updated + "\n"
	}
	if wErr := atomicWrite(configPath, out); wErr != nil {
		return false
	}
	return true
}

func uninstallCodexMcpKeptLines(content string) ([]string, bool) {
	target := "mcp_servers.ssg-governance"

	removed := false
	var kept []string
	skip := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			skip = section == target || strings.HasPrefix(section, target+".")
			if skip {
				removed = true
				continue
			}
		}
		if !skip {
			kept = append(kept, line)
		}
	}
	return kept, removed
}

func uninstallDisableSystemdUnit(home string) bool {
	unitPath := filepath.Join(home, ".config", "systemd", "user", "sigmashake-daemon.service")
	if !uninstallExists(unitPath) {
		return false
	}
	_ = exec.Command("systemctl", "--user", "disable", "--now", "sigmashake-daemon.service").Run()
	if err := os.Remove(unitPath); err != nil {
		return false
	}
	_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	return true
}

func uninstallDisableMacosAutostart() bool {
	plistPath := autostartMacosPlistPath()
	if !autostartFileExists(plistPath) {
		return false
	}
	autostartMacosDisable()
	return true
}

func uninstallRemoveAutostartEntry(home string) bool {
	autostartPath := filepath.Join(home, ".config", "autostart", "sigmashake-desktop.desktop")
	if !uninstallExists(autostartPath) {
		return false
	}
	return os.Remove(autostartPath) == nil
}

func uninstallRemoveWindowsDesktopAutostart() (attempted, removed bool) {
	if runtime.GOOS != "windows" {
		return false, false
	}
	valueName := os.Getenv("SSG_DESKTOP_RUN_VALUE")
	if valueName == "" {
		valueName = "SigmaShakeDesktop"
	}
	const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	cmd := exec.Command("reg", "delete", runKey, "/v", valueName, "/f")
	winhide.Hide(cmd)
	err := cmd.Run()
	return true, err == nil
}

func uninstallRemoveWindowsShortcuts(home string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	startMenuBase := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
	candidates := []string{
		filepath.Join(home, "Desktop", "SigmaShake Desktop.lnk"),
		filepath.Join(startMenuBase, "SigmaShake Desktop.lnk"),
		filepath.Join(startMenuBase, "SigmaShake Desktop", "SigmaShake Desktop.lnk"),
	}
	if oneDrive := os.Getenv("OneDrive"); oneDrive != "" {
		candidates = append(candidates, filepath.Join(oneDrive, "Desktop", "SigmaShake Desktop.lnk"))
	}
	removed := false
	for _, p := range candidates {
		if os.Remove(p) == nil {
			removed = true
		}
	}
	return removed
}

const (
	uninstallMacosPathMarker      = "# Added by SigmaShake Desktop (ssg CLI)"
	uninstallMacosPathLegacyOpen  = "# >>> SigmaShake Desktop (ssg CLI) >>>"
	uninstallMacosPathLegacyClose = "# <<< SigmaShake Desktop (ssg CLI) <<<"
)

func uninstallMacosPathExportLine(binDir string) string {
	return fmt.Sprintf("export PATH=\"%s:$PATH\"", binDir)
}

func uninstallMacosRemovePathBlocks(content, binDir string) (result string, removed bool) {
	if !strings.Contains(content, binDir) {
		return content, false
	}
	target := uninstallMacosPathExportLine(binDir)
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	i := 0
	for i < len(lines) {
		if n := uninstallMacosPathBlockLen(lines, i, target); n > 0 {
			i += n
			removed = true
			continue
		}
		out = append(out, lines[i])
		i++
	}
	if !removed {
		return content, false
	}
	return strings.Join(out, "\n"), true
}

func uninstallMacosPathBlockLen(lines []string, i int, target string) int {
	line := lines[i]
	if line == uninstallMacosPathLegacyOpen && i+2 < len(lines) &&
		lines[i+1] == target && lines[i+2] == uninstallMacosPathLegacyClose {
		return 3
	}
	if line == uninstallMacosPathMarker && i+1 < len(lines) && lines[i+1] == target {
		return 2
	}
	return 0
}

func uninstallRemoveMacosPathRegistration(home string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	removedAny := false

	binDir := config.Path("bin")
	profilePath := filepath.Join(home, ".zprofile")
	if existing, err := os.ReadFile(profilePath); err == nil {
		next, removed := uninstallMacosRemovePathBlocks(string(existing), binDir)
		if removed {
			if writeErr := os.WriteFile(profilePath, []byte(next), 0o644); writeErr == nil {
				removedAny = true
			}
		}
	}

	symlink := filepath.Join(binDir, "ssg")
	if fi, err := os.Lstat(symlink); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if os.Remove(symlink) == nil {
			removedAny = true
		}
	}

	return removedAny
}

func uninstallStopDaemon() bool {
	pidPath := config.DaemonPIDPath()
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	if runtime.GOOS == "windows" {
		_ = proc.Kill()
	} else {
		if sErr := proc.Signal(syscall.SIGTERM); sErr != nil {
			return false
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if probeErr := proc.Signal(syscall.Signal(0)); probeErr != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = proc.Signal(syscall.SIGKILL)
	}

	for _, p := range []string{config.ResolveDaemonSocket(), pidPath} {
		_ = os.Remove(p)
	}
	return true
}

func uninstallRemoveTmpAndSocketDirs() int {
	return uninstallRemoveTmpFiles() + uninstallRemoveSocketDirsStep()
}

func uninstallRemoveTmpFiles() int {
	prefixes := []string{
		"ssg-deny-count-",
		"ssg-serve",
		"ssg-session-start",
		"ssg-payload-",
		"ssg-publish-",
	}
	tmpDir := os.TempDir()
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if !uninstallHasAnyPrefix(name, prefixes) {
			continue
		}
		if uninstallRemoveTmpEntry(e, filepath.Join(tmpDir, name)) {
			removed++
		}
	}
	return removed
}

func uninstallHasAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func uninstallRemoveTmpEntry(e os.DirEntry, full string) bool {
	if e.IsDir() {
		return os.RemoveAll(full) == nil
	}
	return os.Remove(full) == nil
}

const (
	uninstallNpmCmd      = "npm uninstall -g @sigmashake/ssg"
	uninstallBrewCmd     = "brew uninstall sigmashakeinc/tap/ssg"
	uninstallPipxCmd     = "pipx uninstall sigmashake"
	uninstallPnpmCmd     = "pnpm remove -g @sigmashake/ssg"
	uninstallCurlCmd     = "curl -fsSL https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh | sh -s -- --uninstall"
	uninstallDesktopHint = "# This ssg is part of the SigmaShake Desktop app. Uninstall the Desktop app to remove it."
)

type uninstallWhich struct {
	desktop  []string
	path     string
	resolved string
	pnpmHome string
	pipxHome string
	pipxBin  string
	found    bool
	native   bool
}

type uninstallChannel int

const (
	uninstallViaNpm uninstallChannel = iota
	uninstallViaDesktop
	uninstallViaPnpm
	uninstallViaBrew
	uninstallViaPipx
	uninstallViaCurl
)

func uninstallDetectCommand() string {
	w := uninstallWhich{
		desktop:  probeSsgDesktopDirs(runtime.GOOS, "ssg", config.Home()),
		pnpmHome: os.Getenv("PNPM_HOME"),
		pipxHome: uninstallResolveDir(os.Getenv("PIPX_HOME")),
		pipxBin:  os.Getenv("PIPX_BIN_DIR"),
	}
	which := exec.Command("which", "ssg")
	winhide.Hide(which)
	if out, err := which.Output(); err == nil {
		w.found, w.path = true, strings.TrimSpace(string(out))
		w.resolved = w.path
		if r, rerr := filepath.EvalSymlinks(w.path); w.path != "" && rerr == nil {
			w.resolved = r
		}
		w.native = uninstallIsNativeBinary(w.resolved)
	}
	return uninstallPickCommand(w, uninstallNpmHasSsg)
}

func uninstallResolveDir(dir string) string {
	if dir == "" {
		return dir
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return dir
}

var uninstallNativeMagics = [][]byte{
	{0x7f, 'E', 'L', 'F'},
	{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf},
	{0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe},
	{0xca, 0xfe, 0xba, 0xbe},
}

func uninstallIsNativeBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var head [4]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	for _, m := range uninstallNativeMagics {
		if string(m) == string(head[:]) {
			return true
		}
	}
	return false
}

func uninstallNpmHasSsg() bool {
	npmLs := exec.Command("npm", "ls", "-g", "--depth=0", "@sigmashake/ssg")
	winhide.Hide(npmLs)
	return npmLs.Run() == nil
}

func uninstallPickCommand(w uninstallWhich, npmHas func() bool) string {
	if !w.found {
		return uninstallNpmCmd
	}
	switch uninstallClassify(w) {
	case uninstallViaDesktop:
		return uninstallDesktopHint
	case uninstallViaPnpm:
		return uninstallPnpmCmd
	case uninstallViaCurl:
		return uninstallCurlCmd
	case uninstallViaBrew:
		return uninstallUnlessNpm(uninstallBrewCmd, npmHas)
	case uninstallViaPipx:
		return uninstallUnlessNpm(uninstallPipxCmd, npmHas)
	}
	return uninstallNpmCmd
}

func uninstallUnlessNpm(hint string, npmHas func() bool) string {
	if npmHas() {
		return uninstallNpmCmd
	}
	return hint
}

func uninstallClassify(w uninstallWhich) uninstallChannel {
	forms := []string{filepath.ToSlash(w.path), filepath.ToSlash(w.resolved)}
	switch {
	case uninstallIsDesktopBundled(forms, w.desktop):
		return uninstallViaDesktop
	case uninstallIsPnpm(forms, filepath.ToSlash(w.pnpmHome)):
		return uninstallViaPnpm
	case uninstallAnyContains(forms, "/node_modules/"):
		return uninstallViaNpm
	case uninstallAnyContains(forms, "homebrew", "Homebrew", "/Cellar/", "linuxbrew"):
		return uninstallViaBrew
	case uninstallIsPipx(w, forms):
		return uninstallViaPipx
	case w.native && strings.Contains(forms[0], ".local/bin"):
		return uninstallViaCurl
	}
	return uninstallViaNpm
}

func uninstallUnderDir(path, dir string) bool {
	dir = strings.TrimSuffix(filepath.ToSlash(dir), "/")
	return dir != "" && strings.HasPrefix(path, dir+"/")
}

func uninstallIsPipx(w uninstallWhich, forms []string) bool {
	if uninstallAnyContains(forms, "pipx") || uninstallUnderDir(forms[1], w.pipxHome) {
		return true
	}
	return uninstallUnderDir(forms[0], w.pipxBin) && forms[0] != forms[1]
}

func uninstallAnyContains(forms []string, parts ...string) bool {
	for _, f := range forms {
		for _, p := range parts {
			if strings.Contains(f, p) {
				return true
			}
		}
	}
	return false
}

func uninstallIsDesktopBundled(forms, desktop []string) bool {
	if uninstallAnyContains(forms, ".app/Contents/Resources/binaries/") {
		return true
	}
	for _, d := range desktop {
		for _, f := range forms {
			if f == filepath.ToSlash(d) {
				return true
			}
		}
	}
	return false
}

func uninstallIsPnpm(forms []string, pnpmHome string) bool {
	for _, f := range forms {
		if uninstallUnderDir(f, pnpmHome) {
			return true
		}
		for _, el := range strings.Split(f, "/") {
			if el == "pnpm" {
				return true
			}
		}
	}
	return false
}

func uninstallDevkitPaths(rs []devkitHostOutcome) []string {
	var out []string
	for _, o := range rs {
		if o.Status == devkitHostRemoved {
			out = append(out, o.Path)
		}
	}
	return out
}

type uninstallPlanView struct {
	sigmashakeDir, unitPath, autostartPath, uninstallCmd string
	settingsFiles, devkitPlanned                         []string
	openCodePaths, createdProjectFiles                   []string
	keepData                                             bool
}

func uninstallPrintPlan(v uninstallPlanView) {
	uninstallPrintPlanHead(v)
	if len(v.settingsFiles) > 0 {
		fmt.Fprintf(os.Stderr, "  • Strip SSG hooks + permissions from %d settings file(s):\n", len(v.settingsFiles))
		uninstallPrintItems(os.Stderr, v.settingsFiles)
	} else {
		fmt.Fprintln(os.Stderr, "  • No .claude/settings.json files found")
	}
	fmt.Fprintln(os.Stderr, "  • Remove ssg-governance from ~/.gemini/settings.json and ~/.codex/config.toml (if present)")
	uninstallPrintDevkitPlan(os.Stderr, v.devkitPlanned)
	if len(v.openCodePaths) > 0 {
		fmt.Fprintln(os.Stderr, "  • Remove SSG wiring from OpenCode project files:")
		uninstallPrintItems(os.Stderr, v.openCodePaths)
	}
	uninstallPrintPlanTail(v)
}

func uninstallPrintPlanHead(v uninstallPlanView) {
	fmt.Fprintln(os.Stderr, "[ssg] Uninstall plan:")
	fmt.Fprintln(os.Stderr, "  • Stop daemon (if running)")
	if uninstallExists(v.unitPath) {
		fmt.Fprintf(os.Stderr, "  • Disable systemd unit and remove %s\n", v.unitPath)
	}
	if uninstallExists(v.autostartPath) {
		fmt.Fprintf(os.Stderr, "  • Remove autostart entry %s\n", v.autostartPath)
	}
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, "  • Remove SigmaShake Desktop shortcut(s) from Desktop and Start Menu (if present)")
	}
	if runtime.GOOS == "darwin" {
		fmt.Fprintln(os.Stderr, "  • Remove the SigmaShake Desktop login item (if present)")
	}
}

func uninstallPrintPlanTail(v uninstallPlanView) {
	if !v.keepData && len(v.createdProjectFiles) > 0 {
		fmt.Fprintf(os.Stderr, "  • Remove %d SSG-created project file(s) recorded in %s:\n", len(v.createdProjectFiles), manifestRelPath)
		uninstallPrintItems(os.Stderr, v.createdProjectFiles)
	}
	if !v.keepData {
		fmt.Fprintf(os.Stderr, "  • Remove %s (this includes the devkit folder)\n", v.sigmashakeDir)
	}
	fmt.Fprintf(os.Stderr, "  • Remove %s/ssg-* scratch files\n", os.TempDir())
	fmt.Fprintf(os.Stderr, "  • Print package-manager removal: %s\n\n", v.uninstallCmd)
}

func uninstallPrintItems(w io.Writer, items []string) {
	for _, p := range items {
		fmt.Fprintf(w, "      %s\n", p)
	}
}

func uninstallConfirm(yes bool) bool {
	if yes {
		return true
	}
	fi, err := os.Stderr.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		fmt.Fprint(os.Stderr,
			"[ssg] Refusing to prompt for confirmation: stderr is not a TTY.\n"+
				"      Re-run with --yes to skip the prompt, or run interactively.\n")
		return false
	}
	fmt.Fprint(os.Stderr, "Continue? [y/N] ")
	answer := uninstallReadTTYAnswer()
	if answer != "y" && answer != "yes" {
		fmt.Fprintln(os.Stderr, "[ssg] Aborted.")
		return false
	}
	return true
}

func uninstallPrintDevkitPlan(w io.Writer, planned []string) {
	if len(planned) == 0 {
		return
	}
	fmt.Fprintln(w, "  • Remove the devkit entries from AI host config files (a backup is saved next to each file):")
	uninstallPrintItems(w, planned)
}

func uninstallDevkitApply(jsonMode bool) []string {
	out := io.Writer(os.Stderr)
	if jsonMode {
		out = io.Discard
	}
	return uninstallDevkitPaths(devkitUnwireHosts(out, true))
}

func uninstallExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func uninstallManifestCreatedProjectFiles(cwd string) []string {
	manifest := readInstallManifest(cwd)
	manifestFile := filepath.Join(cwd, manifestRelPath)
	var out []string
	for _, p := range manifestCreatedPaths(manifest) {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		abs = filepath.Clean(abs)
		if abs == manifestFile {
			continue
		}
		if !manifestProjectScaffoldDir(cwd, abs) {
			continue
		}
		if !uninstallExists(abs) {
			continue
		}
		out = append(out, abs)
	}
	return out
}

func uninstallOpenCodeCandidates(cwd string) []string {
	var out []string

	for _, cfgPath := range []string{
		opencodeGlobalConfigPath(),
		opencodeGlobalConfigPathLegacy(),
	} {
		if data, err := os.ReadFile(cfgPath); err == nil {
			s := string(data)
			if strings.Contains(s, "ssg-governance") || strings.Contains(s, "ssg:authored-keys") {
				out = append(out, cfgPath)
				break
			}
		}
	}

	for _, globalPluginPath := range []string{
		filepath.Join(opencodeGlobalPluginDir(), opencodeGlobalPluginFileName),
		filepath.Join(opencodeGlobalPluginDirLegacy(), opencodeGlobalPluginFileName),
	} {
		if uninstallExists(globalPluginPath) {
			out = append(out, globalPluginPath)
		}
	}

	agentsPath := filepath.Join(cwd, "AGENTS.md")
	if data, err := os.ReadFile(agentsPath); err == nil {
		if strings.Contains(string(data), opencodeAgentsMDFenceOpen) {
			out = append(out, agentsPath)
		}
	}

	legacyRules := filepath.Join(cwd, ".opencode", "rules.md")
	if uninstallExists(legacyRules) {
		out = append(out, legacyRules)
	}

	return out
}

func uninstallReadTTYAnswer() string {
	if tty, err := os.Open("/dev/tty"); err == nil {
		defer tty.Close()
		sc := bufio.NewScanner(tty)
		if sc.Scan() {
			return strings.ToLower(strings.TrimSpace(sc.Text()))
		}
		return "n"
	}
	sc := bufio.NewScanner(os.Stdin)
	if sc.Scan() {
		return strings.ToLower(strings.TrimSpace(sc.Text()))
	}
	return "n"
}
