package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/buildinfo"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/rulewatch"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var (
	imageWatchInterval  = rulewatch.DefaultPollInterval
	imageBackoff        = 5 * time.Minute
	imageMoveInterval   = time.Minute
	imageProbeTimeout   = 5 * time.Second
	imageRefreshTimeout = time.Minute
	imageProbe          = buildinfo.Probe
	imageRefresh        = runImageRefresh
	imageCanMove        = HandoffSupported
	imageSelfID         = SelfBuildID
	imageHashFile       = hashFile
	imageSupervisedExit = (*Daemon).exitForSupervisor
	imageStaleExit      = (*Daemon).exitAfterDrain
	imageStartStat      = func(path string) (os.FileInfo, error) {
		if runtime.GOOS == "linux" {
			if fi, err := os.Stat("/proc/self/exe"); err == nil {
				return fi, nil
			}
		}
		return statIdentity(path)
	}
)

const imageMoveStampSuffix = ".move"

const imageMaxTried = 64

const imageOutputTail = 300

type imageSig struct {
	size  int64
	mtime int64
}

func imageSigOf(fi os.FileInfo) imageSig {
	return imageSig{size: fi.Size(), mtime: fi.ModTime().UnixNano()}
}

type imageWatch struct {
	path  string
	start os.FileInfo

	stale         atomic.Bool
	checked       atomic.Int64
	installedUnix atomic.Int64

	stat        func(string) (os.FileInfo, error)
	gateNext    atomic.Int64
	gateChanged atomic.Bool
	refusing    atomic.Bool
	acked       atomic.Pointer[imageSig]

	seen     os.FileInfo
	detected map[imageSig]bool
	tried    map[imageSig]bool
	notNewer map[imageSig]bool
	backoff  map[imageSig]time.Time
}

func recordStartImage() *imageWatch {
	path, err := selfBuildIDPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: image watch off: cannot find the own executable: %v\n", err)
		return nil
	}
	path = strings.TrimSuffix(path, " (deleted)")
	fi, err := imageStartStat(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon: image watch off: cannot read %s: %v\n", path, err)
		return nil
	}
	return &imageWatch{
		path:     path,
		start:    fi,
		detected: map[imageSig]bool{},
		tried:    map[imageSig]bool{},
		notNewer: map[imageSig]bool{},
		backoff:  map[imageSig]time.Time{},
	}
}

func (d *Daemon) startImageWatch() {
	if d.image.Load() == nil {
		return
	}
	go d.imageLoop()
}

func (d *Daemon) imageLoop() {
	tick := time.NewTicker(imageWatchInterval)
	defer tick.Stop()
	for range tick.C {
		if d.stopOnce.Load() {
			return
		}
		d.imageTick(time.Now())
	}
}

func publishStartImage(w *imageWatch) {
	if w != nil {
		startImageInfo.Store(&w.start)
	}
}

func (d *Daemon) removeOwnBuildSidecar() {
	if s, ok := readBuildSidecar(d.socketPath); ok && s.PID == os.Getpid() {
		_ = os.Remove(d.socketPath + buildSidecarSuffix)
	}
}

func (d *Daemon) imageTick(now time.Time) {
	w := d.image.Load()
	if w == nil {
		return
	}
	w.checked.Store(now.UnixMilli())

	cur, ok := w.confirmNewImage()
	if !ok {
		return
	}
	sig := imageSigOf(cur)
	w.noteDetected(sig, cur)
	if w.notNewer[sig] {
		return
	}
	w.stale.Store(true)
	if !d.imageMayMove(w, sig, now) {
		return
	}
	d.imageMove(w, sig, now)
}

func (w *imageWatch) confirmNewImage() (os.FileInfo, bool) {
	cur, err := statIdentity(w.path)
	if err != nil {
		w.seen = nil
		return nil, false
	}
	if sameFileIdentity(w.start, cur) {
		w.seen = nil
		if w.stale.Swap(false) {
			fmt.Fprintf(os.Stderr, "daemon: the image on disk at %s is the running image again\n", w.path)
		}
		return nil, false
	}
	if w.seen == nil || !sameFileIdentity(w.seen, cur) {
		w.seen = cur
		return nil, false
	}
	return cur, true
}

func (w *imageWatch) noteDetected(sig imageSig, cur os.FileInfo) {
	if w.detected[sig] {
		return
	}
	w.detected[sig] = true
	fmt.Fprintf(os.Stderr, "daemon: a new image is on disk at %s (size %d, modified %s); this daemon still runs the old image\n",
		w.path, sig.size, cur.ModTime().UTC().Format(time.RFC3339))
}

func (d *Daemon) imageMayMove(w *imageWatch, sig imageSig, now time.Time) bool {
	if w.tried[sig] || len(w.tried) >= imageMaxTried || now.Before(w.backoff[sig]) {
		return false
	}
	return !d.swapInProgress()
}

func (d *Daemon) imageMove(w *imageWatch, sig imageSig, now time.Time) {
	info, ok := d.imageVetBuild(w, sig, now)
	if !ok {
		return
	}
	if !imageCanMove() {
		w.tried[sig] = true
		fmt.Fprintf(os.Stderr, "daemon: image_stale: this platform has no gap-free handoff. The daemon exits, and the next call starts the new image\n")
		imageStaleExit(d)
		return
	}
	kind, why := imageSupervisorFn(w.path)
	if kind == supervisorOther {
		w.tried[sig] = true
		fmt.Fprintf(os.Stderr, "daemon: the new image at %s waits: %s; the daemon keeps the old image and image_stale stays on\n", w.path, why)
		return
	}
	if !claimMoveStamp(d.socketPath) {
		w.backoff[sig] = now.Add(imageMoveInterval)
		fmt.Fprintf(os.Stderr, "daemon: a daemon of this socket moved less than %s ago; the move to the new image at %s waits\n",
			imageMoveInterval, w.path)
		return
	}
	if kind == supervisorSame {
		w.tried[sig] = true
		imageSupervisedExit(d, why)
		return
	}
	imageStartRefresh(w, sig, info, now)
}

func (d *Daemon) imageVetBuild(w *imageWatch, sig imageSig, now time.Time) (buildinfo.Info, bool) {
	info := imageProbe(w.path, imageProbeTimeout)
	if info.Version == "" && info.CommitUnix == 0 {
		w.backoff[sig] = now.Add(imageBackoff)
		fmt.Fprintf(os.Stderr, "daemon: the new image at %s did not report its build. The daemon keeps the old image and tries this image again in %s\n",
			w.path, imageBackoff)
		return info, false
	}
	w.installedUnix.Store(info.CommitUnix)
	if allow, why := buildinfo.Decide(d.commitUnix, info.CommitUnix); !allow {
		d.imageNotNewer(w, sig, "is refused: "+why)
		return info, false
	}
	if d.imageSameContent(w, info) {
		d.imageNotNewer(w, sig, "has the same content as the running image")
		return info, false
	}
	return info, true
}

func (d *Daemon) imageSameContent(w *imageWatch, info buildinfo.Info) bool {
	if info.Version != d.version || info.CommitUnix != d.commitUnix {
		return false
	}
	have, got := imageSelfID(), imageHashFile(w.path)
	return have != "" && have == got
}

func imageStartRefresh(w *imageWatch, sig imageSig, info buildinfo.Info, now time.Time) {
	fmt.Fprintf(os.Stderr, "daemon: moving to the new image at %s (version %s)\n", w.path, info.Version)
	code, out, err := imageRefresh(w.path, imageRefreshTimeout)
	switch {
	case err != nil:
		w.backoff[sig] = now.Add(imageBackoff)
		fmt.Fprintf(os.Stderr, "daemon: the move to the new image failed: %v\n", err)
	case code == 0:
		w.tried[sig] = true
		fmt.Fprintf(os.Stderr, "daemon: the new image took the request to move; this daemon exits when its socket is replaced\n")
	default:
		if code == ExitHandoffKept {
			w.tried[sig] = true
		} else {
			w.backoff[sig] = now.Add(imageBackoff)
		}
		fmt.Fprintf(os.Stderr, "daemon: the move to the new image did not happen (%s); the daemon keeps the old image: %s\n",
			imageExitName(code), out)
	}
}

func (d *Daemon) imageNotNewer(w *imageWatch, sig imageSig, why string) {
	w.tried[sig] = true
	w.notNewer[sig] = true
	w.stale.Store(false)
	w.acked.Store(&sig)
	fmt.Fprintf(os.Stderr, "daemon: the new image at %s %s\n", w.path, why)
}

func claimMoveStamp(sock string) bool {
	stamp := sock + imageMoveStampSuffix
	if fi, err := os.Stat(stamp); err == nil {
		if age := time.Since(fi.ModTime()); age >= 0 && age < imageMoveInterval {
			return false
		}
	}
	body := strconv.FormatInt(time.Now().UnixNano(), 10)
	return os.WriteFile(stamp, []byte(body), 0o600) == nil
}

func (d *Daemon) exitForSupervisor(label string) {
	fmt.Fprintf(os.Stderr, "daemon: a supervisor (%s) owns this daemon; it exits with code %d so that the supervisor starts the new image\n",
		label, lifecycle.ExitRestart)
	d.exitAfterDrain()
}

func (d *Daemon) exitAfterDrain() {
	go func() {
		time.Sleep(fleetRestartExitDelay)
		d.shutdown()
		osExit(lifecycle.ExitRestart)
	}()
}

func imageExitName(code int) string {
	switch code {
	case ExitHandoffBusy:
		return "another swap holds the lock"
	case ExitHandoffKept:
		return "the new image loaded less healthy than this daemon"
	}
	return fmt.Sprintf("exit code %d", code)
}

func (d *Daemon) swapInProgress() bool {
	if d.ceding.Load() {
		return true
	}
	lock := d.socketPath + handoffLockSuffix
	if _, err := os.Stat(lock); err != nil {
		return false
	}
	return !handoffMutexStale(lock)
}

func runImageRefresh(path string, timeout time.Duration) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "daemon", "--ns="+config.WorkspaceHash(), "--refresh")
	winhide.Hide(cmd)
	cmd.Env = config.StripStartupLockEnv(os.Environ())
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	tail := strings.TrimSpace(string(out))
	if len(tail) > imageOutputTail {
		tail = tail[len(tail)-imageOutputTail:]
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), tail, nil
	}
	return 0, tail, err
}

func (d *Daemon) refuseOlderSuccessor(running cmdReply) error {
	allow, why := buildinfo.Decide(running.CommitUnix, d.commitUnix)
	if allow {
		return nil
	}
	fmt.Fprintf(os.Stderr, "daemon: handoff refused: this image is older than the running daemon (%s); the running daemon keeps serving\n", why)
	return fmt.Errorf("%w: this image is older than the running daemon: %s", ErrHandoffKept, why)
}

const buildSidecarSuffix = ".build"

type buildSidecar struct {
	PID        int    `json:"pid"`
	Version    string `json:"version"`
	CommitUnix int64  `json:"commit_unix"`
}

func (d *Daemon) writeBuildSidecar() {
	raw, err := json.Marshal(buildSidecar{PID: os.Getpid(), Version: d.version, CommitUnix: d.commitUnix})
	if err != nil {
		return
	}
	path := d.socketPath + buildSidecarSuffix
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "daemon: cannot write %s: %v\n", path, err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		fmt.Fprintf(os.Stderr, "daemon: cannot write %s: %v\n", path, err)
	}
}

func readBuildSidecar(sock string) (s buildSidecar, ok bool) {
	raw, err := os.ReadFile(sock + buildSidecarSuffix)
	if err != nil || json.Unmarshal(raw, &s) != nil || !procSignalable(s.PID) {
		return buildSidecar{}, false
	}
	return s, true
}

func (d *Daemon) sidecarBuild() (buildSidecar, bool) {
	s, ok := readBuildSidecar(d.socketPath)
	if !ok {
		return buildSidecar{}, false
	}
	raw, err := os.ReadFile(d.pidPath)
	if err != nil {
		return buildSidecar{}, false
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	if pid, err := strconv.Atoi(strings.TrimSpace(first)); err != nil || pid != s.PID {
		return buildSidecar{}, false
	}
	return s, true
}

func (d *Daemon) daemonBuild() *wire.DaemonBuild {
	b := &wire.DaemonBuild{Version: d.version, CommitUnix: d.commitUnix, BuildID: selfBuildIDIfReady()}
	if w := d.image.Load(); w != nil {
		b.ImageStale = w.stale.Load()
	}
	return b
}

func (d *Daemon) addImageMetrics(snap map[string]any) {
	snap["commit_unix"] = d.commitUnix
	snap["exe_path"] = ""
	snap["image_stale"] = false
	snap["image_checked_at"] = int64(0)
	snap["installed_commit_unix"] = int64(0)
	if w := d.image.Load(); w != nil {
		snap["exe_path"] = w.path
		snap["image_stale"] = w.stale.Load()
		snap["image_checked_at"] = w.checked.Load()
		snap["installed_commit_unix"] = w.installedUnix.Load()
	}
}
