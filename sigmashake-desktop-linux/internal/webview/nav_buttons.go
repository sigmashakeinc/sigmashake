package webview

type NavAction int

const (
	NavNone NavAction = iota
	NavSwallow
	NavBack
	NavForward
)

const (
	gdkButtonBack    = 8
	gdkButtonForward = 9
)

func navButtonAction(button int, canGoBack, canGoForward bool) NavAction {
	switch button {
	case gdkButtonBack:
		if canGoBack {
			return NavBack
		}
		return NavSwallow
	case gdkButtonForward:
		if canGoForward {
			return NavForward
		}
		return NavSwallow
	}
	return NavNone
}
