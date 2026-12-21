package agentthreads

import (
	"regexp"
	"sync"
)

type lazyEntry struct {
	expr  string
	force func()
}

var lazyRegistry []lazyEntry

func lazyRe(expr string) func() *regexp.Regexp {
	get := sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
	lazyRegistry = append(lazyRegistry, lazyEntry{expr: expr, force: func() { get() }})
	return get
}

func lazyRes(exprs []string) func() []*regexp.Regexp {
	get := sync.OnceValue(func() []*regexp.Regexp {
		res := make([]*regexp.Regexp, len(exprs))
		for i, e := range exprs {
			res[i] = regexp.MustCompile(e)
		}
		return res
	})
	for _, e := range exprs {
		lazyRegistry = append(lazyRegistry, lazyEntry{expr: e, force: func() { get() }})
	}
	return get
}
