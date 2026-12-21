package goengine

import "encoding/hex"

const (
	deobfuscateMaxScan       = 4096
	deobfuscateMinEncodedLen = 8
)

func DeobfuscateCommand(cmd string) string {
	if len(cmd) == 0 {
		return cmd
	}
	scan := cmd
	if len(scan) > deobfuscateMaxScan {
		scan = scan[:deobfuscateMaxScan]
	}

	if decoded, ok := tryDecodeHex(scan); ok {
		return decoded
	}

	if decoded, ok := tryDecodeBase64(scan); ok {
		return decoded
	}

	return cmd
}

func tryDecodeHex(s string) (string, bool) {
	for i := 0; i < len(s)-1; i++ {
		if s[i] != '0' || (s[i+1] != 'x' && s[i+1] != 'X') {
			continue
		}
		if decoded, ok := tryDecodeHexAt(s, i+2); ok {
			return decoded, true
		}
	}
	return "", false
}

func tryDecodeHexAt(s string, start int) (string, bool) {
	end := start
	for end < len(s) && isHexDigit(s[end]) {
		end++
	}
	segment := s[start:end]
	if len(segment) < deobfuscateMinEncodedLen {
		return "", false
	}
	b, err := hex.DecodeString(segment)
	if err == nil && isPrintableASCII(b) {
		return string(b), true
	}
	return "", false
}

func tryDecodeBase64(s string) (string, bool) {
	idx := indexOfSubstring(s, "base64")
	if idx < 0 {
		return "", false
	}
	start := 0
	for start < idx && !isBase64Char(s[start]) {
		start++
	}
	end := start
	for end < len(s) && (isBase64Char(s[end]) || s[end] == '=') {
		end++
	}
	segment := s[start:end]
	if len(segment) < deobfuscateMinEncodedLen {
		return "", false
	}
	b, err := decodeBase64(segment)
	if err != nil {
		return "", false
	}
	if !isPrintableASCII(b) {
		return "", false
	}
	return string(b), true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isBase64Char(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') || c == '+' || c == '/' || c == '-' || c == '_'
}

func isPrintableASCII(b []byte) bool {
	for _, c := range b {
		if c < 0x09 || (c > 0x0D && c < 0x20) || c > 0x7E {
			return false
		}
	}
	return true
}

func indexOfSubstring(s, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func base64Value(c byte) byte {
	if v, ok := base64ValueAlnum(c); ok {
		return v
	}
	switch c {
	case '+', '-':
		return 62
	case '/', '_':
		return 63
	}
	return 0xFF
}

func base64ValueAlnum(c byte) (byte, bool) {
	switch {
	case c >= 'A' && c <= 'Z':
		return c - 'A', true
	case c >= 'a' && c <= 'z':
		return c - 'a' + 26, true
	case c >= '0' && c <= '9':
		return c - '0' + 52, true
	}
	return 0, false
}

func decodeBase64(s string) ([]byte, error) {
	padding := (4 - len(s)%4) % 4
	padded := s
	for i := 0; i < padding; i++ {
		padded += "="
	}

	out := make([]byte, 0, len(padded)*3/4)
	for i := 0; i < len(padded)-3; i += 4 {
		a := base64Value(padded[i])
		b := base64Value(padded[i+1])
		c := base64Value(padded[i+2])
		d := base64Value(padded[i+3])
		if a == 0xFF || b == 0xFF {
			return nil, hex.ErrLength
		}
		out = append(out, (a<<2)|(b>>4))
		if padded[i+2] != '=' {
			if c == 0xFF {
				return nil, hex.ErrLength
			}
			out = append(out, (b<<4)|(c>>2))
		}
		if padded[i+3] != '=' {
			if d == 0xFF {
				return nil, hex.ErrLength
			}
			out = append(out, (c<<6)|d)
		}
	}
	return out, nil
}
