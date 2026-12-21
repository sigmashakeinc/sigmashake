package engine

import (
	"errors"
	"io/fs"

	"github.com/sigmashakeinc/diskd/internal/volume"
)

func LowSpace(paths []string) (bool, error) {
	low := false
	for _, p := range paths {
		u, err := volume.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if u.Total > 0 && u.Free < volume.Floor(u.Total) {
			low = true
		}
	}
	return low, nil
}
