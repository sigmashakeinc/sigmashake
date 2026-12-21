package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
)

func factoryParallel(fns ...func()) {
	var wg sync.WaitGroup
	wg.Add(len(fns))
	for _, fn := range fns {
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			fn()
		}()
	}
	wg.Wait()
}

func factoryHostOSFromGOOS(goos string) string {
	switch goos {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	case "linux":
		return "linux"
	default:
		return ""
	}
}

type factoryHostJSON struct {
	ID       string `json:"id,omitempty"`
	OS       string `json:"os"`
	Hostname string `json:"hostname,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
	LastSeen string `json:"lastSeen,omitempty"`
	Self     bool   `json:"self,omitempty"`
}

type factoryVersionJSON struct {
	Product  string `json:"product"`
	OS       string `json:"os"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	LastSeen string `json:"lastSeen,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

type factoryParityJSON struct {
	OS       string `json:"os"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Attested int    `json:"attested,omitempty"`
	Expected int    `json:"expected,omitempty"`
	Partial  string `json:"partial,omitempty"`
}

var factoryOSOrder = []string{"darwin", "win32", "linux"}

func (r *Router) factoryInventoryProbes() []factoryProbeRow {
	return []factoryProbeRow{
		{"daemon", r.factorySvcDaemon}, {"plugins", r.factorySvcPlugins}, {"hookw", r.factorySvcHookw},
		{"autostart", r.factorySvcAutostart}, {"factory", r.factorySvcFactory}, {"messageboard", r.factorySvcMessageboard},
	}
}

func factoryLinuxUnitState(unitDir, name string) string {
	unit := filepath.Join(unitDir, name)
	fi, err := os.Lstat(unit)
	if err != nil {
		return "absent"
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		if target, rerr := os.Readlink(unit); rerr == nil && target == os.DevNull {
			return "masked"
		}
		if _, serr := os.Stat(unit); serr != nil {
			return "absent"
		}
	}
	links, _ := filepath.Glob(filepath.Join(unitDir, "*.target.wants", name))
	for _, l := range links {
		if _, lerr := os.Stat(l); lerr == nil {
			return "enabled"
		}
	}
	return "disabled"
}

func factoryLinuxAutostartUnits(unitDir string) (enabled, notEnabled string) {
	for _, name := range []string{lifecycle.ServeSystemdUnitName, "ssg.service", "sigmashake.service"} {
		switch factoryLinuxUnitState(unitDir, name) {
		case "enabled":
			return name, ""
		case "disabled":
			if notEnabled == "" {
				notEnabled = "systemd user unit " + name + " present but not enabled"
			}
		case "masked":
			if notEnabled == "" {
				notEnabled = "systemd user unit " + name + " present but masked"
			}
		}
	}
	return "", notEnabled
}

var factoryCheckStatuses = map[string]bool{
	factoryCheckOK: true, factoryCheckDegraded: true, factoryCheckUnavailable: true,
	factoryCheckFail: true, factoryCheckUnknown: true,
}

var factoryHostKeys = map[string]bool{
	"os": true, "hostname": true, "status": true, "detail": true, "lastSeen": true, "self": true,
}

var factoryVersionKeys = map[string]bool{
	"product": true, "os": true, "path": true, "version": true, "lastSeen": true, "status": true, "detail": true,
}

var factoryParityKeys = map[string]bool{
	"os": true, "status": true, "detail": true, "attested": true, "expected": true, "partial": true,
}

var factoryMissionKeys = map[string]bool{"panel": true}

var factoryMissionPanelKeys = map[string]bool{
	"mesh": true, "orch": true, "cicd": true, "rsi": true, "services": true,
	"traffic": true, "vitals": true, "tokens": true, "workspace": true,
	"testFreshness": true, "sessions": true, "governance": true, "store": true,
	"syncnode": true, "buildgateLeases": true, "docker": true, "kanban": true,
	"ssgParity": true, "otelRemoteHost": true, "coordinator": true,
	"tokenomicsEnforcement": true, "messageboard": true,
}

func factoryValidateHost(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].host must be an object", index)}
	}
	if err := factoryCheckUnknownKeys(m, factoryHostKeys, index, "host"); err != nil {
		return err
	}
	if err := factoryCheckOSStatus(m, index, "host"); err != nil {
		return err
	}
	if err := factoryCheckShortStrings(m, []string{"hostname", "detail", "lastSeen"}, index, "host"); err != nil {
		return err
	}
	if v, present := m["self"]; present {
		if _, ok := v.(bool); !ok {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].host.self must be a boolean", index)}
		}
	}
	return nil
}

func factoryCheckOSStatus(m map[string]any, index int, obj string) error {
	osKey, _ := m["os"].(string)
	if osKey != "darwin" && osKey != "win32" && osKey != "linux" {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].%s.os must be one of: darwin, win32, linux", index, obj)}
	}
	status, _ := m["status"].(string)
	if !factoryCheckStatuses[status] {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].%s.status must be one of: ok, degraded, unavailable, fail, unknown", index, obj)}
	}
	return nil
}

func factoryValidateVersion(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].version must be an object", index)}
	}
	if err := factoryCheckUnknownKeys(m, factoryVersionKeys, index, "version"); err != nil {
		return err
	}
	product, _ := m["product"].(string)
	if product != "ssg" && product != "desktop" {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].version.product must be one of: ssg, desktop", index)}
	}
	if err := factoryCheckOSStatus(m, index, "version"); err != nil {
		return err
	}
	return factoryCheckShortStrings(m, []string{"path", "version", "lastSeen", "detail"}, index, "version")
}

func factoryValidateParity(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].parity must be an object", index)}
	}
	if err := factoryCheckUnknownKeys(m, factoryParityKeys, index, "parity"); err != nil {
		return err
	}
	if err := factoryCheckOSStatus(m, index, "parity"); err != nil {
		return err
	}
	if err := factoryCheckShortStrings(m, []string{"detail", "partial"}, index, "parity"); err != nil {
		return err
	}
	for _, key := range []string{"attested", "expected"} {
		if v, present := m[key]; present {
			f, ok := factoryNumber(v)
			if !ok || f < 0 {
				return &factoryValidationError{fmt.Sprintf("nodes[%d].parity.%s must be a non-negative number", index, key)}
			}
		}
	}
	return nil
}

func factoryValidateMission(raw any, index int) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].mission must be an object", index)}
	}
	for k := range m {
		if !factoryMissionKeys[k] {
			return &factoryValidationError{fmt.Sprintf("nodes[%d].unknown mission key: %s", index, k)}
		}
	}
	panel, _ := m["panel"].(string)
	if !factoryMissionPanelKeys[panel] {
		return &factoryValidationError{fmt.Sprintf("nodes[%d].mission.panel must be one of the mission panel keys", index)}
	}
	return nil
}

func (r *Router) factorySelfSSGRow(osKey, now string) factoryVersionJSON {
	ver := strings.TrimSpace(r.version)
	if ver == "" {
		return factoryVersionJSON{Product: "ssg", OS: osKey, Status: factoryCheckDegraded, LastSeen: now, Detail: "this daemon has no version string"}
	}
	return factoryVersionJSON{Product: "ssg", OS: osKey, Version: ver, Status: factoryCheckOK, LastSeen: now, Detail: "this daemon"}
}

const (
	factoryHookwStampName = "last-hookw-eval"
	factoryHookwStampCap  = 4 << 10
	factoryHookwExe       = "ssg-hookw.exe"
	factoryFutureSkew     = time.Minute
)

func factoryPeerFresh(at string, now time.Time) (age time.Duration, ok bool) {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil || t.Sub(now) > factoryFutureSkew {
		return 0, false
	}
	age = now.Sub(t)
	if age > factoryParityFresh {
		return 0, false
	}
	return max(age, 0), true
}

func factoryHookwStampAge(now time.Time) (time.Duration, bool) {
	raw, err := factoryReadCapped(config.Path(factoryHookwStampName), factoryHookwStampCap)
	if err != nil {
		return 0, false
	}
	var st struct {
		OK  *bool  `json:"ok"`
		At  string `json:"at"`
		Exe string `json:"exe"`
	}
	if json.Unmarshal(raw, &st) != nil || st.OK == nil || !*st.OK || !strings.EqualFold(st.Exe, factoryHookwExe) {
		return 0, false
	}
	return factoryPeerFresh(st.At, now)
}

const factoryParityFresh = 7 * 24 * time.Hour

func factoryClampShort(s string) string {
	if len(s) <= factoryMaxShortString {
		return s
	}
	const marker = "…"
	limit := factoryMaxShortString - len(marker)
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + marker
}
