package chatbridge

import (
	"regexp"
	"sync"
)

type lazyEntry struct {
	label string
	force func()
}

var lazyRegistry []lazyEntry

func lazyRe(expr string) func() *regexp.Regexp {
	get := sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
	lazyRegistry = append(lazyRegistry, lazyEntry{label: expr, force: func() { get() }})
	return get
}
