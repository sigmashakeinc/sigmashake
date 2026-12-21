package daemon

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func atomicWriteFile0600Daemon(path string, content []byte) error {
	tmp := path + ".hb.tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(content)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if herr := daemonHardenFileFn(tmp); herr != nil {
		fmt.Fprintln(daemonHardenLog, "daemon: warn: "+config.HardenWarning(path, herr))
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

var (
	daemonHardenFileFn           = config.HardenFileACL
	daemonHardenLog    io.Writer = os.Stderr
)

const daemonSleepPoll = 1 * time.Second

func (d *Daemon) pollSleep(wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if d.stopOnce.Load() {
			return false
		}
		remain := time.Until(deadline)
		step := daemonSleepPoll
		if remain < step {
			step = remain
		}
		if step > 0 {
			time.Sleep(step)
		}
	}
	return !d.stopOnce.Load()
}
