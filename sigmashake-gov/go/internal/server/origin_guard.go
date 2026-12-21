package server

import (
	"net/http"
	"net/url"
	"strings"
)

const foreignOriginRefusal = "403 — Origin not allowed"

const authFailOrigin = "origin_not_allowed"

func requestOriginAllowed(req *http.Request, pluginCredential bool) bool {
	origin := req.Header.Get("Origin")
	if origin == "" {
		switch req.Header.Get("Sec-Fetch-Site") {
		case "cross-site", "same-site":
			return isTrustedEditorRequest(req)
		}
		return true
	}
	if origin == "null" {
		return pluginCredential
	}
	if originIsServeHost(origin, req.Host) || originIsServeLoopbackAlias(origin, req.Host) {
		return true
	}
	for _, p := range trustedEditorPrefixes {
		if strings.HasPrefix(origin, p) {
			return true
		}
	}
	return false
}

func (r *Router) refuseForeignOrigin(w http.ResponseWriter, req *http.Request, path string, pluginCredential, headerCredential bool) bool {
	if headerCredential || !strings.HasPrefix(path, "/api/") || requestOriginAllowed(req, pluginCredential) {
		return false
	}
	noteTerminalWSReason(req, "origin_not_allowed")
	r.auditAuthFailure(req, authFailOrigin)
	writeAPIOrPlainError(w, path, http.StatusForbidden, foreignOriginRefusal)
	return true
}

func headerCredentialAuth(req *http.Request, auth authResult) bool {
	if !auth.authed || !auth.explicit || auth.plugin.ID != "" || auth.session || auth.legacyCookie || auth.urlTokenAuth {
		return false
	}
	if _, queryToken := explicitQueryToken(req); queryToken {
		return false
	}
	return requestHeaderToken(req) != "" && constantTimeEquals(requestHeaderToken(req), auth.credential)
}

func originIsServeLoopbackAlias(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if !isLoopbackSpelling(strings.ToLower(u.Hostname())) || !isLoopbackSpelling(hostnameFromHeader(host)) {
		return false
	}
	fallback := "80"
	if u.Scheme == "https" {
		fallback = "443"
	}
	return portOrDefault(u.Port(), fallback) == portOrDefault(hostHeaderPort(host), fallback)
}

func isLoopbackSpelling(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func portOrDefault(port, fallback string) string {
	if port == "" {
		return fallback
	}
	return port
}

func hostHeaderPort(h string) string {
	h = strings.TrimSpace(h)
	if strings.HasPrefix(h, "[") {
		end := strings.IndexByte(h, ']')
		if end == -1 || end+1 >= len(h) || h[end+1] != ':' {
			return ""
		}
		return h[end+2:]
	}
	if strings.Count(h, ":") == 1 {
		return h[strings.IndexByte(h, ':')+1:]
	}
	return ""
}
