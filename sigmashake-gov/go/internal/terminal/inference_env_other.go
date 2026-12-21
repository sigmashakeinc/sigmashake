//go:build !linux && !darwin

package terminal

import "errors"

func readProcessParent(int) (int, error) {
	return 0, errors.New("no parent reader on this OS")
}
