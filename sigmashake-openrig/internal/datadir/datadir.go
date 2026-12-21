package datadir

import (
	"errors"
	"os"
	"path/filepath"
)

func Home(env func(string) string) (string, error) {
	for _, key := range []string{"SIGMASHAKE_TEST_DIR", "HOME", "USERPROFILE"} {
		if v := env(key); v != "" {
			return v, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if home == "" {
		return "", errors.New("datadir: no home directory")
	}
	return home, nil
}

func Dir(env func(string) string) (string, error) {
	if d := env("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake"), nil
	}
	if d := env("SIGMASHAKE_HOME"); d != "" {
		return d, nil
	}
	home, err := Home(env)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sigmashake"), nil
}
