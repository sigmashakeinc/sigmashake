package emergency

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const word = "emergency"

func Match(text string) bool {
	lower := strings.ToLower(text)
	from := 0
	for {
		i := strings.Index(lower[from:], word)
		if i < 0 {
			return false
		}
		i += from
		from = i + len(word)
		if wordRuneBefore(lower[:i]) || wordRuneAfter(lower[from:]) {
			continue
		}
		if negated(lower[:i]) {
			continue
		}
		return true
	}
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func wordRuneBefore(prefix string) bool {
	r, n := utf8.DecodeLastRuneInString(prefix)
	return n > 0 && isWordRune(r)
}

func wordRuneAfter(suffix string) bool {
	r, n := utf8.DecodeRuneInString(suffix)
	return n > 0 && isWordRune(r)
}

func isDash(r rune) bool {
	switch r {
	case '-', '‐', '‑', '‒', '–', '—', '−':
		return true
	}
	return false
}

func negated(prefix string) bool {
	p := strings.TrimRightFunc(prefix, func(r rune) bool { return unicode.IsSpace(r) || isDash(r) })
	if len(p) == len(prefix) {
		return false
	}
	return hasWordSuffix(p, "non") || hasWordSuffix(p, "no")
}

func hasWordSuffix(s, w string) bool {
	if !strings.HasSuffix(s, w) {
		return false
	}
	return !wordRuneBefore(s[:len(s)-len(w)])
}

var pastedGlyphs = []string{"●", "⏺", "⎿", "│", "╭", "╰", "├", "└"}

func StripPasted(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	fence := ""
	for _, line := range lines {
		t := strings.TrimLeft(line, " \t\r")
		if f := fenceOf(t); f != "" {
			switch {
			case fence == "":
				fence = f
			case f == fence:
				fence = ""
			}
			continue
		}
		if fence != "" || strings.HasPrefix(t, ">") || startsWithGlyph(t) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func fenceOf(t string) string {
	for _, f := range []string{"```", "~~~"} {
		if strings.HasPrefix(t, f) {
			return f
		}
	}
	return ""
}

func startsWithGlyph(t string) bool {
	for _, g := range pastedGlyphs {
		if strings.HasPrefix(t, g) {
			return true
		}
	}
	return false
}
