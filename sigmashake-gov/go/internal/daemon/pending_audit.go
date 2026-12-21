package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type auditPersister interface {
	Persist(e engine.AuditEntry) error
}

var pendingTailSettle = 20 * time.Millisecond

var pendingRedrainInterval = 60 * time.Second

func (d *Daemon) startPendingRedrain() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(pendingRedrainInterval)
		defer t.Stop()
		for range t.C {
			if d.stopOnce.Load() {
				return
			}
			if _, ok := d.audit.(auditPersister); !ok {
				continue
			}
			d.drainPendingAudit()
		}
	}()
	return done
}

var pendingDrainHook = func() {}

type pendingDrainResult struct {
	Persisted int
	Malformed int
	Kept      int
}

func pendingDrainingGlob(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	return filepath.Join(filepath.Dir(path), base+".draining.*.jsonl")
}

func (d *Daemon) drainPendingAudit() pendingDrainResult {
	var res pendingDrainResult
	if !d.pendingDraining.CompareAndSwap(false, true) {
		return res
	}
	defer d.pendingDraining.Store(false)
	pendingDrainHook()
	path := config.PendingAuditPath()
	persister := d.pendingPersisterOrKeep(path)
	if persister == nil {
		return res
	}

	var pendingRes, spoolRes pendingDrainResult
	if !d.drainSpoolFiles(path, false, persister, &pendingRes) {
		d.drainSpoolFiles(config.HookAuditSpoolPath(), true, persister, &spoolRes)
	}
	pendingLogDrain(pendingRes, path, false)
	pendingLogDrain(spoolRes, config.HookAuditSpoolPath(), true)
	res.Persisted = pendingRes.Persisted + spoolRes.Persisted
	res.Malformed = pendingRes.Malformed + spoolRes.Malformed
	res.Kept = pendingRes.Kept + spoolRes.Kept
	return res
}

func (d *Daemon) drainSpoolFiles(path string, local bool, persister auditPersister, res *pendingDrainResult) (stopped bool) {
	pendingTakeLiveFile(path)

	files, _ := filepath.Glob(pendingDrainingGlob(path))
	sort.Strings(files)
	for _, f := range files {
		if d.drainSpoolFile(f, path, local, persister, res) {
			return true
		}
	}
	return false
}

func (d *Daemon) pendingPersisterOrKeep(path string) auditPersister {
	var persister auditPersister
	if d.audit != nil {
		persister, _ = d.audit.(auditPersister)
	}
	if persister == nil {
		if _, err := os.Stat(path); err == nil {
			fmt.Fprintf(os.Stderr, "daemon: pending audit not replayed: no audit writer; %s is kept\n", path)
		}
	}
	return persister
}

func pendingTakeLiveFile(path string) {
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		target := fmt.Sprintf("%s.draining.%d.jsonl", strings.TrimSuffix(path, ".jsonl"), os.Getpid())
		for n := 1; ; n++ {
			if _, err := os.Lstat(target); os.IsNotExist(err) {
				break
			}
			target = fmt.Sprintf("%s.draining.%d-%d.jsonl", strings.TrimSuffix(path, ".jsonl"), os.Getpid(), n)
		}
		if err := os.Rename(path, target); err != nil {
			fmt.Fprintf(os.Stderr, "daemon: pending audit not drained: rename %s: %v\n", path, err)
		}
	}
}

func pendingLogDrain(res pendingDrainResult, path string, spool bool) {
	if spool {
		if res.Malformed > 0 {
			fmt.Fprintf(os.Stderr, "daemon: hook audit spool drain dropped %d malformed line(s) from %s\n", res.Malformed, path)
		}
		if res.Kept > 0 {
			fmt.Fprintf(os.Stderr, "daemon: hook audit spool drain kept %d row(s) in %s for the next drain\n", res.Kept, path)
		}
		if res.Persisted > 0 {
			fmt.Fprintf(os.Stderr, "daemon: drained %d audit row(s) from the hook audit spool %s\n", res.Persisted, path)
		}
		return
	}
	if res.Malformed > 0 {
		fmt.Fprintf(os.Stderr, "daemon: pending audit drain dropped %d malformed line(s)\n", res.Malformed)
	}
	if res.Kept > 0 {
		fmt.Fprintf(os.Stderr, "daemon: pending audit drain kept %d fail-open row(s) in %s for the next drain\n", res.Kept, path)
	}
	if res.Persisted > 0 {
		fmt.Fprintf(os.Stderr, "daemon: drained %d fail-open audit row(s) from the pending file\n", res.Persisted)
	}
}

type pendingLine struct {
	ID     json.RawMessage `json:"id"`
	Ts     json.RawMessage `json:"ts"`
	Tool   string          `json:"tool"`
	Input  json.RawMessage `json:"input"`
	Client json.RawMessage `json:"client"`
}

func pendingString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func pendingTs(raw json.RawMessage) int64 {
	var f float64
	if len(raw) == 0 || json.Unmarshal(raw, &f) != nil || !(f > 0) {
		return 0
	}
	if f >= 1<<62 {
		return 1 << 62
	}
	return int64(f)
}

func pendingIDShape(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !pendingIDByteOK(i, id[i]) {
			return false
		}
	}
	return true
}

func pendingIDByteOK(i int, c byte) bool {
	switch i {
	case 8, 13, 18, 23:
		return c == '-'
	}
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func (d *Daemon) drainOneFile(file, livePath string, p auditPersister, res *pendingDrainResult) (stopped bool) {
	return d.drainSpoolFile(file, livePath, false, p, res)
}

func (d *Daemon) drainSpoolFile(file, livePath string, local bool, p auditPersister, res *pendingDrainResult) (stopped bool) {
	fd := &pendingFileDrain{d: d, file: file, p: p, res: res, local: local}
	if ret, ended := fd.replayPasses(); ended {
		return ret
	}
	kept := fd.kept
	if len(kept) > 0 {
		if err := appendPendingLines(livePath, kept); err != nil {
			fmt.Fprintf(os.Stderr, "daemon: pending audit: could not append %d row(s) back to %s: %v (%s is kept)\n", len(kept), livePath, err, file)
			res.Kept += len(kept)
			return true
		}
		res.Kept += len(kept)
	}
	if err := os.Remove(file); err != nil {
		fmt.Fprintf(os.Stderr, "daemon: pending audit: remove %s: %v\n", file, err)
	}
	return fd.stopped
}

type pendingFileDrain struct {
	d       *Daemon
	file    string
	p       auditPersister
	res     *pendingDrainResult
	kept    [][]byte
	stopped bool
	local   bool
}

func (fd *pendingFileDrain) replayPasses() (ret, ended bool) {
	offset := 0
	settled := false
	for {
		data, err := os.ReadFile(fd.file)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(os.Stderr, "daemon: pending audit: %s vanished during the drain: another drainer owns it; %d unpersisted row(s) of this pass stay with that drainer\n", fd.file, len(fd.kept))
				return fd.stopped, true
			}
			fmt.Fprintf(os.Stderr, "daemon: pending audit: read %s: %v (the file is kept, with %d unpersisted row(s) of this pass)\n", fd.file, err, len(fd.kept))
			return true, true
		}
		offset = fd.replayLines(data, offset)
		fi, serr := os.Stat(fd.file)
		if serr == nil && fi.Size() > int64(len(data)) {
			continue
		}
		if offset < len(data) {
			if !settled {
				settled = true
				time.Sleep(pendingTailSettle)
				continue
			}
			tail := bytes.TrimSpace(data[offset:])
			fd.stopped = fd.d.replayLine(tail, fd.p, fd.res, &fd.kept, fd.stopped, fd.local)
		}
		break
	}
	return fd.stopped, false
}

func (fd *pendingFileDrain) replayLines(data []byte, offset int) int {
	for offset < len(data) {
		nl := bytes.IndexByte(data[offset:], '\n')
		if nl < 0 {
			break
		}
		line := bytes.TrimSpace(data[offset : offset+nl])
		offset += nl + 1
		fd.stopped = fd.d.replayLine(line, fd.p, fd.res, &fd.kept, fd.stopped, fd.local)
	}
	return offset
}

func (d *Daemon) replayLine(line []byte, p auditPersister, res *pendingDrainResult, kept *[][]byte, stopped bool, local bool) bool {
	if len(line) == 0 {
		return stopped
	}
	entry, ok := pendingEntryOf(line, local)
	if !ok {
		res.Malformed++
		return stopped
	}
	if stopped {
		*kept = append(*kept, append([]byte(nil), line...))
		return true
	}
	if err := p.Persist(entry); err != nil {
		fmt.Fprintf(os.Stderr, "daemon: pending audit: persist failed (tool=%s): %v; the row and the later rows are kept\n", entry.Tool, err)
		*kept = append(*kept, append([]byte(nil), line...))
		return true
	}
	res.Persisted++
	return false
}

func pendingEntryOf(line []byte, local bool) (engine.AuditEntry, bool) {
	if local {
		return hookSpoolEntryOf(line)
	}
	var e pendingLine
	if json.Unmarshal(line, &e) != nil || e.Tool == "" {
		return engine.AuditEntry{}, false
	}
	id := pendingString(e.ID)
	if !pendingIDShape(id) {
		id = ""
	}
	return engine.AuditEntry{
		ID:       id,
		Ts:       pendingTs(e.Ts),
		Tool:     e.Tool,
		Input:    e.Input,
		Decision: wire.Allow,
		Source:   "fail-open",
		Client:   pendingString(e.Client),
	}, true
}

func appendPendingLines(path string, lines [][]byte) error {
	var buf bytes.Buffer
	for _, l := range lines {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
