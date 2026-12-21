package threatintel

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type IocType string

const (
	IocTypeDomain  IocType = "domain"
	IocTypeIP      IocType = "ip"
	IocTypeURL     IocType = "url"
	IocTypeHash    IocType = "hash"
	IocTypePackage IocType = "package"
)

func ValidIocType(t IocType) bool {
	switch t {
	case IocTypeDomain, IocTypeIP, IocTypeURL, IocTypeHash, IocTypePackage:
		return true
	}
	return false
}

type IocClass string

const (
	IocClassC2           IocClass = "c2"
	IocClassPhishing     IocClass = "phishing"
	IocClassMalware      IocClass = "malware"
	IocClassCoinminer    IocClass = "coinminer"
	IocClassRansomware   IocClass = "ransomware"
	IocClassSupplyChain  IocClass = "supply_chain"
	IocClassConfigPoison IocClass = "config_poison"
	IocClassSpam         IocClass = "spam"
	IocClassOther        IocClass = "other"
)

func Canonicalize(raw string, t IocType) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("canonicalize: empty value for type=%s", t)
	}
	switch t {
	case IocTypeDomain:
		return canonicalizeDomain(raw, trimmed)

	case IocTypeIP:
		return strings.ToLower(trimmed), nil

	case IocTypeURL:
		return canonicalizeURL(raw, trimmed)

	case IocTypeHash:
		return strings.ToLower(trimmed), nil

	case IocTypePackage:
		return strings.ToLower(trimmed), nil

	default:
		return "", fmt.Errorf("canonicalize: unknown type=%s", t)
	}
}

func canonicalizeDomain(raw, trimmed string) (string, error) {
	d := trimmed
	if after, ok := stripScheme(d); ok {
		d = after
	}
	d = strings.SplitN(d, "/", 2)[0]
	d = strings.SplitN(d, ":", 2)[0]
	d = strings.ToLower(d)
	d = strings.TrimSuffix(d, ".")
	if d == "" {
		return "", fmt.Errorf("canonicalize: empty domain after normalization: raw=%q", raw)
	}
	return d, nil
}

func canonicalizeURL(raw, trimmed string) (string, error) {
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" {
		u, err = url.Parse("https://" + trimmed)
		if err != nil {
			return "", fmt.Errorf("canonicalize: cannot parse URL %q: %w", raw, err)
		}
	}
	scheme := strings.ToLower(u.Scheme) + "://"
	host := strings.ToLower(u.Hostname())
	portStr := ""
	if p := u.Port(); p != "" {
		portStr = ":" + p
	}
	path := u.EscapedPath()
	if path == "/" {
		path = ""
	}
	search := ""
	if u.RawQuery != "" {
		search = "?" + u.RawQuery
	}
	fragment := ""
	if u.Fragment != "" {
		fragment = "#" + u.Fragment
	}
	return scheme + host + portStr + path + search + fragment, nil
}

func SHA256Hex(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func CanonicalizeAndHash(raw string, t IocType) (canonical, valueHash string, err error) {
	canonical, err = Canonicalize(raw, t)
	if err != nil {
		return "", "", err
	}
	valueHash = SHA256Hex(canonical)
	return canonical, valueHash, nil
}

var ErrEmptyValue = errors.New("canonicalize: empty value after normalization")

func stripScheme(s string) (string, bool) {
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "https://") {
		return s[8:], true
	}
	if strings.HasPrefix(lower, "http://") {
		return s[7:], true
	}
	return s, false
}
