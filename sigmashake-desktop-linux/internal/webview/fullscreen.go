package webview

const (
	keyF11 uint32 = 0xffc8

	fullscreenBlockingMods uint32 = 1<<0 | 1<<2 | 1<<3 | 1<<26 | 1<<27 | 1<<28
)

var scheduleFullscreen func()

func WireFullscreen() {
	if scheduleFullscreen != nil {
		scheduleFullscreen()
	}
}

func isFullscreenKey(keyval uint32, state uint32) bool {
	return keyval == keyF11 && state&fullscreenBlockingMods == 0
}

func nextFullscreenAction(isFullscreen bool) string {
	if isFullscreen {
		return "leave"
	}
	return "enter"
}
