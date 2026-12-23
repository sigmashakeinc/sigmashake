package daemon

import (
	"regexp"
	"strings"
	"sync"
)

var (
	devBuildZeroRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^0\.0\.0(?:[-+.]|$)`) })
	devBuildTagRe  = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?i)(?:^|[-+.])dev(?:$|[-+.\d])`) })
)

func IsDevBuildVersion(v string) bool {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if v == "" {
		return false
	}
	return devBuildZeroRe().MatchString(v) || devBuildTagRe().MatchString(v)
}
