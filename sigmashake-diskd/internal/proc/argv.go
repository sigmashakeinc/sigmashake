package proc

import "strings"

func (s *Snapshot) Any(match func(path string) bool) bool {
	for _, p := range s.cwds {
		if match(p) {
			return true
		}
	}
	return false
}

func ArgvText() (string, error) { return argvText() }

func joinArgv(raw []byte) string {
	return strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " "))
}
