package webview

import "strings"

var hardwareAccelPolicy string

func SetHardwareAccelPolicy(policy string) {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "on":
		hardwareAccelPolicy = "on"
	case "off":
		hardwareAccelPolicy = "off"
	default:
		hardwareAccelPolicy = ""
	}
}

func HardwareAccelPolicy() string { return hardwareAccelPolicy }

var scheduleHardwareAccelConnect func(always bool)

func WireHardwareAccelPolicy() {
	if hardwareAccelPolicy == "" {
		return
	}
	if scheduleHardwareAccelConnect != nil {
		scheduleHardwareAccelConnect(hardwareAccelPolicy == "on")
	}
}
