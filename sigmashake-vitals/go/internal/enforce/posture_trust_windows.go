//go:build windows

package enforce

import "os"

func checkPostureFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return &os.PathError{Op: "posture", Path: path, Err: os.ErrInvalid}
	}
	return nil
}
