package agentthreads

import (
	"bytes"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

func CloudRecordStrings(record []byte, want map[string]struct{}) (map[string]any, bool) {
	s := cloudScan{b: record, want: want, out: map[string]any{}}
	for k := range want {
		s.maxKey = max(s.maxKey, len(k))
	}
	switch s.open() {
	case cloudOpenNull:
		return nil, true
	case cloudOpenBad:
		return nil, false
	}
	for {
		switch s.pair() {
		case cloudPairMore:
			continue
		case cloudPairEnd:
			return s.out, true
		default:
			return nil, false
		}
	}
}

type cloudScan struct {
	b      []byte
	i      int
	want   map[string]struct{}
	maxKey int
	keyBuf [128]byte
	out    map[string]any
}

const (
	cloudOpenObject = iota
	cloudOpenNull
	cloudOpenBad
)

const (
	cloudPairMore = iota
	cloudPairEnd
	cloudPairBad
)

func (s *cloudScan) open() int {
	i := cloudSkipSpace(s.b, 0)
	switch {
	case i >= len(s.b):
		return cloudOpenBad
	case s.b[i] == '{':
		s.i = i + 1
		return cloudOpenObject
	case bytes.HasPrefix(s.b[i:], []byte("null")) && cloudSkipSpace(s.b, i+4) >= len(s.b):
		return cloudOpenNull
	}
	return cloudOpenBad
}

func (s *cloudScan) pair() int {
	s.i = cloudSkipSpace(s.b, s.i)
	if s.i >= len(s.b) || s.b[s.i] == '}' {
		return cloudPairEnd
	}
	key, wanted, ok := s.readKey()
	if !ok || !s.readColon() || !s.readValue(key, wanted) {
		return cloudPairBad
	}
	return s.readSeparator()
}

func (s *cloudScan) readKey() (key string, wanted, ok bool) {
	if s.b[s.i] != '"' {
		return "", false, false
	}
	end, esc, ok := cloudScanString(s.b, s.i)
	if !ok {
		return "", false, false
	}
	key, wanted = cloudMatchKey(s.b[s.i+1:end-1], esc, s.want, s.maxKey, s.keyBuf[:0])
	s.i = cloudSkipSpace(s.b, end)
	return key, wanted, true
}

func (s *cloudScan) readColon() bool {
	if s.i >= len(s.b) || s.b[s.i] != ':' {
		return false
	}
	s.i = cloudSkipSpace(s.b, s.i+1)
	return s.i < len(s.b)
}

func (s *cloudScan) readValue(key string, wanted bool) bool {
	if wanted && s.b[s.i] == '"' {
		end, esc, ok := cloudScanString(s.b, s.i)
		if !ok {
			return false
		}
		s.out[key] = cloudStringOf(s.b[s.i+1:end-1], esc)
		s.i = end
		return true
	}
	j := cloudSkipValue(s.b, s.i)
	if j < 0 {
		return false
	}
	if wanted {
		s.out[key] = nil
	}
	s.i = j
	return true
}

func (s *cloudScan) readSeparator() int {
	s.i = cloudSkipSpace(s.b, s.i)
	if s.i >= len(s.b) {
		return cloudPairEnd
	}
	switch s.b[s.i] {
	case ',':
		s.i++
		return cloudPairMore
	case '}':
		return cloudPairEnd
	}
	return cloudPairBad
}

func cloudSkipSpace(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func cloudScanString(b []byte, i int) (end int, esc, ok bool) {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			esc = true
			j++
		case '"':
			return j + 1, esc, true
		}
	}
	return 0, esc, false
}

func cloudSkipValue(b []byte, i int) int {
	switch b[i] {
	case '"':
		return cloudStringEnd(b, i)
	case '{', '[':
		return cloudSkipContainer(b, i)
	}
	return cloudSkipLiteral(b, i)
}

func cloudStringEnd(b []byte, i int) int {
	end, _, ok := cloudScanString(b, i)
	if !ok {
		return -1
	}
	return end
}

func cloudSkipContainer(b []byte, i int) int {
	depth := 0
	for j := i; j < len(b); j++ {
		switch b[j] {
		case '"':
			end := cloudStringEnd(b, j)
			if end < 0 {
				return -1
			}
			j = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func cloudSkipLiteral(b []byte, i int) int {
	j := i
	for j < len(b) {
		switch b[j] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			if j == i {
				return -1
			}
			return j
		}
		j++
	}
	return j
}

func cloudMatchKey(raw []byte, esc bool, want map[string]struct{}, maxKey int, buf []byte) (string, bool) {
	if esc {
		if len(raw) > 6*maxKey {
			return "", false
		}
		raw = cloudUnescape(buf, raw)
	}
	if len(raw) > maxKey {
		return "", false
	}
	if _, ok := want[string(raw)]; !ok {
		return "", false
	}
	return string(raw), true
}

func cloudStringOf(raw []byte, esc bool) string {
	if !esc && utf8.Valid(raw) {
		return string(raw)
	}
	return string(cloudUnescape(make([]byte, 0, len(raw)), raw))
}

func cloudUnescape(dst, s []byte) []byte {
	for r := 0; r < len(s); {
		switch {
		case s[r] == '\\':
			var ok bool
			if dst, r, ok = cloudUnescapeEscape(dst, s, r); !ok {
				return dst
			}
		case s[r] < utf8.RuneSelf:
			dst = append(dst, s[r])
			r++
		default:
			rr, size := utf8.DecodeRune(s[r:])
			r += size
			dst = utf8.AppendRune(dst, rr)
		}
	}
	return dst
}

func cloudUnescapeEscape(dst, s []byte, r int) ([]byte, int, bool) {
	if r+1 >= len(s) {
		return dst, r, false
	}
	if s[r+1] == 'u' {
		return cloudUnescapeU(dst, s, r)
	}
	c := cloudSimpleEscape(s[r+1])
	if c == 0 {
		return dst, r, false
	}
	return append(dst, c), r + 2, true
}

func cloudSimpleEscape(c byte) byte {
	switch c {
	case '"', '\\', '/', '\'':
		return c
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	}
	return 0
}

func cloudUnescapeU(dst, s []byte, r int) ([]byte, int, bool) {
	rr := cloudHex4(s[r:])
	if rr < 0 {
		return dst, r, false
	}
	r += 6
	if utf16.IsSurrogate(rr) {
		rr1 := cloudHex4(s[r:])
		if dec := utf16.DecodeRune(rr, rr1); dec != unicode.ReplacementChar {
			return utf8.AppendRune(dst, dec), r + 6, true
		}
		rr = unicode.ReplacementChar
	}
	return utf8.AppendRune(dst, rr), r, true
}

func cloudHex4(s []byte) rune {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return -1
	}
	var r rune
	for _, c := range s[2:6] {
		d, ok := cloudHexDigit(c)
		if !ok {
			return -1
		}
		r = r*16 + rune(d)
	}
	return r
}

func cloudHexDigit(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
