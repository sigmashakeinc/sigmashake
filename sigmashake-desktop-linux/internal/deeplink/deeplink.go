package deeplink

import (
	"net/url"
	"strings"
)

const Scheme = "sigmashake"

const maxLen = 4096

func Valid(arg string) bool {
	if len(arg) > maxLen || len(arg) < len(Scheme+"://") {
		return false
	}
	if !strings.EqualFold(arg[:len(Scheme)+3], Scheme+"://") {
		return false
	}
	for _, r := range arg {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(arg)
	return err == nil && u.User == nil && u.Scheme == Scheme
}

func Any(args []string) bool {
	for _, a := range args {
		if Valid(a) {
			return true
		}
	}
	return false
}

func Redact(arg string) string {
	prefix := Scheme + "://"
	if len(arg) >= len(prefix) && strings.EqualFold(arg[:len(prefix)], prefix) {
		return prefix + "<redacted>"
	}
	return arg
}

func RedactAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = Redact(a)
	}
	return out
}
