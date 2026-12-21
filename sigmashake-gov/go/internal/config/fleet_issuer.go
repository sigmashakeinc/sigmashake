package config

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"strings"
)

func b64urlDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

const fleetIssuerRecordFile = "agent.issuer.json"

type fleetIssuerParts struct {
	scheme string
	host   string
}

func FleetIssuerHost(rawJWT string) string {
	return fleetIssuerOf(rawJWT).host
}

func FleetIssuerBase(rawJWT string) string {
	p := fleetIssuerOf(rawJWT)
	if p.host == "" {
		return ""
	}
	scheme := p.scheme
	if scheme == "" {
		scheme = "https"
		if fleetLoopbackHostName(hostWithoutPort(p.host)) {
			scheme = "http"
		}
	}
	return scheme + "://" + p.host
}

func fleetIssuerOf(rawJWT string) fleetIssuerParts {
	claims, ok := fleetJWTIssuerClaims(rawJWT)
	if !ok {
		return fleetIssuerParts{}
	}
	data, err := os.ReadFile(Path(fleetIssuerRecordFile))
	if err != nil {
		return fleetIssuerParts{}
	}
	var rec struct {
		Host   string `json:"host"`
		Scheme string `json:"scheme"`
		Sub    string `json:"sub"`
		Org    string `json:"org"`
	}
	if json.Unmarshal(data, &rec) != nil || rec.Sub != claims.Sub || rec.Org != claims.Org || rec.Host == "" {
		return fleetIssuerParts{}
	}
	if fleetIssuerRetiredHost(rec.Host) {
		return fleetIssuerParts{}
	}
	parts := fleetIssuerParts{host: strings.ToLower(rec.Host)}
	if s := strings.ToLower(rec.Scheme); s == "http" || s == "https" {
		parts.scheme = s
	}
	return parts
}

type fleetJWTClaims struct {
	Sub string `json:"sub"`
	Org string `json:"org"`
}

func fleetJWTIssuerClaims(raw string) (fleetJWTClaims, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 3 || parts[1] == "" {
		return fleetJWTClaims{}, false
	}
	payload, err := b64urlDecode(parts[1])
	if err != nil {
		return fleetJWTClaims{}, false
	}
	var c fleetJWTClaims
	if json.Unmarshal(payload, &c) != nil {
		return fleetJWTClaims{}, false
	}
	return c, true
}

func hostWithoutPort(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

func fleetIssuerRetiredHost(hostport string) bool {
	h := strings.ToLower(hostWithoutPort(hostport))
	return h == "sigmashake.com" || strings.HasSuffix(h, ".sigmashake.com")
}

func fleetLoopbackHostName(host string) bool {
	h := strings.ToLower(host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func FleetIssuerRecordRequired(fleetURL string) bool {
	u, err := url.Parse(strings.TrimSpace(fleetURL))
	if err != nil || u.Host == "" {
		return true
	}
	a, err := url.Parse(strings.TrimSpace(FleetAPIURL()))
	if err != nil || a.Host == "" {
		return true
	}
	return !(strings.EqualFold(u.Scheme, a.Scheme) && strings.EqualFold(u.Host, a.Host))
}

func FleetIssuerRecordPath() string { return Path(fleetIssuerRecordFile) }

func FleetIssuerRecordJSON(agentJWT, fleetURL string) (record []byte, ok bool) {
	u, err := url.Parse(strings.TrimSpace(fleetURL))
	if err != nil || u.Host == "" {
		return nil, false
	}
	claims, ok := fleetJWTIssuerClaims(agentJWT)
	if !ok {
		return nil, false
	}
	scheme := ""
	if s := strings.ToLower(u.Scheme); s == "http" || s == "https" {
		scheme = s
	}
	b, err := json.Marshal(struct {
		Host   string `json:"host"`
		Scheme string `json:"scheme,omitempty"`
		Sub    string `json:"sub"`
		Org    string `json:"org"`
	}{strings.ToLower(u.Host), scheme, claims.Sub, claims.Org})
	if err != nil {
		return nil, false
	}
	return b, true
}
