//go:build !unix

package cli

import "os"

func profileOpenSummary(ref string) (*os.File, error) {
	return os.Open(ref)
}
