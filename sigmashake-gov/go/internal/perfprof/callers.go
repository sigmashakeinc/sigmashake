package perfprof

import "strings"

const (
	callerBrowser = iota
	callerBun
	callerGo
	callerCurl
	callerIOS
	callerOther
	callerCount
)

var callerNames = [callerCount]string{"browser", "bun", "go", "curl", "ios", "other"}

const noCaller = -1

func CallerClass(ua string) int {
	switch {
	case strings.HasPrefix(ua, "SigmaShake%20Remote/"), strings.HasPrefix(ua, "SigmaShakeRemote/"),
		strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		return callerIOS
	case strings.Contains(ua, "PowerShell/"):
		return callerOther
	case strings.HasPrefix(ua, "Mozilla/"):
		return callerBrowser
	case strings.HasPrefix(ua, "Bun/"):
		return callerBun
	case strings.HasPrefix(ua, "Go-http-client/"):
		return callerGo
	case strings.HasPrefix(ua, "curl/"):
		return callerCurl
	}
	return callerOther
}
