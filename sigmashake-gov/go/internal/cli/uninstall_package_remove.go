package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
)

var (
	uninstallDaemonStopStep    = daemonStop
	uninstallServeShutdownStep = requestServeShutdown
)

func runUninstallPackageRemove(port int, jsonMode bool) error {
	cwd, cwdErr := uninstallGetwd()
	if cwdErr != nil {
		return fmt.Errorf("uninstall --package-remove: determine current project directory: %w", cwdErr)
	}
	home := config.Home()

	operationID, err := serveRandomUUID()
	if err != nil {
		return fmt.Errorf("uninstall --package-remove: generate operation id: %w", err)
	}
	owner := lifecycle.CurrentOwnerIdentity()

	result := uninstallResult{UninstallCmd: uninstallDetectCommandStep()}

	if !jsonMode {
		fmt.Fprintln(os.Stderr, "[ssg] uninstall --package-remove: cleanup starting (data preserved)...")
	}

	cleanupErr := lifecycle.RunQuiesceOperation(operationID, owner, lifecycle.DefaultCleanupSteps(),
		func() (caveat string, err error) {
			return uninstallPackageRemoveCleanup(cwd, home, port, operationID, &result)
		})

	if jsonMode {
		b, mErr := json.MarshalIndent(result, "", "  ")
		if mErr != nil {
			return fmt.Errorf("uninstall --package-remove: %w", mErr)
		}
		fmt.Println(string(b))
	} else if cleanupErr == nil {
		fmt.Fprintln(os.Stderr, "[ssg] package-remove cleanup complete (data preserved).")
	}
	return cleanupErr
}

func uninstallPackageRemoveCleanup(cwd, home string, port int, operationID string, result *uninstallResult) (string, error) {
	caveats, err := uninstallPackageStripHooks(cwd, home, result)
	if err != nil {
		return "", err
	}

	uninstallPackageDisableAutostart(home, result)

	caveats = append(caveats, uninstallPackageStopRuntimes(port, operationID, result)...)

	result.TmpRemoved = uninstallRemoveTmpFilesStep()

	return strings.Join(caveats, "; "), nil
}

func uninstallPackageStripHooks(cwd, home string, result *uninstallResult) ([]string, error) {
	codexNative, codexErr := codexUninstallNativeTOML(cwd)
	if codexErr != nil {
		return nil, fmt.Errorf("hook-strip (codex): %w", codexErr)
	}
	result.HooksRemoved += codexNative.HooksRemoved
	result.MCPRemoved = codexNative.MCPRemoved

	settingsFiles := uninstallDiscoverSettingsFiles(nil)
	result.SettingsFiles = settingsFiles
	for _, f := range settingsFiles {
		result.HooksRemoved += uninstallRemoveSsgHooksFromSettings(f)
		result.PermissionsRemoved += uninstallUnmergeClaudeCodePermissions(f)
	}
	if uninstallRemoveGeminiMcpEntry(home) {
		result.MCPRemoved = true
	}
	return uninstallPackageRemoveWiring(cwd, result), nil
}

func uninstallPackageRemoveWiring(cwd string, result *uninstallResult) []string {
	var caveats []string
	if openCodePaths := uninstallOpenCodeCandidates(cwd); len(openCodePaths) > 0 {
		if ocErr := uninstallOpenCode(cwd); ocErr == nil {
			result.OpenCodeRemoved = true
		} else {
			caveats = append(caveats, fmt.Sprintf("opencode cleanup: %v", ocErr))
		}
	}
	for _, name := range []string{"gemini", "cursor", "copilot", "antigravity", "replit", "pi", "aider"} {
		if aErr := initUninstallAdapter(name, cwd); aErr != nil {
			caveats = append(caveats, fmt.Sprintf("%s cleanup: %v", name, aErr))
		}
	}
	return caveats
}

func uninstallPackageDisableAutostart(home string, result *uninstallResult) {
	result.SystemdDisabled = uninstallDisableSystemdUnitStep(home)
	result.AutostartRemoved = uninstallRemoveAutostartEntry(home)
	_, winRemoved := uninstallRemoveWindowsDesktopAutostartStep()
	result.DesktopAutostartRemoved = winRemoved
	result.ShortcutsRemoved = uninstallRemoveWindowsShortcutsStep(home)
	_, ssRemoved := uninstallServeServiceCleanup()
	result.ServeServiceRemoved = ssRemoved
}

func uninstallPackageStopRuntimes(port int, operationID string, result *uninstallResult) []string {
	var caveats []string

	if daemonErr := uninstallDaemonStopStep(); daemonErr != nil {
		caveats = append(caveats, fmt.Sprintf("eval-daemon-stop: %v", daemonErr))
	} else {
		result.DaemonStopped = true
	}

	stopPort := port
	if stopPort == 0 {
		stopPort = serveDefaultPort
	}
	if ok, serveCaveat := uninstallServeShutdownStep(stopPort, operationID); !ok {
		caveats = append(caveats, "serve-stop-attempt: "+serveCaveat)
	}
	return caveats
}
