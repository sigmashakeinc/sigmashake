package transcriptscan

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func GuardResult(res *Result) {
	guard := func(p *string) { *p = EscapeCtl(Guard(*p)) }
	for i := range res.Findings {
		f := &res.Findings[i]
		for _, p := range []*string{&f.Agent, &f.Session, &f.Time, &f.Location, &f.Tool, &f.Type, &f.Masked, &f.FixRule, &f.Fix, &f.File} {
			guard(p)
		}
	}
	for i := range res.Scanned {
		guard(&res.Scanned[i].Agent)
		guard(&res.Scanned[i].Dir)
	}
	for i := range res.NotScanned {
		s := &res.NotScanned[i]
		guard(&s.Agent)
		guard(&s.Path)
		guard(&s.Reason)
	}
}

func EscapeCtl(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, "\\x%02x", s[i])
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			fmt.Fprintf(&b, "\\x%02x", r)
		case r == 0x2028 || r == 0x2029:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}
