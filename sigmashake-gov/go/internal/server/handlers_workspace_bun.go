package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func workspaceBunExecutable() string {
	if p := strings.TrimSpace(os.Getenv("SSG_BUN_PATH")); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv("BUN")); p != "" {
		return p
	}
	if p, err := exec.LookPath("bun"); err == nil && p != "" {
		return p
	}

	exe := "bun"
	if runtime.GOOS == "windows" {
		exe = "bun.exe"
	}
	if p := workspaceBunInstallPath(exe); p != "" {
		return p
	}
	for _, p := range []string{
		"/usr/local/bin/bun",
		"/opt/homebrew/bin/bun",
	} {
		if workspaceFileExists(p) {
			return p
		}
	}
	return "bun"
}

func workspaceBunInstallPath(exe string) string {
	if base := strings.TrimSpace(os.Getenv("BUN_INSTALL")); base != "" {
		if p := filepath.Join(base, "bin", exe); workspaceFileExists(p) {
			return p
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p := filepath.Join(home, ".bun", "bin", exe); workspaceFileExists(p) {
			return p
		}
	}
	return ""
}

func workspaceFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
