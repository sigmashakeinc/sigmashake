package server

import (
	"context"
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

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const pickFileMaxBytes int64 = 32 * 1024 * 1024

type pickFileResult struct {
	OK      bool   `json:"ok"`
	Path    string `json:"path,omitempty"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (r *Router) registerPickFile() {
	r.mux.HandleFunc("POST /api/json/pick-file", r.handleJSONPickFile)
}

func (r *Router) handleJSONPickFile(w http.ResponseWriter, _ *http.Request) {
	result := pickFilePickNative()
	if !result.OK {
		writeJSON(w, http.StatusOK, result)
		return
	}

	info, err := os.Stat(result.Path)
	if err != nil {
		writeJSON(w, http.StatusOK, pickFileResult{
			OK:     false,
			Reason: "read_failed",
			Error:  err.Error(),
		})
		return
	}
	size := info.Size()
	if size > pickFileMaxBytes {
		writeJSON(w, http.StatusOK, pickFileResult{
			OK:     false,
			Reason: "too_large",
			Error: fmt.Sprintf("File is %d MiB; the limit is %d MiB.",
				size/(1024*1024), pickFileMaxBytes/(1024*1024)),
		})
		return
	}

	data, err := os.ReadFile(result.Path)
	if err != nil {
		writeJSON(w, http.StatusOK, pickFileResult{
			OK:     false,
			Reason: "read_failed",
			Error:  err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, pickFileResult{
		OK:      true,
		Path:    result.Path,
		Name:    filepath.Base(result.Path),
		Content: string(data),
	})
}

var pickFilePickNative = pickFilePickNativeImpl

func pickFilePickNativeImpl() pickFileResult {
	if testing.Testing() {
		return pickFileResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  "native UI suppressed under go test",
		}
	}
	switch runtime.GOOS {
	case "linux":
		return pickFileLinux()
	case "darwin":
		return pickFileDarwin()
	case "windows":
		return pickFileWindows()
	default:
		return pickFileResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  "No native file picker for platform " + miscPlatform() + ".",
		}
	}
}

func pickFileLinux() pickFileResult {
	return pickFileResult{
		OK:     false,
		Reason: "use_in_app_browser",
		Error:  "No native file picker on Linux. Use the in-app file chooser.",
	}
}

func pickFileDarwin() pickFileResult {
	if testing.Testing() {
		return pickFileResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  "native UI suppressed under go test",
		}
	}
	home := os.Getenv("HOME")
	defaultClause := ""
	if home != "" {
		defaultClause = ` default location (POSIX file "` + miscAppleScriptStr(home) + `")`
	}
	script := strings.Join([]string{
		"tell me to activate",
		`set chosenFile to (choose file with prompt "Choose a bundle file"` + defaultClause + `)`,
		"POSIX path of chosenFile",
	}, "\n")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "osascript", "-e", script)
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	out, err := cmd.Output()
	exitCode := miscExitCode(err)

	if exitCode == 0 {
		path := strings.TrimSpace(string(out))
		if path != "" {
			return pickFileResult{OK: true, Path: path}
		}
	}

	errStr := stderrBuf.String()
	if strings.Contains(errStr, "User canceled") || strings.Contains(errStr, "-128") {
		return pickFileResult{
			OK:     false,
			Reason: "user_cancelled",
			Error:  "File picker was cancelled.",
		}
	}
	if err != nil && exitCode < 0 {
		return pickFileResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  err.Error(),
		}
	}
	detail := strings.TrimSpace(errStr)
	if detail == "" {
		detail = "osascript exited " + strconv.Itoa(exitCode)
	}
	return pickFileResult{
		OK:     false,
		Reason: "spawn_failed",
		Error:  detail,
	}
}

func pickFileWindowsScript() string {
	return strings.Join([]string{
		"Add-Type -AssemblyName System.Windows.Forms | Out-Null;",
		"$d = New-Object System.Windows.Forms.OpenFileDialog;",
		`$d.Title = "Choose a bundle file";`,
		`$d.Filter = "JSON bundle (*.json)|*.json|All files (*.*)|*.*";`,
		"$d.InitialDirectory = $env:USERPROFILE;",
		"$owner = New-Object System.Windows.Forms.Form;",
		"$owner.StartPosition = 'Manual';",
		"$owner.Location = New-Object System.Drawing.Point(-2000,-2000);",
		"$owner.Size = New-Object System.Drawing.Size(1,1);",
		"$owner.ShowInTaskbar = $false;",
		"$owner.TopMost = $true;",
		"$owner.Show();",
		"$owner.Activate();",
		"$r = $d.ShowDialog($owner);",
		"if ($r -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.FileName }",
	}, " ")
}

func pickFileWindows() pickFileResult {
	if testing.Testing() {
		return pickFileResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  "native UI suppressed under go test",
		}
	}
	script := pickFileWindowsScript()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx,
		"powershell.exe",
		"-NoProfile", "-NonInteractive", "-Sta",
		"-Command", script,
	)
	winhide.Hide(cmd)
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	out, err := cmd.Output()
	exitCode := miscExitCode(err)

	if exitCode != 0 {
		if err != nil && exitCode < 0 {
			return pickFileResult{
				OK:     false,
				Reason: "no_picker_found",
				Error:  err.Error(),
			}
		}
		errStr := strings.TrimSpace(stderrBuf.String())
		if errStr == "" {
			errStr = "PowerShell exited " + strconv.Itoa(exitCode)
		}
		return pickFileResult{
			OK:     false,
			Reason: "spawn_failed",
			Error:  errStr,
		}
	}

	path := strings.TrimSpace(string(out))
	if path == "" {
		return pickFileResult{
			OK:     false,
			Reason: "user_cancelled",
			Error:  "File picker was cancelled.",
		}
	}
	return pickFileResult{OK: true, Path: path}
}
