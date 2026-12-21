package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var wfRunnersURL = "http://127.0.0.1:7929/runners"

const wfSSHAliasPrefix = "sigmashake-"

var wfStaticRunnerHosts = map[string]string{
	"mac": wfSSHAliasPrefix + "mac",
	"win": wfSSHAliasPrefix + "win",
}

type wfRunnerInfo struct {
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	SSHHost   string `json:"ssh_host"`
	Transport string `json:"transport"`
}

type wfRunnersResponse struct {
	Runners []wfRunnerInfo `json:"runners"`
}

func wfResolveRunnerHost(name string) (string, error) {
	if host := wfFetchRunnerHost(name); host != "" {
		return host, nil
	}
	if host, ok := wfStaticRunnerHosts[name]; ok && wfSafeSSHHost(host) {
		return host, nil
	}
	return "", fmt.Errorf("no runner host known for run_on=%q", name)
}

func wfFetchRunnerHost(name string) string {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(wfRunnersURL)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var parsed wfRunnersResponse
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil {
		return ""
	}
	for _, r := range parsed.Runners {
		if r.Name == name && r.SSHHost != "" && wfSafeSSHHost(r.SSHHost) {
			return r.SSHHost
		}
	}
	return ""
}

func wfSafeSSHHost(host string) bool {
	return host != "" && !strings.HasPrefix(host, "-")
}

func wfSSHConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "sigmashake", "config"), nil
}

func wfWindowsQuoteEscape(s string) string {
	var b strings.Builder
	backslashes := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			if backslashes > 0 {
				b.WriteString(strings.Repeat(`\`, backslashes))
				backslashes = 0
			}
			b.WriteByte(s[i])
		}
	}
	if backslashes > 0 {
		b.WriteString(strings.Repeat(`\`, backslashes*2))
	}
	return b.String()
}

func wfBuildRemoteArgv(gate wfGate) (argv []string, display string, err error) {
	host, err := wfResolveRunnerHost(gate.runOn)
	if err != nil {
		return nil, "", err
	}
	cfg, err := wfSSHConfigPath()
	if err != nil {
		return nil, "", err
	}
	base := []string{"ssh", "-F", cfg, "-o", "BatchMode=yes", "-o", "ConnectTimeout=12", host}

	var remote string
	switch gate.runOn {
	case "win":
		remote = `"C:\Program Files\Git\bin\bash.exe" -lc "` + wfWindowsQuoteEscape(gate.mustPass) + `"`
	default:
		remote = gate.mustPass
	}
	argv = append(base, remote)
	display = fmt.Sprintf("[%s] %s", gate.runOn, gate.mustPass)
	return argv, display, nil
}

func wfClassifyRemoteGate(exitCode int, timedOut bool, onFail string) (decision string, aborts, pauses bool) {
	if timedOut || exitCode == 255 {
		if onFail == "ask" {
			return "blocked", false, true
		}
		if onFail == "deny" {
			return "blocked", true, false
		}
		return "blocked", false, false
	}
	return wfClassifyGate(exitCode, false, onFail)
}
