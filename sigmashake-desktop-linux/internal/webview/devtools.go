package webview

import "strings"

const DevtoolsEnv = "SSG_DESKTOP_DEVTOOLS"

var scheduleDevtoolsSettings func()

var scheduleDevtoolsToggle func()

var devtoolsAllowed bool

func DevtoolsAllowed(getenv func(string) string, version string) bool {
	return getenv(DevtoolsEnv) == "1" || strings.Contains(version, "-dev")
}

func WireDevtools(allowed bool) {
	devtoolsAllowed = allowed
	if allowed && scheduleDevtoolsSettings != nil {
		scheduleDevtoolsSettings()
	}
}

func ToggleDevtools() bool {
	if !devtoolsAllowed || scheduleDevtoolsToggle == nil {
		return false
	}
	scheduleDevtoolsToggle()
	return true
}
