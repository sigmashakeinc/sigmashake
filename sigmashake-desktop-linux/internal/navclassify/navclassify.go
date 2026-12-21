package navclassify

import (
	"net/url"
	"strings"
)

func ClassifyNavigationURL(uri, dashboardBaseHost string) (external bool, reason string) {
	if uri == "" {
		return false, "empty URI — nothing to classify, stays in-app/inert"
	}

	u, err := url.Parse(uri)
	if err != nil {
		return false, "unparsable URI, treated as in-app/inert: " + err.Error()
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false, "non-http(s) scheme " + describeScheme(scheme) + " stays in-app/inert"
	}

	host := strings.ToLower(u.Hostname())
	if isLoopbackHost(host) {
		return false, "loopback host " + describeScheme(host) + " — same-origin dashboard, stays in-app"
	}
	if dashboardBaseHost != "" && host == strings.ToLower(dashboardBaseHost) {
		return false, "matches configured dashboard host " + describeScheme(host) + " — stays in-app"
	}

	return true, "external http(s) host " + describeScheme(host) + " routed to the system browser"
}

func isLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func describeScheme(s string) string {
	if s == "" {
		return "(empty)"
	}
	return s
}
