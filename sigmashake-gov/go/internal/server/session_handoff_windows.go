//go:build windows

package server

import "path/filepath"

func writeSessionHandoff(string, []byte) error { return errHandoffUnsupported }

func takeSessionHandoff(string) ([]byte, error) { return nil, errHandoffUnsupported }

func sessionHandoffDirOf(home string) string {
	return filepath.Join(home, sessionHandoffDirName)
}
