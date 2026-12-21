package forkattr

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var userAtServiceRe = regexp.MustCompile(`user@[0-9]+\.service$`)

var userSliceRootRe = regexp.MustCompile(`^/user\.slice(/user-[0-9]+\.slice)?$`)

var sessionScopeRe = regexp.MustCompile(`session-[^/]*\.scope`)

var graphicalKeywords = []string{
	"cosmic",
	"tilix",
	"ghostty",
	"gnome-",
	"greeter",
	"xorg",
	"wayland",
	"display-manager",
}

var streamingKeywords = []string{
	"sigmashake-obs",
	"obs",
	"sigmashake-chat-elixir",
	"sigmashake-chat-golang",
	"sigmashake-navi",
	"super-saiyan-vfx",
	"sigmashake-twitch",
	"ssvfx",
	"pipewire",
	"wireplumber",
}

var gpuServiceKeywords = []string{
	"sigmashake-ollama",
}

var containerRuntimeKeywords = []string{
	"docker",
	"dockerd",
	"containerd",
	"k3s",
	"kubelet",
	"crio",
	"podman",
}

var agentCLIKeywords = []string{
	"claude",
	"codex",
	"opencode",
	"agy",
	"antigravity",
	"cursor",
}

func IsProtected(cgroupPath string, comm string, pid int) (bool, string) {
	if cgroupPath == "" {
		return true, "empty/unknown/unparseable cgroup path — cannot positively attribute, never a kill target"
	}

	if pid == 1 {
		return true, "pid 1 (init) — never a kill target"
	}
	if pid != 0 && pid == os.Getpid() {
		return true, "this is the running vitals daemon's own pid"
	}

	if strings.Contains(cgroupPath, "sigmashake-vitals.service") {
		return true, "vitals' own cgroup (sigmashake-vitals.service)"
	}

	if strings.Contains(cgroupPath, "sigmashake-traffic.service") {
		return true, "sigmashake-traffic.service is the PSU power-safety gate itself and the largest measured idle fork contributor — killing it removes the box's own protection, never a kill target"
	}

	if strings.Contains(cgroupPath, "init.scope") {
		return true, "init.scope (systemd)"
	}
	if strings.EqualFold(comm, "systemd") {
		return true, "systemd / user manager process (comm=systemd)"
	}
	if userAtServiceRe.MatchString(cgroupPath) {
		return true, "bare user@<uid>.service scope (systemd --user manager)"
	}
	if userSliceRootRe.MatchString(cgroupPath) {
		return true, "user.slice / user-<uid>.slice root"
	}

	lowerPath := strings.ToLower(cgroupPath)
	lowerComm := strings.ToLower(comm)

	if sessionScopeRe.MatchString(cgroupPath) {
		return true, "session-*.scope (graphical/login session)"
	}
	if reason, ok := matchAny(lowerPath, lowerComm, graphicalKeywords, "graphical/display session or terminal component"); ok {
		return true, reason
	}

	if reason, ok := matchAny(lowerPath, lowerComm, streamingKeywords, "OBS/streaming stack component"); ok {
		return true, reason
	}

	if reason, ok := matchAny(lowerPath, lowerComm, gpuServiceKeywords, "GPU service"); ok {
		return true, reason
	}

	if reason, ok := matchAny(lowerPath, lowerComm, containerRuntimeKeywords, "container runtime component"); ok {
		return true, reason
	}

	if reason, ok := matchAny(lowerPath, lowerComm, agentCLIKeywords, "coding-agent CLI session"); ok {
		return true, reason
	}

	if strings.Contains(cgroupPath, "bun.slice") || strings.Contains(cgroupPath, "bun-build.slice") {
		return true, "bun.slice/bun-build.slice build-gate confinement scope (gate-managed)"
	}

	if strings.HasPrefix(cgroupPath, "/system.slice") || strings.Contains(cgroupPath, "/system.slice/") {
		return true, "under /system.slice — system-level service, not killable from a user daemon"
	}

	return false, ""
}

func matchAny(lowerPath, lowerComm string, keywords []string, class string) (string, bool) {
	for _, kw := range keywords {
		if strings.Contains(lowerPath, kw) || strings.Contains(lowerComm, kw) {
			return fmt.Sprintf("%s (matched %q)", class, kw), true
		}
	}
	return "", false
}
