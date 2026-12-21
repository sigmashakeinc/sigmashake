package server

import (
	"net/http"
	"net/url"
	"strings"
)

const authOffCrossSiteRefusal = "403 — Cross-site request refused while the token gate is off"

func authOffMutationAllowed(req *http.Request) bool {
	if !serveHTTPIsMutating(req.Method) {
		return true
	}
	if site := req.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if origin := req.Header.Get("Origin"); origin != "" {
		return originIsServeHost(origin, req.Host)
	}
	return true
}

func originIsServeHost(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}
