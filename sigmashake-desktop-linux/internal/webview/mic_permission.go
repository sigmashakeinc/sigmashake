package webview

import (
	"net"
	"net/url"
	"strconv"

	"github.com/sigmashakeinc/ssg-desktop/internal/micgate"
	"github.com/sigmashakeinc/ssg-desktop/internal/winopts"
)

type PermissionKind = micgate.PermissionKind

const (
	PermissionKindAudioOnly  = micgate.PermissionKindAudioOnly
	PermissionKindVideoOnly  = micgate.PermissionKindVideoOnly
	PermissionKindAudioVideo = micgate.PermissionKindAudioVideo
	PermissionKindOther      = micgate.PermissionKindOther
)

func SetDashboardOrigin(origin string) {
	micgate.SetDashboardOrigin(origin)
	if p, ok := parseDashboardPort(micgate.DashboardOrigin()); ok {
		winopts.SetLiveDashboardPort(p)
		return
	}
	winopts.SetLiveDashboardPort(0)
}

func DashboardOrigin() string { return micgate.DashboardOrigin() }

func parseDashboardPort(origin string) (int, bool) {
	if origin == "" {
		return 0, false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return 0, false
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return 0, false
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 {
		return 0, false
	}
	return p, true
}

func DecideMicPermission(requestOrigin string, kind PermissionKind) bool {
	return micgate.DecideMicPermission(requestOrigin, kind)
}

func originOf(rawURL string) string { return micgate.OriginOf(rawURL) }

func parseMicPermissionKind(s string) PermissionKind { return micgate.ParseKind(s) }

func handleMicPermissionRequest(uri, kindStr string) bool {
	return micgate.HandleRequest(uri, kindStr)
}

var scheduleMicPermissionConnect func()

func WireMicPermission() {
	if scheduleMicPermissionConnect != nil {
		scheduleMicPermissionConnect()
	}
}
