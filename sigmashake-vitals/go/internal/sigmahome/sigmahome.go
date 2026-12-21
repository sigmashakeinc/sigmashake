package sigmahome

import (
	"os"
	"path/filepath"
)

func Home() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("HOME"); d != "" {
		return d
	}
	if d := os.Getenv("USERPROFILE"); d != "" {
		return d
	}
	d, _ := os.UserHomeDir()
	return d
}

func Dir() string {
	if d := os.Getenv("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := os.Getenv("SIGMASHAKE_HOME"); d != "" {
		if filepath.IsAbs(d) {
			return d
		}
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return d
	}
	return filepath.Join(Home(), ".sigmashake")
}
