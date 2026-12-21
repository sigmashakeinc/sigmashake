package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const Port = 5601

const tokenBytes = 32

const macTailscaleCLI = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

const winTailscaleCLI = `C:\Program Files\Tailscale\tailscale.exe`

const cmdTimeout = 5 * time.Second

var ErrNoTailnet = errors.New("no tailscale IPv4 address")

var ErrNoQR = errors.New("qrencode not found on PATH")

var (
	lookPath = exec.LookPath
	statPath = os.Stat
	runCmd   = defaultRunCmd
	runQR    = defaultRunQR
)

func defaultRunCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = tailscaleEnv(os.Environ())
	winhide.Hide(cmd)
	return cmd.Output()
}

func tailscaleEnv(base []string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if kv == "TERM=" {
			continue
		}
		out = append(out, kv)
	}
	for _, kv := range out {
		if strings.HasPrefix(kv, "TERM=") {
			return out
		}
	}
	return append(out, "TERM=dumb")
}

func defaultRunQR(bin, link string, out io.Writer) error {
	cmd := exec.Command(bin, "-t", "ansiutf8")
	winhide.Hide(cmd)
	cmd.Stdin = strings.NewReader(link)
	cmd.Stdout = out
	return cmd.Run()
}

func TokenPath() string { return config.Path("remote.token") }

func enabledPath() string { return config.Path("remote.enabled") }

func ReadToken() string {
	raw, err := os.ReadFile(TokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("remote: token entropy: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func writeToken(tok string) error {
	path := TokenPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("remote: data dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".remote.token.*")
	if err != nil {
		return fmt.Errorf("remote: temp token: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("remote: chmod token: %w", err)
	}
	if _, err := tmp.WriteString(tok + "\n"); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("remote: write token: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("remote: close token: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("remote: install token: %w", err)
	}
	return nil
}

func EnsureToken() (string, error) {
	if tok := ReadToken(); tok != "" {
		return tok, nil
	}
	return RotateToken()
}

func RotateToken() (string, error) {
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	if err := writeToken(tok); err != nil {
		return "", err
	}
	return tok, nil
}

func Enabled() bool {
	if os.Getenv("SSG_REMOTE") == "1" {
		return true
	}
	_, err := statPath(enabledPath())
	return err == nil
}

func SetEnabled(on bool) error {
	path := enabledPath()
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remote: remove marker: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("remote: data dir: %w", err)
	}
	if err := os.WriteFile(path, []byte("1\n"), 0o600); err != nil {
		return fmt.Errorf("remote: write marker: %w", err)
	}
	return nil
}

type Info struct {
	IPv4     string
	DNSName  string
	HostName string
}

var brewTailscaleCLIs = []string{"/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale"}

func tailscaleFallbacks() []string {
	return append(append([]string{}, brewTailscaleCLIs...), macTailscaleCLI, winTailscaleCLI)
}

func tailscaleBin() string {
	if p, err := lookPath("tailscale"); err == nil && p != "" {
		return p
	}
	for _, p := range tailscaleFallbacks() {
		if _, err := statPath(p); err == nil {
			return p
		}
	}
	return ""
}

var tailnetNet = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func IsTailnetAddr(ip net.IP) bool {
	return ip.To4() != nil && tailnetNet.Contains(ip)
}

func IsTailnetSource(a net.Addr) bool {
	t, ok := a.(*net.TCPAddr)
	return ok && t != nil && IsTailnetAddr(t.IP)
}

func parseTailnetIPv4(out []byte) (string, bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	ip := net.ParseIP(strings.TrimSpace(line))
	if ip == nil || ip.To4() == nil || !tailnetNet.Contains(ip) {
		return "", false
	}
	return ip.To4().String(), true
}

func TailnetIPv4() (string, error) {
	bin := tailscaleBin()
	if bin == "" {
		return "", fmt.Errorf("%w: tailscale CLI not found", ErrNoTailnet)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	out, err := runCmd(ctx, bin, "ip", "-4")
	if err != nil {
		return "", fmt.Errorf("%w: tailscale ip -4: %v", ErrNoTailnet, err)
	}
	if ip, ok := parseTailnetIPv4(out); ok {
		return ip, nil
	}
	sctx, scancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer scancel()
	if sout, serr := runCmd(sctx, bin, "status", "--json"); serr == nil {
		if ip, ok := statusIPv4(sout); ok {
			return ip, nil
		}
	}
	return "", fmt.Errorf("%w: unexpected tailscale ip output", ErrNoTailnet)
}

func statusIPv4(out []byte) (string, bool) {
	var st struct {
		Self struct {
			TailscaleIPs []string `json:"TailscaleIPs"`
		} `json:"Self"`
	}
	if json.Unmarshal(out, &st) != nil {
		return "", false
	}
	for _, a := range st.Self.TailscaleIPs {
		if ip, ok := parseTailnetIPv4([]byte(a)); ok {
			return ip, true
		}
	}
	return "", false
}

func Discover() (Info, error) {
	ip, err := TailnetIPv4()
	if err != nil {
		return Info{}, err
	}
	info := Info{IPv4: ip}
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	out, err := runCmd(ctx, tailscaleBin(), "status", "--json")
	if err != nil {
		return info, nil
	}
	var st struct {
		Self struct {
			DNSName  string `json:"DNSName"`
			HostName string `json:"HostName"`
		} `json:"Self"`
	}
	if json.Unmarshal(out, &st) == nil {
		info.DNSName = strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
		info.HostName = strings.TrimSpace(st.Self.HostName)
	}
	return info, nil
}

func (i Info) BaseURL() string {
	host := i.DNSName
	if host == "" {
		host = i.IPv4
	}
	return fmt.Sprintf("http://%s:%d", host, Port)
}

func (i Info) Label() string {
	if i.HostName != "" {
		return i.HostName
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "ssg-host"
}

func PairLink(baseURL, token, name string) string {
	return "sigmashake-remote://pair?v=1&url=" + pairQueryEscape(baseURL) +
		"&token=" + pairQueryEscape(token) +
		"&name=" + pairQueryEscape(name)
}

func pairQueryEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func RenderQR(link string, out io.Writer) error {
	bin, err := lookPath("qrencode")
	if err != nil || bin == "" {
		return ErrNoQR
	}
	var buf bytes.Buffer
	if err := runQR(bin, link, &buf); err != nil {
		return fmt.Errorf("remote: qrencode: %w", err)
	}
	_, err = out.Write(buf.Bytes())
	return err
}
