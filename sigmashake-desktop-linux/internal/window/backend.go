package window

import "strings"

func PositionRestoreSupported(getenv func(string) string) (ok bool, backend string) {
	backend = resolveBackend(getenv)
	if backend == "wayland" {
		if getenv("WAYLAND_DISPLAY") != "" {
			return false, "wayland"
		}
		return true, "x11"
	}
	return true, backend
}

func resolveBackend(getenv func(string) string) string {
	if first, _, _ := strings.Cut(getenv("GDK_BACKEND"), ","); strings.TrimSpace(first) != "" {
		return strings.ToLower(strings.TrimSpace(first))
	}
	if getenv("WAYLAND_DISPLAY") != "" {
		return "wayland"
	}
	return "x11"
}
