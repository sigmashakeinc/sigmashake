package shellrpc

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

var (
	mu     sync.RWMutex
	origin string
	logf   func(string)
	audit  func(event, severity string, fields map[string]string)
)

func SetLogger(f func(string)) {
	mu.Lock()
	logf = f
	mu.Unlock()
}

func Log(line string) {
	mu.RLock()
	f := logf
	mu.RUnlock()
	if f != nil {
		f(line)
	}
}

func SetAudit(f func(event, severity string, fields map[string]string)) {
	mu.Lock()
	audit = f
	mu.Unlock()
}

func Audit(event, severity string, fields map[string]string) {
	mu.RLock()
	f := audit
	mu.RUnlock()
	if f != nil {
		f(event, severity, fields)
	}
}

func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("shellrpc: origin is not a URL")
	}
	if err := checkOriginScheme(u); err != nil {
		return "", err
	}
	if err := checkOriginShape(u); err != nil {
		return "", err
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if host == "" || port == "" {
		return "", errors.New("shellrpc: origin needs a host and an explicit port")
	}
	if err := checkOriginPort(port); err != nil {
		return "", err
	}
	return u.Scheme + "://" + bracketIPv6(host) + ":" + port, nil
}

func checkOriginScheme(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("shellrpc: origin scheme must be http or https")
	}
	return nil
}

func checkOriginShape(u *url.URL) error {
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("shellrpc: origin must be scheme://host:port only")
	}
	return nil
}

func checkOriginPort(port string) error {
	if p, perr := strconv.Atoi(port); perr != nil || p < 1 || p > 65535 {
		return errors.New("shellrpc: origin port is out of range")
	}
	return nil
}

func bracketIPv6(host string) string {
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func SetOrigin(raw string) error {
	o, err := NormalizeOrigin(raw)
	mu.Lock()
	origin = o
	mu.Unlock()
	return err
}

func Origin() string {
	mu.RLock()
	defer mu.RUnlock()
	return origin
}

func PageOrigin(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}
