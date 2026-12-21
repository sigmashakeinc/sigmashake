//go:build !unix && !windows

package safefs

import "os"

func handleLinkCount(*os.File) (uint64, bool, error) {
	return 0, false, nil
}
