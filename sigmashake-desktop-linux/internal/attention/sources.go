package attention

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const peerConfigFileName = "attention-peers.json"

type peerConfig struct {
	Peers []peerEntry `json:"peers"`
}

type peerEntry struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Token       string `json:"token,omitempty"`
	TokenFile   string `json:"tokenFile,omitempty"`
	AllowPublic bool   `json:"allowPublic,omitempty"`
}

func LocalSource(localName string, port int, localToken func() string) Source {
	if localName == "" {
		localName = "this machine"
	}
	base := ""
	if port > 0 {
		base = localBaseURL(port)
	}
	return Source{
		Name:    localName,
		BaseURL: base,
		Token:   localToken,
		Local:   true,
	}
}

func localBaseURL(port int) string {
	return "http://127.0.0.1:" + itoa(port)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func BuildSources(home, homeDir string, localName string, port int, localToken func() string, logFunc func(string)) []Source {
	if logFunc == nil {
		logFunc = func(string) {}
	}
	sources := []Source{LocalSource(localName, port, localToken)}

	cfgPath := filepath.Join(home, peerConfigFileName)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		logFunc("attention: no peer config (" + cfgPath + ") — local-only aggregation")
		return sources
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		logFunc("attention: empty peer config — local-only aggregation")
		return sources
	}

	var cfg peerConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		logFunc("attention: malformed peer config (" + err.Error() + ") — local-only aggregation")
		return sources
	}

	for _, pe := range cfg.Peers {
		src, ok := peerToSource(pe, homeDir)
		if !ok {
			logFunc("attention: skipping peer entry (need name + a bare http(s) origin url, no userinfo, path or query, no link-local address; allowPublic needs https): name=" + pe.Name)
			continue
		}
		sources = append(sources, src)
	}
	return sources
}

func peerToSource(pe peerEntry, homeDir string) (Source, bool) {
	name := strings.TrimSpace(pe.Name)
	baseURL := strings.TrimRight(strings.TrimSpace(pe.URL), "/")
	if name == "" || baseURL == "" {
		return Source{}, false
	}
	if err := validatePeerURL(baseURL); err != nil {
		auditOnce("peer_rejected", "warn", name, map[string]string{"peer": name, "reason": "url is not an allowed peer origin"})
		return Source{}, false
	}
	if pe.AllowPublic && !strings.HasPrefix(baseURL, "https://") {
		auditOnce("peer_rejected", "warn", name, map[string]string{"peer": name, "reason": "allowPublic needs an https url"})
		return Source{}, false
	}

	var tokenFn func() string
	switch {
	case strings.TrimSpace(pe.TokenFile) != "":
		path := expandHome(strings.TrimSpace(pe.TokenFile), homeDir)
		tokenFn = func() string {
			b, err := os.ReadFile(path)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
	case pe.Token != "":
		tok := pe.Token
		tokenFn = func() string { return tok }
	default:
		tokenFn = func() string { return "" }
	}

	return Source{
		Name:    name,
		BaseURL: baseURL,
		Token:   tokenFn,
		Local:   false,

		AllowPublic: pe.AllowPublic,
	}, true
}

var errPeerURL = errors.New("peer url rejected")

func validatePeerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.Join(errPeerURL, err)
	}
	if reason := peerURLShapeError(u); reason != nil {
		return errors.Join(errPeerURL, reason)
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && deniedPeerIP(ip) {
		return errors.Join(errPeerURL, errors.New("address is unspecified, multicast or link-local"))
	}
	return nil
}

func peerURLShapeError(u *url.URL) error {
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return errors.New("scheme must be http or https")
	case u.Hostname() == "":
		return errors.New("host is empty")
	case u.User != nil:
		return errors.New("userinfo is not allowed")
	case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return errors.New("only scheme, host and port are allowed")
	}
	return nil
}

func expandHome(path, homeDir string) string {
	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}

var (
	notifySendRunner = runNotifySend
	notifyLookPath   = exec.LookPath
	notifyCommand    = exec.Command
)

func runNotifySend(title, body string) error {
	bin, err := notifyLookPath("notify-send")
	if err != nil {
		return err
	}
	return notifyCommand(bin, "-a", "SigmaShake", "--", title, body).Run()
}

type NotifySend struct {
	Log func(string)
}

func (n NotifySend) Notify(id, title, body string) {
	if err := notifySendRunner(title, body); err != nil {
		if n.Log != nil {
			n.Log("attention: notify-send unavailable (id=" + id + "): " + err.Error() + " — relying on tray pulse")
		}
		return
	}
	if n.Log != nil {
		n.Log("attention: notified id=" + id + " title=" + title)
	}
}

type MultiNotifier []Notifier

func (m MultiNotifier) Notify(id, title, body string) {
	for _, n := range m {
		if n != nil {
			n.Notify(id, title, body)
		}
	}
}

var osHostnameSeam = os.Hostname

func HostnameOr(fallback string) string {
	h, err := osHostnameSeam()
	if err != nil || strings.TrimSpace(h) == "" {
		return fallback
	}
	return h
}
