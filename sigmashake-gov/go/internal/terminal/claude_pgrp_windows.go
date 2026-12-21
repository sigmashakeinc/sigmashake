//go:build windows

package terminal

func platformPtyForeground(*Session) claudeFgState { return claudeFgUnknown }
