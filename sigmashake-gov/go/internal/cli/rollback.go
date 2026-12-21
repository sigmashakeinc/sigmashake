package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/spf13/cobra"
)

type updateRollbackState struct {
	PreviousVersion string    `json:"previous_version"`
	InstallMethod   string    `json:"install_method"`
	RetainedBinary  string    `json:"retained_binary,omitempty"`
	RecordedAt      time.Time `json:"recorded_at"`
}

func rollbackStatePath() string { return config.Path("rollback.json") }

var rollbackDetectInstallMethod = updateDetectInstallMethod

var rollbackPlaceFile = updatePlaceFileAtomically

func updateWriteRollbackState(s updateRollbackState) error {
	path := rollbackStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, string(b)+"\n")
}

func updateReadRollbackState() (updateRollbackState, error) {
	raw, err := os.ReadFile(rollbackStatePath())
	if err != nil {
		return updateRollbackState{}, err
	}
	var s updateRollbackState
	if jErr := json.Unmarshal(raw, &s); jErr != nil {
		return updateRollbackState{}, jErr
	}
	if s.PreviousVersion == "" {
		return updateRollbackState{}, fmt.Errorf("rollback state missing previous_version")
	}
	return s, nil
}

func updateRetainPreviousBinary(installDir, ssgName string) (string, error) {
	src := filepath.Join(installDir, ssgName)
	if _, err := os.Stat(src); err != nil {
		return "", err
	}
	dest := src + ".prev"
	staged := fmt.Sprintf("%s.staging-%d", dest, os.Getpid())
	if err := updateCopyFile(src, staged); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	if err := os.Rename(staged, dest); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return dest, nil
}

func newRollbackCmd() *cobra.Command {
	var (
		checkOnly bool
		jsonOut   bool
		toVersion string
	)
	cmd := &cobra.Command{
		Use:   "rollback [version]",
		Short: "Roll back ssg to a previous version (last update, or any published semver)",
		Long: "Restore an earlier ssg version.\n\n" +
			"  ssg rollback              — restore the version from the last update\n" +
			"                             (standalone: fully offline from a retained copy)\n" +
			"  ssg rollback 1.1.5        — install that published version from the CDN\n" +
			"  ssg rollback --to 1.1.5   — same as the positional form\n\n" +
			"After any successful rollback, background auto-update is held so it cannot\n" +
			"immediately re-upgrade you. Resume with an explicit `ssg update`.\n" +
			"npm/pnpm/yarn installs go through the package manager. Use --check to\n" +
			"preview without acting.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				if toVersion != "" && toVersion != args[0] {
					return fmt.Errorf("conflicting versions: argument %q vs --to %q", args[0], toVersion)
				}
				toVersion = args[0]
			}
			return rollbackRun(checkOnly, jsonOut, toVersion)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&checkOnly, "check", false, "show what would be restored, do not act")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	f.StringVar(&toVersion, "to", "", "install this published semver (any version, any time)")
	return cmd
}

var errRollbackAborted = errors.New("rollback aborted")

func rollbackFail(jsonOut bool, msg string) error {
	if jsonOut {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": msg})
		fmt.Println(string(b))
	} else {
		fmt.Fprintf(os.Stderr, "[ssg] %s\n", msg)
	}
	osExit(1)
	return nil
}

func rollbackHoldAutoUpdate(version string, jsonOut bool) {
	path := config.AutoUpdateHoldPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not record auto-update hold: %s\n", err.Error())
		return
	}
	if err := atomicWriteMode(path, version+"\n", 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not record auto-update hold: %s\n", err.Error())
		return
	}
	if jsonOut {
		return
	}
	fmt.Println("Auto-update will not reinstall a newer version until you run `ssg update`.")
}

func updateClearAutoHold() {
	if err := os.Remove(config.AutoUpdateHoldPath()); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not clear auto-update hold: %s\n", err.Error())
	}
}

func rollbackToVersion(toVersion string, checkOnly, jsonOut bool) error {
	if !updateSemverRe().MatchString(toVersion) {
		return rollbackFail(jsonOut, fmt.Sprintf("refusing non-semver version: %s", updateClip(toVersion, 64)))
	}
	installMethod := rollbackDetectInstallMethod(updateExecPath())
	if checkOnly {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{
				"ok":              true,
				"current_version": Version,
				"restore_version": toVersion,
				"install_method":  installMethod,
				"source":          "cdn",
			})
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("Would restore ssg %s (you have %s) from the CDN, via %s.\n",
			toVersion, Version, installMethod)
		return nil
	}
	switch installMethod {
	case "standalone":
		if err := updateStandalone(toVersion, true); err != nil {
			if errors.Is(err, errUpdateAborted) {
				return err
			}
			return rollbackFail(jsonOut, fmt.Sprintf("failed to roll back to %s: %s", toVersion, err.Error()))
		}
		rollbackHoldAutoUpdate(toVersion, jsonOut)
		if jsonOut {
			b, _ := json.Marshal(map[string]any{
				"ok":               true,
				"restored_version": toVersion,
				"install_method":   "standalone",
				"auto_update_held": true,
			})
			fmt.Println(string(b))
		}
		return nil
	case "npm", "pnpm", "yarn":
		return rollbackPackageManager(installMethod, updateRollbackState{PreviousVersion: toVersion}, jsonOut)
	default:
		return rollbackFail(jsonOut, updateRollbackUnsupportedError(toVersion, installMethod).Error())
	}
}

func rollbackRun(checkOnly, jsonOut bool, toVersion string) error {
	if toVersion != "" {
		return rollbackToVersion(toVersion, checkOnly, jsonOut)
	}

	state, err := updateReadRollbackState()
	if err != nil {
		return rollbackFail(jsonOut, "no previous version is retained; nothing to roll back to.\n"+
			"      A rollback point is created automatically the next time `ssg update` runs.\n"+
			"      Or pick any published version: ssg rollback --to <semver>")
	}

	installMethod := rollbackDetectInstallMethod(updateExecPath())

	if checkOnly {
		if jsonOut {
			b, _ := json.Marshal(map[string]any{
				"ok":                      true,
				"current_version":         Version,
				"restore_version":         state.PreviousVersion,
				"install_method":          installMethod,
				"recorded_install_method": state.InstallMethod,
				"recorded_at":             state.RecordedAt,
			})
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("Would restore ssg %s (you have %s), via %s.\nRollback point recorded %s.\n",
			state.PreviousVersion, Version, installMethod, state.RecordedAt.Format(time.RFC3339))
		return nil
	}

	switch installMethod {
	case "standalone":
		return rollbackStandalone(state, jsonOut)
	case "npm", "pnpm", "yarn":
		return rollbackPackageManager(installMethod, state, jsonOut)
	default:
		return rollbackFail(jsonOut, updateRollbackUnsupportedError(state.PreviousVersion, installMethod).Error())
	}
}

func rollbackStandalone(state updateRollbackState, jsonOut bool) error {
	if err := rollbackCheckRetained(state, jsonOut); err != nil {
		return err
	}

	execPath := updateExecPath()
	ssgName := filepath.Base(execPath)
	installDir := updateInstallDirOverride
	if installDir == "" {
		installDir = filepath.Dir(execPath)
	}
	dest := filepath.Join(installDir, ssgName)

	if !jsonOut {
		fmt.Printf("Rolling back ssg %s → %s (standalone install at %s)...\n", Version, state.PreviousVersion, installDir)
	}

	if pErr := rollbackPlaceFile(state.RetainedBinary, dest); pErr != nil {
		return rollbackFail(jsonOut, fmt.Sprintf("rollback failed: %s\nYour existing install is untouched.", pErr.Error()))
	}

	installed := updateStandaloneVersionProbe(dest)
	if installed != "" && installed != state.PreviousVersion {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: restored binary reports %s, expected %s.\n", installed, state.PreviousVersion)
	}

	rollbackHoldAutoUpdate(state.PreviousVersion, jsonOut)
	if jsonOut {
		b, _ := json.Marshal(map[string]any{
			"ok":               true,
			"restored_version": state.PreviousVersion,
			"install_method":   "standalone",
			"auto_update_held": true,
		})
		fmt.Println(string(b))
	} else {
		fmt.Printf("\nssg rolled back to %s.\n", state.PreviousVersion)
	}
	return updateRestartServeIfRunning(dest, state.PreviousVersion)
}

func rollbackCheckRetained(state updateRollbackState, jsonOut bool) error {
	if state.RetainedBinary == "" {
		_ = rollbackFail(jsonOut, "no previous binary was retained for this install; nothing to roll back to.\n"+
			"      A rollback point is created automatically the next time `ssg update` runs.")
		return errRollbackAborted
	}
	fi, statErr := os.Stat(state.RetainedBinary)
	if statErr != nil {
		_ = rollbackFail(jsonOut, fmt.Sprintf("retained previous binary is missing at %s; nothing to roll back to.", state.RetainedBinary))
		return errRollbackAborted
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		_ = rollbackFail(jsonOut, fmt.Sprintf("retained previous binary at %s is not executable; refusing to roll back.", state.RetainedBinary))
		return errRollbackAborted
	}
	return nil
}

func rollbackPackageManager(installMethod string, state updateRollbackState, jsonOut bool) error {
	if !jsonOut {
		fmt.Printf("Rolling back ssg %s → %s via %s...\n", Version, state.PreviousVersion, installMethod)
	}
	outcome := updatePerformFn(state.PreviousVersion, true)
	switch outcome.Status {
	case "updated", "noop":
		restored := outcome.InstalledVersion
		if restored == "" {
			restored = state.PreviousVersion
		}
		rollbackHoldAutoUpdate(restored, jsonOut)
		if jsonOut {
			b, _ := json.Marshal(map[string]any{
				"ok":               true,
				"restored_version": restored,
				"install_method":   installMethod,
				"auto_update_held": true,
			})
			fmt.Println(string(b))
		} else {
			fmt.Printf("\nssg rolled back to %s.\n", updateOrUnknownParen(restored))
		}
		restartPath := outcome.NewBinaryPath
		if restartPath == "" {
			restartPath = updateExecPath()
		}
		return updateRestartServeIfRunning(restartPath, restored)
	case "unsupported":
		return rollbackFail(jsonOut, updateRollbackUnsupportedError(outcome.TargetVersion, outcome.InstallMethod).Error())
	default:
		msg := outcome.Error
		if msg == "" {
			msg = fmt.Sprintf("rollback failed (status: %s)", outcome.Status)
		}
		return rollbackFail(jsonOut, fmt.Sprintf("failed to roll back to %s: %s", state.PreviousVersion, msg))
	}
}
