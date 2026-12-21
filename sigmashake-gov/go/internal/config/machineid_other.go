//go:build !windows

package config

import "errors"

func readWindowsMachineGUID() (string, error) {
	return "", errors.New("machine guid: windows only")
}
