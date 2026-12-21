package config

import (
	"os"
	"path/filepath"
	"strings"
)

const AttestServerChecksEnv = "SSG_ATTEST_SERVER_CHECKS"

func attestServerChecksOff(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

func AttestServerChecksEnabled() bool {
	if attestServerChecksOff(os.Getenv(AttestServerChecksEnv)) {
		return false
	}
	home := configValueAt(Path("config.toml"), "attest", "server_checks")
	project := configValueAt(filepath.Join(projectRoot(), ".sigmashake", "config.toml"), "attest", "server_checks")
	return !attestServerChecksOff(home) && !attestServerChecksOff(project)
}
