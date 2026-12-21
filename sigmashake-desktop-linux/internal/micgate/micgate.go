package micgate

import (
	"net/url"
	"strings"
	"sync"
)

type PermissionKind string

const (
	PermissionKindAudioOnly  PermissionKind = "audio"
	PermissionKindVideoOnly  PermissionKind = "video"
	PermissionKindAudioVideo PermissionKind = "audio-video"
	PermissionKindOther      PermissionKind = "other"
)

var (
	originMu        sync.RWMutex
	dashboardOrigin string
)

func SetDashboardOrigin(origin string) {
	originMu.Lock()
	dashboardOrigin = strings.TrimRight(strings.TrimSpace(origin), "/")
	originMu.Unlock()
}

func DashboardOrigin() string {
	originMu.RLock()
	defer originMu.RUnlock()
	return dashboardOrigin
}

func DecideMicPermission(requestOrigin string, kind PermissionKind) bool {
	if kind != PermissionKindAudioOnly {
		return false
	}
	configured := DashboardOrigin()
	if configured == "" {
		return false
	}
	return strings.TrimRight(strings.TrimSpace(requestOrigin), "/") == configured
}

func OriginOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func ParseKind(s string) PermissionKind {
	switch PermissionKind(s) {
	case PermissionKindAudioOnly:
		return PermissionKindAudioOnly
	case PermissionKindVideoOnly:
		return PermissionKindVideoOnly
	case PermissionKindAudioVideo:
		return PermissionKindAudioVideo
	default:
		return PermissionKindOther
	}
}

func HandleRequest(uri, kind string) bool {
	return DecideMicPermission(OriginOf(uri), ParseKind(kind))
}

type MatrixCase struct {
	Name   string
	Origin string
	Kind   PermissionKind
	Want   bool
}

func CheckMatrix() (checked int, failed []string) {
	const origin = "http://127.0.0.1:5599"
	prev := DashboardOrigin()
	defer SetDashboardOrigin(prev)

	cases := []MatrixCase{
		{"audio-only from the dashboard origin is allowed", origin, PermissionKindAudioOnly, true},
		{"audio-only with a trailing slash is allowed", origin + "/", PermissionKindAudioOnly, true},
		{"camera-only is denied", origin, PermissionKindVideoOnly, false},
		{"combined audio and video is denied", origin, PermissionKindAudioVideo, false},
		{"other permission kind is denied", origin, PermissionKindOther, false},
		{"unknown kind string is denied", origin, ParseKind("garbage"), false},
		{"different port is denied", "http://127.0.0.1:5600", PermissionKindAudioOnly, false},
		{"different host is denied", "http://localhost:5599", PermissionKindAudioOnly, false},
		{"different scheme is denied", "https://127.0.0.1:5599", PermissionKindAudioOnly, false},
		{"remote origin is denied", "https://example.com", PermissionKindAudioOnly, false},
		{"empty origin is denied", "", PermissionKindAudioOnly, false},
		{"origin prefix attack is denied", origin + ".evil.example", PermissionKindAudioOnly, false},
	}

	SetDashboardOrigin(origin)
	for _, c := range cases {
		checked++
		if DecideMicPermission(c.Origin, c.Kind) != c.Want {
			failed = append(failed, c.Name)
		}
	}

	SetDashboardOrigin("")
	checked++
	if DecideMicPermission(origin, PermissionKindAudioOnly) || DecideMicPermission("", PermissionKindAudioOnly) {
		failed = append(failed, "unset dashboard origin denies everything")
	}

	SetDashboardOrigin(origin)
	checked++
	if !HandleRequest(origin+"/plugins/voice?token=x", "audio") ||
		HandleRequest("about:blank", "audio") ||
		HandleRequest(origin+"/plugins/voice", "audio-video") {
		failed = append(failed, "page URI reduces to origin before the decision")
	}
	return checked, failed
}
