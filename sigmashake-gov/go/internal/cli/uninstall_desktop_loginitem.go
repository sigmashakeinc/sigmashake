package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	uninstallDesktopUnregisterArg      = "--unregister-login-item"
	uninstallDesktopUnregisterPlistKey = "SSGUnregisterLoginItemArg"
	uninstallDesktopExitRemoved        = 0
	uninstallDesktopExitAbsent         = 2
	uninstallDesktopTimeout            = 20 * time.Second
)

var (
	uninstallRemoveMacosDesktopLoginItemStep = uninstallRemoveMacosDesktopLoginItem
	uninstallDesktopGOOS                     = runtime.GOOS
	uninstallDesktopAppRoots                 = func(home string) []string {
		return []string{"/Applications", filepath.Join(home, "Applications")}
	}
	uninstallReadPlistKey                   = uninstallPlutilRead
	uninstallRunDesktopUnregister           = uninstallExecDesktopUnregister
	uninstallDesktopEUID                    = os.Geteuid
	uninstallDryRunReport         io.Writer = os.Stderr
)

var errUninstallDesktopDryRun = errors.New("SSG_AUTOSTART_DRY_RUN is set: the Desktop app is not started")

func uninstallRemoveMacosDesktopLoginItem(home string) (attempted, removed bool) {
	if uninstallDesktopGOOS != "darwin" || uninstallDesktopEUID() == 0 {
		return false, false
	}
	dryRun := autostartDryRunEnvSet()
	for _, root := range uninstallDesktopAppRoots(home) {
		exe, ok := uninstallDesktopUnregisterExe(filepath.Join(root, "SigmaShake Desktop.app"))
		if !ok {
			continue
		}
		if dryRun {
			fmt.Fprintf(uninstallDryRunReport, "[ssg] DRY RUN (SSG_AUTOSTART_DRY_RUN=1): would run %s %s\n", exe, uninstallDesktopUnregisterArg)
			continue
		}
		attempted = true
		if code, err := uninstallRunDesktopUnregister(exe, uninstallDesktopUnregisterArg); err == nil && code == uninstallDesktopExitRemoved {
			removed = true
		}
	}
	return attempted, removed
}

func uninstallDesktopUnregisterExe(bundle string) (string, bool) {
	info := filepath.Join(bundle, "Contents", "Info.plist")
	if _, err := os.Stat(info); err != nil {
		return "", false
	}
	if !uninstallDesktopBundleIDOK(info) {
		return "", false
	}
	if arg, aErr := uninstallReadPlistKey(info, uninstallDesktopUnregisterPlistKey); aErr != nil || arg != uninstallDesktopUnregisterArg {
		return "", false
	}
	name, err := uninstallReadPlistKey(info, "CFBundleExecutable")
	if err != nil || !uninstallDesktopSafeExeName(name) {
		return "", false
	}
	exe := filepath.Join(bundle, "Contents", "MacOS", name)
	if fi, sErr := os.Stat(exe); sErr != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return exe, true
}

func uninstallDesktopBundleIDOK(info string) bool {
	id, err := uninstallReadPlistKey(info, "CFBundleIdentifier")
	return err == nil && (id == "com.sigmashake.desktop" || id == "com.sigmashake.desktop.mas")
}

func uninstallDesktopSafeExeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func uninstallPlutilRead(path, key string) (string, error) {
	cmd := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", path)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func uninstallExecDesktopUnregister(exe, arg string) (int, error) {
	if autostartDryRunEnvSet() {
		return -1, errUninstallDesktopDryRun
	}
	if testing.Testing() {
		return -1, errors.New("refuse to start the Desktop app under go test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), uninstallDesktopTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, arg)
	winhide.Hide(cmd)
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && ctx.Err() == nil {
		return exitErr.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}
