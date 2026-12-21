package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/resourceguard"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	wsrunJobsDirName   = "workspace-runs"
	wsrunMetaFile      = "job.json"
	wsrunLogFile       = "output.log"
	wsrunExitFile      = "exit.code"
	wsrunPidFile       = "pid"
	wsrunFinalizedFile = "finalized"

	wsrunMaxFinalizedDirs = 32
	wsrunTailPoll         = 200 * time.Millisecond
	wsrunPidGrace         = 30 * time.Second
	wsrunTailMaxPartial   = 1 << 20
	wsrunTailChunk        = 4 << 20

	wsrunStateRunning = "running"
	wsrunStateDone    = "done"
	wsrunStateRefused = "refused"
	wsrunStateLost    = "lost"
)

const wsrunWrapperScript = `umask 077
d=$1; shift
echo $$ > "$d/pid"
trap : TERM INT HUP
"$@" >> "$d/output.log" 2>&1
c=$?
printf '%s\n' "$c" > "$d/exit.code.tmp" && mv -f "$d/exit.code.tmp" "$d/exit.code"
`

var wsrunJobIDRe = lazyRe(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

var (
	wsrunRunsDirFn      = func() string { return config.Path(wsrunJobsDirName) }
	wsrunDurableEnabled = func() bool { return runtime.GOOS != "windows" && !testing.Testing() }
	wsrunSpawnFn        = wsrunSpawnDetached
	wsrunPidAliveFn     = wsrunPidAlive
)

type wsrunJobMeta struct {
	JobID      string `json:"jobId"`
	Slug       string `json:"slug"`
	Script     string `json:"script"`
	Kind       string `json:"kind"`
	HeavyGate  string `json:"heavyGate"`
	ProjectDir string `json:"projectDir"`
	Root       string `json:"root"`
	StartedAt  int64  `json:"startedAt"`
	HostID     string `json:"hostId"`
}

type wsrunFinalizeResult struct {
	State    string `json:"state"`
	ExitCode *int   `json:"exitCode,omitempty"`
	At       int64  `json:"at"`
	Already  bool   `json:"-"`
}

func wsrunJobDirFor(id string) (string, bool) {
	if !wsrunJobIDRe().MatchString(id) {
		return "", false
	}
	return filepath.Join(wsrunRunsDirFn(), id), true
}

func wsrunMetaValid(m wsrunJobMeta, id string) bool {
	return m.JobID == id &&
		wsrunScriptRe().MatchString(m.Script) &&
		m.Slug != "" && !strings.ContainsAny(m.Slug, `/\`) && !strings.HasPrefix(m.Slug, ".") &&
		m.Root != "" && filepath.Clean(m.ProjectDir) == filepath.Join(m.Root, m.Slug)
}

func wsrunReadMeta(dir, id string) (wsrunJobMeta, error) {
	var m wsrunJobMeta
	b, err := os.ReadFile(filepath.Join(dir, wsrunMetaFile))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if !wsrunMetaValid(m, id) {
		return m, errors.New("invalid job.json")
	}
	return m, nil
}

func wsrunFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func wsrunWriteFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func wsrunPrepareJobDir(meta wsrunJobMeta) (string, error) {
	runs := wsrunRunsDirFn()
	if err := os.MkdirAll(runs, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(runs, 0o700)
	dir := filepath.Join(runs, meta.JobID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	b, err := json.Marshal(meta)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, wsrunMetaFile), b, 0o600)
	}
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(filepath.Join(dir, wsrunLogFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			err = f.Close()
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func wsrunLaunchArgv(dir, jobID string, argv []string, useScope bool) []string {
	out := []string{}
	if useScope {
		out = append(out, "systemd-run", "--user", "--scope", "--collect", "--quiet", "--unit=ssg-wsrun-"+jobID, "--")
	}
	out = append(out, "/bin/sh", "-c", wsrunWrapperScript, "ssg-wsrun", dir)
	return append(out, argv...)
}

var (
	wsrunScopeOnce sync.Once
	wsrunScopeOK   bool
)

func wsrunScopeAvailable() bool {
	if runtime.GOOS != "linux" || testing.Testing() {
		return false
	}
	wsrunScopeOnce.Do(func() { wsrunScopeOK = resourceguard.DetectCapabilities().HasSystemdRun })
	return wsrunScopeOK
}

func wsrunSpawnDetached(argv, env []string, dir string) error {
	if testing.Testing() {
		return errors.New("detached spawn refused under go test")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = dir
	wsrunDetach(cmd)
	winhide.Hide(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func wsrunStartDurable(meta wsrunJobMeta, argv, env []string) (*wsrunJob, error) {
	dir, err := wsrunPrepareJobDir(meta)
	if err != nil {
		return nil, err
	}
	if err := wsrunSpawnFn(wsrunLaunchArgv(dir, meta.JobID, argv, wsrunScopeAvailable()), env, meta.ProjectDir); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	job := wsrunAdoptJob(meta, dir, true)
	return job, nil
}

func wsrunAdopt(meta wsrunJobMeta, dir string) *wsrunJob {
	return wsrunAdoptJob(meta, dir, false)
}

func wsrunAdoptJob(meta wsrunJobMeta, dir string, holdsSlot bool) *wsrunJob {
	job := &wsrunJob{
		id:          meta.JobID,
		slug:        meta.Slug,
		script:      meta.Script,
		buffer:      make([]wsrunEvent, 0, 64),
		subscribers: make(map[*wsrunSubscriber]struct{}),
		startedAt:   meta.StartedAt,
		parser:      TlibNewParser(),
		heavyGate:   meta.HeavyGate,
		durable:     true,
		dir:         dir,
	}
	wsrunPublish(job, wsrunEvent{Line: fmt.Sprintf("$ cd %s && bun run %s", meta.Slug, meta.Script)})
	wsrunMu.Lock()
	if holdsSlot {
		wsrunReleaseSlotLocked(meta.HeavyGate)
	}
	if existing, ok := wsrunJobs[meta.JobID]; ok {
		wsrunMu.Unlock()
		return existing
	}
	wsrunJobs[meta.JobID] = job
	wsrunMu.Unlock()
	go wsrunTailJob(job)
	return job
}

func wsrunLookupJob(id string) (*wsrunJob, bool) {
	wsrunMu.Lock()
	j, ok := wsrunJobs[id]
	wsrunMu.Unlock()
	if ok {
		return j, true
	}
	dir, valid := wsrunJobDirFor(id)
	if !valid || !wsrunDurableEnabled() {
		return nil, false
	}
	meta, err := wsrunReadMeta(dir, id)
	if err != nil {
		return nil, false
	}
	return wsrunAdopt(meta, dir), true
}

func wsrunJobStillRunning(dir string, meta wsrunJobMeta) bool {
	if pid := wsrunReadPid(dir); pid > 0 {
		return wsrunPidIsWrapper(dir, meta, pid)
	}
	return time.Since(time.UnixMilli(meta.StartedAt)) < wsrunPidGrace
}

func wsrunReadPid(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, wsrunPidFile))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return pid
}

func wsrunParseLogFile(path string) *TlibParser {
	p := TlibNewParser()
	f, err := os.Open(path)
	if err != nil {
		return p
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, rerr := r.ReadString('\n')
		if text := strings.TrimRight(line, "\r\n"); text != "" {
			TlibFeedParser(p, text)
		}
		if rerr != nil {
			return p
		}
	}
}

var wsrunFinalizeMu sync.Mutex

func wsrunFinalizeFromDir(dir string) (wsrunFinalizeResult, error) {
	wsrunFinalizeMu.Lock()
	defer wsrunFinalizeMu.Unlock()
	if done, ok := wsrunReadFinalized(dir); ok {
		return done, nil
	}
	meta, err := wsrunReadMeta(dir, filepath.Base(dir))
	if err != nil {
		return wsrunFinalizeResult{}, err
	}
	raw, readErr := os.ReadFile(filepath.Join(dir, wsrunExitFile))
	if readErr != nil && wsrunJobStillRunning(dir, meta) {
		return wsrunFinalizeResult{State: wsrunStateRunning}, nil
	}
	code, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if readErr != nil || convErr != nil {
		return wsrunMarkFinalized(dir, wsrunFinalizeResult{State: wsrunStateLost})
	}
	end := wsrunRunEndTime(dir)
	res := wsrunReportExit(dir, meta, code, end)
	res.At = end.UnixMilli()
	return wsrunMarkFinalized(dir, res)
}

func wsrunRunEndTime(dir string) time.Time {
	for _, name := range []string{wsrunExitFile, wsrunLogFile} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
			if t := st.ModTime(); !t.IsZero() && !t.After(time.Now()) {
				return t
			}
		}
	}
	return time.Now()
}

func wsrunReadFinalized(dir string) (wsrunFinalizeResult, bool) {
	var done wsrunFinalizeResult
	b, err := os.ReadFile(filepath.Join(dir, wsrunFinalizedFile))
	if err != nil || json.Unmarshal(b, &done) != nil || done.State == "" {
		return wsrunFinalizeResult{}, false
	}
	done.Already = true
	return done, true
}

func wsrunLogHead(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, wsrunGateHeadBytes))
	return string(b)
}

func wsrunReportExit(dir string, meta wsrunJobMeta, code int, end time.Time) wsrunFinalizeResult {
	if neverRan, _ := wsrunGateNeverRan(meta.HeavyGate, code, wsrunLogHead(filepath.Join(dir, wsrunLogFile))); neverRan {
		return wsrunFinalizeResult{State: wsrunStateRefused, ExitCode: &code}
	}
	parser := wsrunParseLogFile(filepath.Join(dir, wsrunLogFile))
	exercised, earned := wsrunWriteTestReportEarned(meta.ProjectDir, meta.Slug, meta.Script, parser, code, end)
	wsrunWriteTestSentinelsEarned(meta.ProjectDir, meta.Script, code == 0, exercised, end, earned)
	return wsrunFinalizeResult{State: wsrunStateDone, ExitCode: &code}
}

func wsrunMarkFinalized(dir string, res wsrunFinalizeResult) (wsrunFinalizeResult, error) {
	if res.At == 0 {
		res.At = time.Now().UnixMilli()
	}
	b, err := json.Marshal(res)
	if err != nil {
		return res, err
	}
	return res, wsrunWriteFileAtomic(filepath.Join(dir, wsrunFinalizedFile), b)
}

type wsrunTailState struct {
	off     int64
	partial string
}

func (t *wsrunTailState) drain(job *wsrunJob, flush bool) {
	for t.step(job) > 0 {
	}
	if flush && t.partial != "" {
		wsrunPublishLogLine(job, t.partial)
		t.partial = ""
	}
}

func (t *wsrunTailState) step(job *wsrunJob) int {
	chunk := wsrunReadLogChunk(filepath.Join(job.dir, wsrunLogFile), t.off)
	t.off += int64(len(chunk))
	t.partial += string(chunk)
	t.emitLines(job)
	return len(chunk)
}

func (t *wsrunTailState) emitLines(job *wsrunJob) {
	for {
		i := strings.IndexByte(t.partial, '\n')
		if i < 0 {
			break
		}
		wsrunPublishLogLine(job, t.partial[:i])
		t.partial = t.partial[i+1:]
	}
	if len(t.partial) > wsrunTailMaxPartial {
		wsrunPublishLogLine(job, t.partial)
		t.partial = ""
	}
}

func wsrunReadLogChunk(path string, off int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, wsrunTailChunk))
	return b
}

func wsrunPublishLogLine(job *wsrunJob, line string) {
	text := strings.TrimRight(line, "\r")
	if text == "" {
		return
	}
	wsrunPublish(job, wsrunEvent{Line: text})
	wsrunAnnounceQueued(job, text)
}

func wsrunTailJob(job *wsrunJob) {
	var tail wsrunTailState
	for {
		tail.drain(job, false)
		res, err := wsrunFinalizeFromDir(job.dir)
		if err == nil && res.State == wsrunStateRunning {
			time.Sleep(wsrunTailPoll)
			continue
		}
		if err != nil {
			res = wsrunFinalizeResult{State: wsrunStateLost}
		}
		tail.drain(job, true)
		switch res.State {
		case wsrunStateRefused:
			_, reason := wsrunGateNeverRan(job.heavyGate, *res.ExitCode, wsrunLogHead(filepath.Join(job.dir, wsrunLogFile)))
			wsrunPublish(job, wsrunEvent{Line: reason})
		case wsrunStateLost:
			wsrunPublish(job, wsrunEvent{Line: "lost: the job process ended without an exit code; no report was written"})
		}
		wsrunCompleteJob(job, res.ExitCode)
		return
	}
}

var wsrunKillPidGroupFn = wsrunKillPidGroup

func wsrunJobEnded(job *wsrunJob) bool {
	job.mu.Lock()
	done := job.done
	job.mu.Unlock()
	return done ||
		wsrunFileExists(filepath.Join(job.dir, wsrunFinalizedFile)) ||
		wsrunFileExists(filepath.Join(job.dir, wsrunExitFile))
}

var wsrunKillGraceWG sync.WaitGroup

func wsrunCancelDurable(job *wsrunJob) {
	if wsrunJobEnded(job) {
		return
	}
	meta, err := wsrunReadMeta(job.dir, job.id)
	if err != nil {
		return
	}
	pid := wsrunReadPid(job.dir)
	if !wsrunPidIsWrapper(job.dir, meta, pid) {
		_, _ = wsrunFinalizeFromDir(job.dir)
		return
	}
	wsrunKillPidGroupFn(pid, syscall.SIGTERM)
	wsrunKillGraceWG.Add(1)
	go func() {
		defer wsrunKillGraceWG.Done()
		time.Sleep(wsrunCancelKillGrace)
		if !wsrunJobEnded(job) && wsrunPidIsWrapper(job.dir, meta, pid) {
			wsrunKillPidGroupFn(pid, syscall.SIGKILL)
		}
	}()
}

func wsrunRecoverJobs() {
	if !wsrunDurableEnabled() {
		return
	}
	entries, err := os.ReadDir(wsrunRunsDirFn())
	if err != nil {
		return
	}
	for _, e := range entries {
		dir, ok := wsrunJobDirFor(e.Name())
		if !ok || !e.IsDir() || wsrunFileExists(filepath.Join(dir, wsrunFinalizedFile)) {
			continue
		}
		if meta, merr := wsrunReadMeta(dir, e.Name()); merr == nil {
			wsrunAdopt(meta, dir)
		}
	}
	wsrunPruneJobDirs()
}

func wsrunPruneJobDirs() {
	runs := wsrunRunsDirFn()
	entries, err := os.ReadDir(runs)
	if err != nil {
		return
	}
	type fin struct {
		dir string
		at  time.Time
	}
	var finals []fin
	for _, e := range entries {
		dir, ok := wsrunJobDirFor(e.Name())
		if !ok || !e.IsDir() {
			continue
		}
		fi, serr := os.Stat(filepath.Join(dir, wsrunFinalizedFile))
		if serr != nil {
			continue
		}
		wsrunMu.Lock()
		_, live := wsrunJobs[e.Name()]
		wsrunMu.Unlock()
		if !live {
			finals = append(finals, fin{dir, fi.ModTime()})
		}
	}
	sort.Slice(finals, func(i, j int) bool { return finals[i].at.After(finals[j].at) })
	for i := wsrunMaxFinalizedDirs; i < len(finals); i++ {
		_ = os.RemoveAll(finals[i].dir)
	}
}
