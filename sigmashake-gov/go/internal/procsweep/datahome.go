package procsweep

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

var dataHomeOf = dataHomeOfImpl

func dataHomeOfImpl(pid int) string {
	if pid <= 0 {
		return ""
	}
	return dataHomeFromEnviron(environOf(pid))
}

func readLinuxEnviron(pid int) []byte {
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "environ"))
	if err != nil {
		return nil
	}
	return raw
}

func dataHomeFromEnviron(env []byte) string {
	get := func(key string) string {
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte(key+"=")); ok {
				return string(v)
			}
		}
		return ""
	}
	if d := get("SIGMASHAKE_TEST_DIR"); d != "" {
		return filepath.Join(d, ".sigmashake")
	}
	if d := get("SIGMASHAKE_HOME"); d != "" {
		return d
	}
	for _, key := range []string{"HOME", "USERPROFILE"} {
		if d := get(key); d != "" {
			return filepath.Join(d, ".sigmashake")
		}
	}
	return ""
}
