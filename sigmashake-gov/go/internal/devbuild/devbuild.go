package devbuild

import (
	"regexp"
	"strings"
	"sync"
)

var (
	zeroRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^0\.0\.0(?:[-+.]|$)`) })
	tagRe  = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?i)(?:^|[-+.])dev(?:$|[-+.\d])`) })
)

func IsVersion(v string) bool {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if v == "" {
		return false
	}
	return zeroRe().MatchString(v) || tagRe().MatchString(v)
}
