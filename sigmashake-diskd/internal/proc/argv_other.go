//go:build !linux && !darwin && !windows

package proc

func argvText() (string, error) { return "", ErrUnsupported }
