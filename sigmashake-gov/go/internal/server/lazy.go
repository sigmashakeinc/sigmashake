package server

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

func lazyValue[T any](name string, build func() T) func() T {
	get := sync.OnceValue(build)
	lazyRegistry = append(lazyRegistry, lazyEntry{label: name, force: func() { get() }})
	return get
}
