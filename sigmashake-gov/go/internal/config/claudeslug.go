package config

import (
	"strings"
	"unicode/utf16"
)

func ClaudeProjectSlug(dir string) string {
	var b strings.Builder
	b.Grow(len(dir))
	for _, u := range utf16.Encode([]rune(dir)) {
		if u < 0x80 && (u >= '0' && u <= '9' || u >= 'a' && u <= 'z' || u >= 'A' && u <= 'Z') {
			b.WriteByte(byte(u))
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
