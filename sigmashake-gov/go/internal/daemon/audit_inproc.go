package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	inprocAuditChannelCap = 512

	inprocAuditRotateInterval = 60 * time.Second

	auditLossLogEvery = 512
)

type inprocAuditWriter struct {
	database *db.DB
	writeCh  chan engine.AuditEntry
	done     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	dropped       atomic.Int64
	persistFailed atomic.Int64
	logf          func(format string, args ...any)
}

func (w *inprocAuditWriter) AuditCounters() (dropped, persistFailed int64) {
	return w.dropped.Load(), w.persistFailed.Load()
}

func (w *inprocAuditWriter) logLoss(n int64, format string, args ...any) {
	if n != 1 && n%auditLossLogEvery != 0 {
		return
	}
	if w.logf != nil {
		w.logf(format, args...)
		return
	}
	fmt.Fprintf(os.Stderr, format, args...)
}

func newInprocAuditWriter(database *db.DB) *inprocAuditWriter {
	w := &inprocAuditWriter{
		database: database,
		writeCh:  make(chan engine.AuditEntry, inprocAuditChannelCap),
		done:     make(chan struct{}),
	}
	w.wg.Add(1)
	go w.drain()
	return w
}

func (w *inprocAuditWriter) Write(e engine.AuditEntry) {
	select {
	case <-w.done:
		return
	default:
	}
	select {
	case w.writeCh <- e:
	default:
		n := w.dropped.Add(1)
		w.logLoss(n, "ssg: audit queue full: row dropped (tool=%s decision=%s, %d dropped since start)\n",
			e.Tool, e.Decision, n)
	}
}

func (w *inprocAuditWriter) Shutdown() {
	w.stopOnce.Do(func() {
		close(w.done)
		w.wg.Wait()
	})
}

func (w *inprocAuditWriter) drain() {
	defer w.wg.Done()
	ticker := time.NewTicker(inprocAuditRotateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.done:
			w.drainRemaining()
			return
		case e := <-w.writeCh:
			w.persist(e)
		case <-ticker.C:
			if err := w.database.RotateAuditLog(context.Background()); err != nil {
				fmt.Fprintf(os.Stderr, "ssg: audit rotate failed: %v\n", err)
			}
		}
	}
}

func (w *inprocAuditWriter) drainRemaining() {
	for {
		select {
		case e := <-w.writeCh:
			w.persist(e)
		default:
			return
		}
	}
}

const lineDeltaMaxCount = 1_000_000

type lineDeltaEditPair struct {
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func countLineDelta(tool string, input json.RawMessage) (added, removed int, ok bool) {
	defer func() {
		if recover() != nil {
			added, removed, ok = 0, 0, false
		}
	}()

	switch tool {
	case "Edit":
		return lineDeltaEdit(input)
	case "MultiEdit":
		return lineDeltaMultiEdit(input)
	case "Write":
		return lineDeltaWrite(input)
	case "NotebookEdit":
		return lineDeltaNotebook(input)
	default:
		return 0, 0, false
	}
}

func lineDeltaEdit(input json.RawMessage) (added, removed int, ok bool) {
	var inp lineDeltaEditPair
	if err := json.Unmarshal(input, &inp); err != nil {
		return 0, 0, false
	}
	return lineDeltaCap(lineCount(inp.NewString)), lineDeltaCap(lineCount(inp.OldString)), true
}

func lineDeltaMultiEdit(input json.RawMessage) (added, removed int, ok bool) {
	var inp struct {
		Edits []lineDeltaEditPair `json:"edits"`
	}
	if err := json.Unmarshal(input, &inp); err != nil {
		return 0, 0, false
	}
	for _, e := range inp.Edits {
		added += lineCount(e.NewString)
		removed += lineCount(e.OldString)
	}
	return lineDeltaCap(added), lineDeltaCap(removed), true
}

func lineDeltaWrite(input json.RawMessage) (added, removed int, ok bool) {
	var inp struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(input, &inp); err != nil {
		return 0, 0, false
	}
	return lineDeltaCap(lineCount(inp.Content)), 0, true
}

func lineDeltaNotebook(input json.RawMessage) (added, removed int, ok bool) {
	var inp struct {
		NewSource string `json:"new_source"`
	}
	if err := json.Unmarshal(input, &inp); err != nil {
		return 0, 0, false
	}
	return lineDeltaCap(lineCount(inp.NewSource)), 0, true
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func lineDeltaCap(n int) int {
	if n < 0 {
		return 0
	}
	if n > lineDeltaMaxCount {
		return lineDeltaMaxCount
	}
	return n
}

func (w *inprocAuditWriter) persist(e engine.AuditEntry) {
	if w.database == nil {
		return
	}
	entry := buildDBAuditEntry(e)
	if err := w.database.LogAudit(context.Background(), entry); err != nil {
		n := w.persistFailed.Add(1)
		w.logLoss(n, "ssg: audit persist failed (tool=%s decision=%s, %d failed since start): %v\n",
			entry.Tool, entry.Decision, n, err)
	}
}

var errAuditWriterClosed = errors.New("audit writer is shut down")

func (w *inprocAuditWriter) Persist(e engine.AuditEntry) error {
	if w.database == nil {
		return errors.New("audit writer has no database")
	}
	select {
	case <-w.done:
		return errAuditWriterClosed
	default:
	}
	if e.YieldToID != "" {
		exists, err := w.database.AuditRowExists(context.Background(), e.YieldToID)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
	}
	return w.database.LogAuditOnce(context.Background(), buildDBAuditEntry(e))
}

const (
	auditTsMaxAheadSecs  = 5 * 60
	auditTsMaxBehindSecs = 30 * 24 * 60 * 60
)

func clampAuditTs(ts, now int64) int64 {
	if ts <= 0 || ts > now+auditTsMaxAheadSecs || ts < now-auditTsMaxBehindSecs {
		return now
	}
	return ts
}

func buildDBAuditEntry(e engine.AuditEntry) db.AuditEntry {
	input := string(e.Input)
	if input == "" {
		input = "{}"
	}
	id := e.ID
	if id == "" {
		id = newAuditID()
	}
	ts := clampAuditTs(e.Ts, time.Now().Unix())
	entry := db.AuditEntry{
		ID:            id,
		Tool:          e.Tool,
		Input:         input,
		Decision:      e.Decision,
		Timestamp:     ts,
		InputPrepared: e.InputPrepared,
	}
	applyAuditOptionals(&entry, e)
	sessionFromEnv := applyAuditSession(&entry, e)
	if origin := wire.AdapterOrigin(e.Adapter); origin != "" && !sessionFromEnv {
		entry.AdapterOrigin = &origin
	}
	if u := e.UserID; u != "" {
		entry.UserID = &u
	} else if env := os.Getenv("SSG_USER_ID"); env != "" {
		entry.UserID = &env
	}
	if ip := os.Getenv("SSG_CLIENT_IP"); ip != "" {
		entry.ClientIP = &ip
	}
	if added, removed, ok := countLineDelta(e.Tool, e.Input); ok {
		a, r := int64(added), int64(removed)
		entry.LinesAdded = &a
		entry.LinesRemoved = &r
	}
	return entry
}

func applyAuditSession(entry *db.AuditEntry, e engine.AuditEntry) (fromEnv bool) {
	if s := e.SessionID; s != "" {
		entry.SessionID = &s
	} else if env := os.Getenv("SSG_SESSION_ID"); env != "" {
		entry.SessionID = &env
		fromEnv = true
	}
	return fromEnv
}

func applyAuditOptionals(entry *db.AuditEntry, e engine.AuditEntry) {
	if e.Source != "" {
		src := e.Source
		entry.Source = &src
	}
	if e.RuleID != "" {
		rid := e.RuleID
		entry.RuleID = &rid
	}
	if e.DurationNs != 0 {
		dn := e.DurationNs
		entry.DurationNS = &dn
	}
	if e.Client != "" {
		c := e.Client
		entry.Client = &c
	}
	if e.Reason != "" {
		r := e.Reason
		entry.Reason = &r
	}
}

func newAuditID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fb-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[0:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" +
		hex.EncodeToString(b[10:16])
}
