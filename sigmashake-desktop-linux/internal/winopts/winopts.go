package winopts

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"
)

const DefaultWindowOpacity = 0.65

func TransparencyEnabled(getenv func(string) string) bool {
	v := strings.TrimSpace(getenv("SIGMASHAKE_DESKTOP_TRANSPARENT"))
	return !(strings.EqualFold(v, "0") || strings.EqualFold(v, "false"))
}

func ResolveWindowOpacity(getenv func(string) string, persisted string) (opacity float64, translucent bool) {
	if v, ok := parseOpacity(getenv("SIGMASHAKE_DESKTOP_OPACITY")); ok {
		return clampOpacity(v), v < 1
	}
	if v, ok := parseOpacity(persisted); ok {
		return clampOpacity(v), v < 1
	}
	if TransparencyEnabled(getenv) {
		return DefaultWindowOpacity, true
	}
	return 1.0, false
}

func ResolveWindowGlass(getenv func(string) string, persisted string, composited bool) (opacity float64, translucent bool) {
	op, legacyTranslucent := ResolveWindowOpacity(getenv, persisted)
	if !composited || !(legacyTranslucent || TransparencyEnabled(getenv)) {
		return 1.0, false
	}
	return op, true
}

func BackgroundAlpha(opacity float64) uint8 {
	opacity = clampOpacity(opacity)
	return uint8(math.Round(opacity * 255))
}

func parseOpacity(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if v < 0 || v > 1 {
		return 0, false
	}
	return v, true
}

func clampOpacity(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func GPUAccelPolicy(getenv func(string) string, persistedPref string) string {
	if v := normalizeOnOff(getenv("SIGMASHAKE_DESKTOP_GPU_ACCEL")); v != "" {
		return v
	}
	return normalizeOnOff(persistedPref)
}

func ForceDMABufRenderer(getenv func(string) string, gpuAccelPolicy string) bool {
	if gpuAccelPolicy != "on" {
		return false
	}
	return getenv("WEBKIT_FORCE_DMABUF_RENDERER") == "" &&
		getenv("WEBKIT_DISABLE_DMABUF_RENDERER") == "" &&
		getenv("WEBKIT_DISABLE_COMPOSITING_MODE") == ""
}

var liveDashboardPort atomic.Int32

func SetLiveDashboardPort(port int) {
	if port <= 0 {
		liveDashboardPort.Store(0)
		return
	}
	liveDashboardPort.Store(int32(port))
}

func LiveDashboardPort() (int, bool) {
	p := int(liveDashboardPort.Load())
	if p <= 0 {
		return 0, false
	}
	return p, true
}

type LiveDashboard struct{}

func (LiveDashboard) GetDashboardPort() int {
	p, _ := LiveDashboardPort()
	return p
}

func normalizeOnOff(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on":
		return "on"
	case "off":
		return "off"
	default:
		return ""
	}
}

const defaultGdkBackend = "wayland,x11"

func ResolveGdkBackend(getenv func(string) string, persistedPref string) (string, bool) {
	if strings.TrimSpace(getenv("GDK_BACKEND")) != "" {
		return "", false
	}
	if v := strings.TrimSpace(getenv("SIGMASHAKE_DESKTOP_BACKEND")); v != "" {
		return v, true
	}
	if v := strings.TrimSpace(persistedPref); v != "" {
		return v, true
	}
	return defaultGdkBackend, true
}
