package cli

import (
	"github.com/sigmashakeinc/ssg-go/internal/procreap"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

var serveChildPIDsFn = serveChildPIDs

func serveReapInheritedChildren() {
	if !server.HasInheritedListener() {
		return
	}
	serveReapInherited(serveChildPIDsFn(), terminal.InheritedSessionPIDs())
}

func serveReapInherited(children []int, exclude map[int]struct{}) {
	for _, pid := range children {
		if _, session := exclude[pid]; session {
			continue
		}
		procreap.Watch(pid)
	}
}
