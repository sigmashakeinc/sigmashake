//go:build windows

package terminal

import "errors"

func readProcessEnv(int) ([]string, error) {
	return nil, errors.New("no env reader on this OS")
}
