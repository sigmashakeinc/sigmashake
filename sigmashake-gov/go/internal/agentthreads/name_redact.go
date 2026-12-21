package agentthreads

import (
	"strings"
	"unicode"
)

type NameRedactor func(title string) string

const nameMark = "[redacted]"

var (
	strictCardRe       = lazyRe(`\b(?:\d[\s./\x{3002}\x{FF61}\x{30FB}\x{FF65}\x{30FC}\x{FF70}-]{0,3}){12,18}\d\b`)
	strictSeedRe       = lazyRe(`\b(?:[A-Za-z2-7]{4}\s+){3,}[A-Za-z2-7]{4}\b`)
	strictCodeRe       = lazyRe(`(?i)\bcode\s*[:=]?\s*[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
	strictAssignRe     = lazyRe(`(?i)[A-Za-z0-9_.-]*(?:pass(?:word|wd|phrase|code)?|secret|token|api[_-]?key|private[_-]?key|credential|otp)[A-Za-z0-9_.-]*["']?\s*[=:]\s*\S+`)
	strictDBPassRe     = lazyRe(`((?:^|[^A-Za-z0-9_.-])(?i:mysql[a-z]*|mariadb(?:-[a-z]+)?|mycli|sshpass)(?:\.exe)?[ \t](?:[^|;&]{0,400}?\s)??-p[ \t]*)(?:"[^"]+"?|'[^']+'?|[^\s"'|-]\S*)`)
	strictDBPassDashRe = lazyRe(`((?:^|[^A-Za-z0-9_.-])(?i:mysql[a-z]*|mariadb(?:-[a-z]+)?|mycli|sshpass)(?:\.exe)?[ \t](?:[^|;&]{0,400}?\s)??-p)-[^\s"']+`)
	strictHtpasswdRe   = lazyRe(`(?i)\bhtpasswd(?:\.exe)?[ \t]+[^\n|;&]*`)
	strictBatchFlagRe  = lazyRe(`(?:^|\s)(?:--batch|-[A-Za-z]*b[A-Za-z]*)(?:\s|$)`)
	strictRunRe        = lazyRe(`[A-Za-z0-9_+/=.-]{12,}`)
)

func StrictNameRedact(title string) string {
	s := NormalizeTitle(title)
	s = strictCardRe().ReplaceAllString(s, nameMark)
	s = strictSeedRe().ReplaceAllStringFunc(s, markSeed)
	s = Redact(s)
	s = strictShortPass(s)
	s = strictCodeRe().ReplaceAllString(s, nameMark)
	s = strictAssignRe().ReplaceAllString(s, nameMark)
	return strictRunRe().ReplaceAllStringFunc(s, func(run string) string {
		if strictRun(run) {
			return nameMark
		}
		return run
	})
}

func strictShortPass(s string) string {
	s = strictDBPassRe().ReplaceAllString(s, "${1}"+nameMark)
	s = strictDBPassDashRe().ReplaceAllString(s, "${1}"+nameMark)
	return strictHtpasswdRe().ReplaceAllStringFunc(s, func(m string) string {
		if strictBatchFlagRe().MatchString(m) {
			return nameMark
		}
		return m
	})
}

func markSeed(m string) string {
	if strings.ContainsAny(m, "0123456789") {
		return nameMark
	}
	return m
}

const titleSpaces = "\t\n\r\v\f\u0085\u2028\u2029\u2800"

func NormalizeTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(titleSpaces, r) {
			return ' '
		}
		if isTitleControl(r) {
			return -1
		}
		return foldTitleRune(r)
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var titleIgnorable = []*unicode.RangeTable{unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector}

func isTitleControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || unicode.In(r, titleIgnorable...)
}

func foldTitleRune(r rune) rune {
	switch {
	case r >= 0xff01 && r <= 0xff5e:
		return r - 0xfee0
	case r == 0x2212 || r == 0x2043 || unicode.Is(unicode.Pd, r):
		return '-'
	}
	return foldDigit(r)
}

func foldDigit(r rune) rune {
	if r < 0x80 || !unicode.IsDigit(r) {
		return r
	}
	return '0' + (r-ndStart(r))%10
}

func ndStart(r rune) rune {
	for _, g := range unicode.Nd.R16 {
		if rune(g.Lo) <= r && r <= rune(g.Hi) {
			return rune(g.Lo)
		}
	}
	for _, g := range unicode.Nd.R32 {
		if rune(g.Lo) <= r && r <= rune(g.Hi) {
			return rune(g.Lo)
		}
	}
	return r
}

func strictRun(run string) bool {
	return len(run) >= 16 || strings.ContainsAny(run, "0123456789")
}

func (m *Mirror) nameRedactor() NameRedactor {
	if m.opt.NameRedactor != nil {
		return m.opt.NameRedactor
	}
	return StrictNameRedact
}

func (m *Mirror) WantedThreadName(e Entity) string { return m.threadName(m.sanitize(e)) }

func (m *Mirror) threadName(e Entity) string {
	if e.TitleClean == titleCleanVersion {
		return e.threadNameWith(keepTitle)
	}
	return e.threadNameWith(m.nameRedactor())
}

func keepTitle(title string) string { return title }
