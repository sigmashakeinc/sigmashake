//go:build !linux

package gate

import "errors"

var errNoSpawn = errors.New("gate: this build does not start the gate script off Linux")

func (r *Reader) realSpawn(gateName string) ([]byte, error) {
	return nil, errNoSpawn
}
