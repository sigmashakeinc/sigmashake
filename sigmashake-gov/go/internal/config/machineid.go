package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func MachineFingerprint() string {
	host, _ := os.Hostname()
	return fingerprintFromSignals(readMachineID(), nodePlatform(), nodeArch(), host, fingerprintHome(os.Getenv))
}

func fingerprintHome(getenv func(string) string) string {
	if home := getenv("HOME"); home != "" {
		return home
	}
	return getenv("USERPROFILE")
}

func fingerprintFromSignals(machineID, platform, arch, host, home string) string {
	signals := []string{machineID, platform, arch, host, home}
	sum := sha256.Sum256([]byte(strings.Join(signals, "|")))
	return hex.EncodeToString(sum[:])
}

const FleetFingerprintSaltEnv = "SSG_FLEET_FINGERPRINT_SALT"

const FleetFingerprintSaltFile = "fleet-fingerprint.salt"

const maxFleetSaltFileBytes = 4096

func FleetFingerprintSalted() bool {
	return os.Getenv(FleetFingerprintSaltEnv) != ""
}

func fleetSalt() string {
	if salt := os.Getenv(FleetFingerprintSaltEnv); salt != "" {
		return salt
	}
	f, err := os.Open(Path(FleetFingerprintSaltFile))
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFleetSaltFileBytes))
	if err != nil {
		return ""
	}
	return string(data)
}

func fleetFingerprintWithSalt(salt string) string {
	base := MachineFingerprint()
	if salt == "" {
		return base
	}
	sum := sha256.Sum256([]byte(base + "|" + salt))
	return hex.EncodeToString(sum[:])
}

func FleetEnrollFingerprint() string {
	return fleetFingerprintWithSalt(os.Getenv(FleetFingerprintSaltEnv))
}

func RecordFleetFingerprintSalt() error {
	salt := os.Getenv(FleetFingerprintSaltEnv)
	path := Path(FleetFingerprintSaltFile)
	if salt == "" {
		RemoveFleetFingerprintSalt()
		return nil
	}
	RemoveFleetFingerprintSalt()
	return agentOSAtomicWriteWith(path, []byte(salt), func(tmp string) error {
		if err := saltHardenFn(tmp); err != nil {
			fmt.Fprintln(saltHardenLog, "Warning: "+HardenWarning(path, err))
		}
		return nil
	})
}

var (
	saltHardenFn            = HardenFileACL
	saltHardenLog io.Writer = os.Stderr
)

func RemoveFleetFingerprintSalt() {
	_ = os.Remove(Path(FleetFingerprintSaltFile))
}

func FleetFingerprint() string {
	return fleetFingerprintWithSalt(fleetSalt())
}

func ReadMachineID() string { return readMachineID() }

const windowsCryptographyKey = `HKLM\SOFTWARE\Microsoft\Cryptography`

var ioPlatformUUIDRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`"IOPlatformUUID"\s*=\s*"([^"]+)"`)
})

var machineGuidLineRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?m)^\s*MachineGuid\s+REG_SZ\s+(\S+)\s*$`)
})

func readMachineID() string {
	return readMachineIDWith(runtime.GOOS, os.ReadFile, runCommand, readWindowsMachineGUID)
}

func readMachineIDWith(
	goos string,
	readFile func(string) ([]byte, error),
	runCmd func(name string, args ...string) (string, error),
	regQuery func() (string, error),
) string {
	if id, ok := machineIDFromFiles(readFile); ok {
		return id
	}
	switch goos {
	case "darwin":
		return readMachineIDWithDarwin(runCmd)
	case "windows":
		return readMachineIDWithWindows(runCmd, regQuery)
	}
	return ""
}

func machineIDFromFiles(readFile func(string) ([]byte, error)) (string, bool) {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if data, err := readFile(p); err == nil {
			return strings.TrimSpace(string(data)), true
		}
	}
	return "", false
}

func readMachineIDWithDarwin(runCmd func(name string, args ...string) (string, error)) string {
	if out, err := runCmd("sh", "-c",
		"ioreg -rd1 -c IOPlatformExpertDevice | grep IOPlatformUUID"); err == nil {
		if m := ioPlatformUUIDRe().FindStringSubmatch(out); m != nil {
			return m[1]
		}
	}
	return ""
}

func readMachineIDWithWindows(
	runCmd func(name string, args ...string) (string, error),
	regQuery func() (string, error),
) string {
	if regQuery != nil {
		if v, err := regQuery(); err == nil {
			if id := normalizeWindowsGUID(v); id != "" {
				return id
			}
		}
	}
	if out, err := runCmd("reg", "query", windowsCryptographyKey, "/v", "MachineGuid"); err == nil {
		if id := parseRegQueryMachineGUID(out); id != "" {
			return id
		}
	}
	return ""
}

func normalizeWindowsGUID(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func parseRegQueryMachineGUID(out string) string {
	if m := machineGuidLineRe().FindStringSubmatch(strings.ReplaceAll(out, "\r", "")); m != nil {
		return normalizeWindowsGUID(m[1])
	}
	return ""
}

func runCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// #nosec G204 — callers pass fixed command names and arguments only.
	cmd := exec.CommandContext(ctx, name, args...)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	return string(out), err
}

func nodePlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		return runtime.GOOS
	}
}

func nodeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	default:
		return runtime.GOARCH
	}
}
