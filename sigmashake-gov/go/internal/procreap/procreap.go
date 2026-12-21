package procreap

import "sync"

var watched sync.Map

func Watch(pid int) {
	if pid <= 1 {
		return
	}
	if _, loaded := watched.LoadOrStore(pid, struct{}{}); loaded {
		return
	}
	go func() {
		defer watched.Delete(pid)
		Reap(pid)
	}()
}
