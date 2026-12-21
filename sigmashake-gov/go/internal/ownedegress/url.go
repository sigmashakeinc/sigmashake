package ownedegress

import "strings"

var userContentHosts = []string{
	"clip.sigmashake.com",
	"vibe.sigmashake.com",
	"showcase.sigmashake.com",
	"guild.sigmashake.com",
	"only.sigmashake.com",
	"promo.sigmashake.com",
	"ads.sigmashake.com",
	"support.sigmashake.com",
	"society.sigmashake.com",
	"vcs.sigmashake.com",
	"streamcord.sigmashake.com",
	"yt-chat.sigmashake.com",
	"discord.sigmashake.com",
	"demo.sigmashake.com",
}

func IsUserContentHost(host string) bool {
	for _, h := range userContentHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

func normalizeDomain(domain string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if !ValidHost(d) || !strings.Contains(d, ".") {
		return "", false
	}
	if NumericLastLabel(d) {
		return "", false
	}
	return d, true
}

func isOwned(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func ValidHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for {
		label, rest, more := strings.Cut(h, ".")
		if !validLabel(label) {
			return false
		}
		if !more {
			return true
		}
		h = rest
	}
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		if !isLabelChar(l[i]) {
			return false
		}
	}
	return true
}

func isLabelChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
}

func NumericLastLabel(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	return last != "" && last[0] >= '0' && last[0] <= '9'
}

func IsPort(s string) bool {
	if s == "" || len(s) > 5 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isSchemeToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && ((s[i] >= '0' && s[i] <= '9') || s[i] == '+' || s[i] == '-' || s[i] == '.'):
		default:
			return false
		}
	}
	return s != ""
}

func hostOf(raw string) (string, bool) {
	rest := raw
	if i := strings.Index(rest, "://"); i > 0 && isSchemeToken(rest[:i]) {
		if s := strings.ToLower(rest[:i]); s != "http" && s != "https" {
			return "", false
		}
		rest = rest[i+3:]
	}
	auth := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		auth = rest[:i]
	}
	if i := strings.LastIndexByte(auth, ':'); i >= 0 {
		if !IsPort(auth[i+1:]) {
			return "", false
		}
		auth = auth[:i]
	}
	host := strings.ToLower(auth)
	if !ValidHost(host) {
		return "", false
	}
	return host, true
}
