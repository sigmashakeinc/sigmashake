package procancestry

import (
	"strconv"
	"strings"
)

const MaxDepth = 64

type Source interface {
	Lookup(pid int) (ppid int, start string, ok bool)
}

var Host Source = hostSource{}

func StartToken(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	_, start, ok := Host.Lookup(pid)
	return start, ok && start != ""
}

func IsAncestor(src Source, root int, rootStart string, pid int) bool {
	if src == nil || root <= 0 || rootStart == "" || pid <= 0 {
		return false
	}
	cur := pid
	for i := 0; i < MaxDepth; i++ {
		ppid, start, ok := src.Lookup(cur)
		if !ok {
			return false
		}
		if cur == root {
			return start == rootStart
		}
		if ppid <= 0 || ppid == cur {
			return false
		}
		cur = ppid
	}
	return false
}

func parentPlausible(child, parent uint64, parentOK bool) bool {
	return parentOK && parent <= child
}

func parseProcStat(text string) (ppid int, start string, ok bool) {
	closeParen := strings.LastIndex(text, ")")
	if closeParen < 0 {
		return 0, "", false
	}
	fields := strings.Fields(text[closeParen+1:])
	if len(fields) <= 19 {
		return 0, "", false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil || ppid < 0 {
		return 0, "", false
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return 0, "", false
	}
	return ppid, fields[19], true
}
