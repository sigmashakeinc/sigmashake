package govguard

import (
	"net/url"
	"os"
	"strings"
)

const BuildAPIEnv = "SSG_BUILD_API_URL"

func BuildAPIBase() string {
	value := strings.TrimSpace(os.Getenv(BuildAPIEnv))
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || !TrustedBuildOrigin(parsed) {
		return ""
	}
	return strings.TrimRight(value, "/")
}

func BuildAPIRejected() bool {
	return strings.TrimSpace(os.Getenv(BuildAPIEnv)) != "" && BuildAPIBase() == ""
}

func TrustedBuildOrigin(u *url.URL) bool {
	host := u.Hostname()
	if host == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return host == "127.0.0.1" || host == "::1" || host == "localhost"
	}
	return false
}
