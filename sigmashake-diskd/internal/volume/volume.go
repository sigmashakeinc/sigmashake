package volume

import (
	"errors"
	"fmt"
	"io/fs"
)

const GiB = uint64(1) << 30

const minFloor = 25 * GiB

type Usage struct {
	Path  string
	Total uint64
	Free  uint64
	ID    string
}

func Floor(total uint64) uint64 {
	return min(max(minFloor, total/20), total/4)
}

func Stat(path string) (Usage, error) {
	total, free, id, err := statPlatform(path)
	if err != nil {
		return Usage{}, fmt.Errorf("volume: stat %q: %w", path, err)
	}
	if free > total {
		free = total
	}
	return Usage{Path: path, Total: total, Free: free, ID: id}, nil
}

func GroupFunc(paths []string, stat func(string) (Usage, error)) (map[string][]string, map[string]Usage, error) {
	groups := make(map[string][]string)
	usage := make(map[string]Usage)
	for _, p := range paths {
		u, err := stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if _, seen := usage[u.ID]; !seen {
			usage[u.ID] = u
		}
		groups[u.ID] = append(groups[u.ID], p)
	}
	return groups, usage, nil
}

func Human(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
