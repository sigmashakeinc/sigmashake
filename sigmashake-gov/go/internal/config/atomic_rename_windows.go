//go:build windows

package config

func renameRetryablePlatform(err error) bool {
	return isAccessDenied(err) || isSharingViolation(err)
}
