package daemon

import (
	"fmt"
	"net"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var staleGateInterval = time.Second

func (w *imageWatch) changedOnDisk(now time.Time) bool {
	if n := now.UnixNano(); n >= w.gateNext.Load() {
		w.gateNext.Store(n + int64(staleGateInterval))
		changed := w.statChanged()
		w.gateChanged.Store(changed)
		if !changed {
			w.refusing.Store(false)
		}
	}
	return w.gateChanged.Load()
}

func (w *imageWatch) statChanged() bool {
	stat := w.stat
	if stat == nil {
		stat = statIdentity
	}
	cur, err := stat(w.path)
	if err != nil {
		return true
	}
	if sameFileIdentity(w.start, cur) {
		return false
	}
	if a := w.acked.Load(); a != nil && *a == imageSigOf(cur) {
		return false
	}
	return true
}

func (d *Daemon) evalRefuseStale(conn net.Conn) bool {
	w := d.image.Load()
	if w == nil || !w.changedOnDisk(time.Now()) {
		return false
	}
	if w.refusing.CompareAndSwap(false, true) {
		fmt.Fprintf(os.Stderr, "daemon: the executable file %s changed; this daemon answers no eval until it moves to the new image. Hooks evaluate in process\n", w.path)
	}
	build := d.daemonBuild()
	build.ImageStale = true
	d.respondJSON(conn, &wire.EvalResult{
		Error:       wire.ErrStaleImage,
		Reason:      "the executable file of this daemon changed; the hook evaluates in process",
		DaemonBuild: build,
	})
	return true
}
