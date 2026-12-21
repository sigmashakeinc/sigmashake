package cli

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	systemdUnitName   = "sigmashake-vitals.service"
	systemdDropinName = "10-notify.conf"
)

func systemdUnitText(exe, dataDir string, port int) (string, error) {
	execStart, err := systemdExecQuote(exe)
	if err != nil {
		return "", fmt.Errorf("binary path: %w", err)
	}
	envDir, err := systemdEnvQuote("SIGMASHAKE_VITALS_DIR=" + dataDir)
	if err != nil {
		return "", fmt.Errorf("data directory: %w", err)
	}
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=SigmaShake Vitals - host CPU/mem observability daemon\n")
	b.WriteString("After=network.target\n")
	b.WriteString("# 10 starts in 300 s. A wedged binary must not loop forever.\n")
	b.WriteString("StartLimitIntervalSec=300\n")
	b.WriteString("StartLimitBurst=10\n")
	b.WriteString("StartLimitAction=none\n")
	b.WriteString("\n[Service]\n")
	b.WriteString("# Type=exec marks the unit as started only after exec() works.\n")
	b.WriteString("# The opt-in watchdog drop-in changes this to Type=notify.\n")
	b.WriteString("Type=exec\n")
	b.WriteString("ExecStart=" + execStart + " daemon\n")
	b.WriteString("Environment=" + envDir + "\n")
	if port != 0 {
		b.WriteString("Environment=SIGMASHAKE_VITALS_PORT=" + strconv.Itoa(port) + "\n")
	}
	b.WriteString("Restart=always\n")
	b.WriteString("RestartSec=3\n")
	b.WriteString("TimeoutStopSec=5\n")
	b.WriteString("# A per-daemon cgroup share. It is not a power cap.\n")
	b.WriteString("MemoryMax=128M\n")
	b.WriteString("CPUQuota=75%\n")
	b.WriteString("# Only directives that need no mount namespace. A mount namespace\n")
	b.WriteString("# remounts /proc, and then readlink of /proc/<pid>/cwd returns an empty\n")
	b.WriteString("# string for other processes. Session matching would stop.\n")
	b.WriteString("NoNewPrivileges=true\n")
	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=default.target\n")
	return b.String(), nil
}

func systemdDropinText() string {
	return "# Opt-in OS watchdog. Remove this file to go back to Type=exec.\n" +
		"[Service]\n" +
		"Type=notify\n" +
		"NotifyAccess=main\n" +
		"WatchdogSec=30\n"
}

func systemdWord(s string, doubleDollar bool) (string, error) {
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("a newline or carriage return is not allowed in %q", s)
	}
	s = strings.ReplaceAll(s, "%", "%%")
	if doubleDollar {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s, nil
	}
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return "\"" + s + "\"", nil
}

func systemdExecQuote(s string) (string, error) { return systemdWord(s, true) }

func systemdEnvQuote(s string) (string, error) { return systemdWord(s, false) }
