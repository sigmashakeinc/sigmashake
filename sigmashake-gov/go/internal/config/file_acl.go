package config

import (
	"errors"
	"os"
	"path/filepath"
)

func ErrWithoutPath(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

func HardenWarning(path string, err error) string {
	return "could not make " + filepath.Base(path) + " owner-only: " + err.Error()
}
