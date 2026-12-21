package webview

import (
	"github.com/pkg/browser"
	"github.com/sigmashakeinc/ssg-desktop/internal/navclassify"
)

var scheduleConnect func()

var browserOpenURL = browser.OpenURL

var RetryTarget func(uri string) string

func handleRetryTarget(uri string) string {
	if RetryTarget == nil {
		return ""
	}
	return RetryTarget(uri)
}

func WireExternalLinks() {
	if scheduleConnect != nil {
		scheduleConnect()
	}
}

func shouldExternalize(uri string) bool {
	external, _ := navclassify.ClassifyNavigationURL(uri, "127.0.0.1")
	return external
}

func handleNavigation(uri string) bool {
	if !shouldExternalize(uri) {
		return false
	}
	openExternal(uri)
	return true
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func openExternal(uri string) {
	if uri == "" {
		return
	}
	_ = browserOpenURL(uri)
}
