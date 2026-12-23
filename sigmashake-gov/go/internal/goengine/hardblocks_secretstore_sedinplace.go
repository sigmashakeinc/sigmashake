package goengine

import "strings"

func secretSedInPlaceSubst(args []shWord) bool {
	inPlace, scripts, wantScript := false, 0, false
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		if secretMayMakeOption(w) || w.split {
			return false
		}
		a := dequoteShellWord(w.text)
		switch {
		case wantScript:
			if !secretSedSubstScript(a) {
				return false
			}
			scripts++
			wantScript = false
		case a == "" || a == "-" || a[0] != '-':
			if scripts == 0 {
				if !secretSedSubstScript(a) {
					return false
				}
				scripts++
			}
		case a == "-e" || a == "--expression":
			wantScript = true
		case a == "--in-place" || strings.HasPrefix(a, "--in-place="):
			inPlace = true
		case a == "--regexp-extended" || a == "--quiet" || a == "--silent" || a == "--separate":
		case a[1] != '-' && secretSedInPlaceBundle(a, &inPlace):
		default:
			return false
		}
	}
	return inPlace && scripts > 0 && !wantScript
}

func secretSedInPlaceBundle(a string, inPlace *bool) bool {
	for i := 1; i < len(a); i++ {
		switch c := a[i]; {
		case strings.IndexByte("nEsrz", c) >= 0:
		case c == 'i':
			suffix := a[i+1:]
			if strings.Trim(suffix, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~-") != "" {
				return false
			}
			*inPlace = true
			return true
		default:
			return false
		}
	}
	return true
}

func secretSedSubstScript(s string) bool {
	if secretHasToken(s) {
		return false
	}
	if strings.ContainsAny(s, "\n\r\x00") {
		return false
	}
	i := 0
	switch {
	case i < len(s) && s[i] == '$':
		i++
	case i < len(s) && secretDigit(s[i]):
		for i < len(s) && secretDigit(s[i]) {
			i++
		}
		if i < len(s) && s[i] == ',' {
			i++
			if i < len(s) && s[i] == '$' {
				i++
			} else {
				j := i
				for i < len(s) && secretDigit(s[i]) {
					i++
				}
				if i == j {
					return false
				}
			}
		}
	}
	if i+1 >= len(s) || s[i] != 's' {
		return false
	}
	delim := s[i+1]
	if strings.IndexByte("/|,#@:%", delim) < 0 {
		return false
	}
	i += 2
	for part := 0; part < 2; part++ {
		for i < len(s) && s[i] != delim {
			if s[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(s) {
			return false
		}
		i++
	}
	return strings.Trim(s[i:], "gpIiMm0123456789") == ""
}

func secretDigit(c byte) bool {
	return c >= '0' && c <= '9'
}
