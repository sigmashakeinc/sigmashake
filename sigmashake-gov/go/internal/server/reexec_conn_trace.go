package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const reexecConnTraceFile = "reexec-conn-trace.jsonl"

var (
	reexecConnTraceNow      = time.Now
	reexecConnTraceWindow   = 3 * time.Second
	reexecConnTraceMaxReqs  = 200
	reexecConnTraceKeep     = 20
	reexecConnTraceMaxBytes = 1 << 20
)

var connTraceFileMu sync.Mutex

type connTraceRow struct { //goperf:ignore GP001 wire key order
	TS      string   `json:"ts"`
	Kind    string   `json:"kind"`
	BootID  string   `json:"boot_id"`
	ExecMS  int64    `json:"exec_start_ms"`
	Seq     int      `json:"seq"`
	Accept  *float64 `json:"accept_ms,omitempty"`
	Start   float64  `json:"start_ms"`
	Hdr     *float64 `json:"hdr_ms,omitempty"`
	Wait    *float64 `json:"wait_ms,omitempty"`
	Done    *float64 `json:"done_ms,omitempty"`
	Status  int      `json:"status"`
	Upgrade bool     `json:"upgrade"`
	Class   string   `json:"class"`
	Remote  string   `json:"remote"`
	HdrSrc  string   `json:"hdr_src,omitempty"`
	Pending bool     `json:"pending,omitempty"`
}

type connTraceSlow struct {
	Class   string  `json:"class"`
	Start   float64 `json:"start_ms"`
	Hdr     float64 `json:"hdr_ms"`
	Wait    float64 `json:"wait_ms"`
	Pending bool    `json:"pending,omitempty"`
}

type connTraceSummary struct {
	TS        string         `json:"ts"`
	Kind      string         `json:"kind"`
	BootID    string         `json:"boot_id"`
	ExecMS    int64          `json:"exec_start_ms"`
	ReadyMS   float64        `json:"ready_ms"`
	N         int            `json:"n"`
	Upgrades  int            `json:"upgrades"`
	Truncated bool           `json:"truncated"`
	Slowest   *connTraceSlow `json:"slowest_upgrade,omitempty"`
}

type connTraceWindow struct {
	bootID    string
	path      string
	rows      []*connTraceRow
	beginNS   int64
	readyNS   int64
	deadline  int64
	reqs      atomic.Int64
	timer     *time.Timer
	truncated atomic.Bool
	mu        sync.Mutex
	closed    bool
}

type reexecConnTrace struct {
	win    atomic.Pointer[connTraceWindow]
	doneMu sync.Mutex
	done   chan struct{}
}

func (t *reexecConnTrace) open(beginNS int64, bootID string, ready time.Time) {
	if beginNS <= 0 {
		return
	}
	t.openAt(filepath.Join(config.Dir(), reexecConnTraceFile), beginNS, bootID, ready)
}

func (t *reexecConnTrace) openAt(path string, beginNS int64, bootID string, ready time.Time) {
	if beginNS <= 0 {
		return
	}
	w := &connTraceWindow{
		bootID:   bootID,
		beginNS:  beginNS,
		readyNS:  ready.UnixNano(),
		deadline: ready.Add(reexecConnTraceWindow).UnixNano(),
		path:     path,
	}
	t.doneMu.Lock()
	t.done = make(chan struct{})
	t.doneMu.Unlock()
	t.win.Store(w)
	w.mu.Lock()
	w.timer = time.AfterFunc(reexecConnTraceWindow, func() { t.closeWindow(w) })
	w.mu.Unlock()
}

func (t *reexecConnTrace) closeNow(wait time.Duration) {
	if w := t.win.Load(); w != nil {
		t.closeWindow(w)
	}
	t.doneMu.Lock()
	d := t.done
	t.doneMu.Unlock()
	if d == nil {
		return
	}
	tm := time.NewTimer(wait)
	defer tm.Stop()
	select {
	case <-d:
	case <-tm.C:
	}
}

func (t *reexecConnTrace) closeWindow(w *connTraceWindow) {
	if !t.win.CompareAndSwap(w, nil) {
		return
	}
	t.doneMu.Lock()
	d := t.done
	t.doneMu.Unlock()
	go func() {
		w.finish(reexecConnTraceNow())
		if d != nil {
			close(d)
		}
	}()
}

func (t *reexecConnTrace) wrap(next http.Handler, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		win := t.win.Load()
		if win == nil {
			next.ServeHTTP(w, req)
			return
		}
		t.serveTraced(win, next, mux, w, req)
	})
}

func (t *reexecConnTrace) serveTraced(win *connTraceWindow, next http.Handler, mux *http.ServeMux, w http.ResponseWriter, req *http.Request) {
	now := reexecConnTraceNow()
	if now.UnixNano() >= win.deadline {
		t.closeWindow(win)
		next.ServeHTTP(w, req)
		return
	}
	if win.reqs.Add(1) > int64(reexecConnTraceMaxReqs) {
		win.truncated.Store(true)
		next.ServeHTTP(w, req)
		return
	}
	row := &connTraceRow{
		TS:      now.UTC().Format(time.RFC3339Nano),
		Kind:    "req",
		BootID:  win.bootID,
		ExecMS:  win.beginNS / int64(time.Millisecond),
		Start:   win.ms(now.UnixNano()),
		Upgrade: req.Header.Get("Upgrade") != "",
		Class:   connTraceClass(mux, req),
		Remote:  connTraceRemote(req.RemoteAddr),
		Pending: true,
	}
	if at, ok := connAcceptTime(req.Context()); ok {
		a := win.ms(at.UnixNano())
		row.Accept = &a
	}
	if !win.add(row) {
		next.ServeHTTP(w, req)
		return
	}
	tw := &connTraceWriter{ResponseWriter: w, win: win, row: row}
	defer tw.end()
	next.ServeHTTP(tw, req)
}

func (w *connTraceWindow) ms(ns int64) float64 {
	d := float64(ns-w.beginNS) / float64(time.Millisecond)
	if d < 0 {
		d = 0
	}
	return math.Round(d*10) / 10
}

func (w *connTraceWindow) add(row *connTraceRow) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	row.Seq = len(w.rows) + 1
	w.rows = append(w.rows, row)
	return true
}

type connTraceWriter struct {
	http.ResponseWriter
	win *connTraceWindow
	row *connTraceRow
	hdr atomic.Bool
}

func (w *connTraceWriter) header(code int, src string) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		return
	}
	if !w.hdr.CompareAndSwap(false, true) {
		return
	}
	ns := reexecConnTraceNow().UnixNano()
	sse := false
	if src == "write" {
		sse = strings.HasPrefix(w.ResponseWriter.Header().Get("Content-Type"), "text/event-stream")
	}
	w.win.mu.Lock()
	defer w.win.mu.Unlock()
	if w.win.closed {
		return
	}
	h := w.win.ms(ns)
	w.row.Hdr, w.row.HdrSrc, w.row.Status, w.row.Pending = &h, src, code, false
	wait := math.Round((h-w.row.Start)*10) / 10
	w.row.Wait = &wait
	if sse {
		w.row.Class = "sse:" + stripMethod(w.row.Class)
	}
}

func (w *connTraceWriter) WriteHeader(code int) {
	w.header(code, "write")
	w.ResponseWriter.WriteHeader(code)
}

func (w *connTraceWriter) Write(b []byte) (int, error) {
	w.header(http.StatusOK, "write")
	return w.ResponseWriter.Write(b)
}

func (w *connTraceWriter) Flush() {
	w.header(http.StatusOK, "write")
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *connTraceWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, brw, err := hj.Hijack()
	if err == nil {
		code := 0
		if w.row.Upgrade {
			code = http.StatusSwitchingProtocols
		}
		w.header(code, "hijack")
	}
	return conn, brw, err
}

func (w *connTraceWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *connTraceWriter) end() {
	if !w.hdr.Load() {
		w.header(http.StatusOK, "end")
	}
	ns := reexecConnTraceNow().UnixNano()
	w.win.mu.Lock()
	defer w.win.mu.Unlock()
	if w.win.closed || w.row.HdrSrc == "hijack" {
		return
	}
	d := w.win.ms(ns)
	w.row.Done = &d
}

func (w *connTraceWindow) finish(now time.Time) {
	w.mu.Lock()
	w.closed = true
	if w.timer != nil {
		w.timer.Stop()
	}
	rows := append([]*connTraceRow(nil), w.rows...)
	w.mu.Unlock()
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Start < rows[j].Start })

	endMS := w.ms(now.UnixNano())
	sum := connTraceSummary{
		TS:        now.UTC().Format(time.RFC3339Nano),
		Kind:      "summary",
		BootID:    w.bootID,
		ExecMS:    w.beginNS / int64(time.Millisecond),
		ReadyMS:   w.ms(w.readyNS),
		N:         len(rows),
		Truncated: w.truncated.Load(),
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if r.Upgrade {
			sum.Upgrades++
			var cand connTraceSlow
			if r.Hdr != nil {
				cand = connTraceSlow{Class: r.Class, Start: r.Start, Hdr: *r.Hdr, Wait: *r.Wait}
			} else {
				cand = connTraceSlow{Class: r.Class, Start: r.Start, Hdr: endMS, Wait: math.Round((endMS-r.Start)*10) / 10, Pending: true}
			}
			if sum.Slowest == nil || cand.Wait > sum.Slowest.Wait {
				c := cand
				sum.Slowest = &c
			}
		}
		_ = enc.Encode(r)
	}
	_ = enc.Encode(sum)
	writeConnTraceBlock(w.path, buf.Bytes())
}

func writeConnTraceBlock(path string, block []byte) {
	connTraceFileMu.Lock()
	defer connTraceFileMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	blocks := append(splitConnTraceBlocks(readConnTraceFile(path)), block)
	drop := connTraceDropCount(blocks)
	if drop == 0 {
		appendConnTraceBlock(path, block)
		return
	}
	replaceConnTraceBlocks(path, blocks[drop:])
}

func readConnTraceFile(path string) []byte {
	var old []byte
	if fi, err := os.Stat(path); err == nil && fi.Size() <= 8*int64(reexecConnTraceMaxBytes) {
		old, _ = os.ReadFile(path)
	}
	return old
}

func connTraceDropCount(blocks [][]byte) int {
	total := 0
	for _, b := range blocks {
		total += len(b)
	}
	drop := 0
	for (len(blocks)-drop > reexecConnTraceKeep || total > reexecConnTraceMaxBytes) && len(blocks)-drop > 1 {
		total -= len(blocks[drop])
		drop++
	}
	return drop
}

func appendConnTraceBlock(path string, block []byte) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(block)
	_ = f.Close()
}

func replaceConnTraceBlocks(path string, blocks [][]byte) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, bytes.Join(blocks, nil), 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

func splitConnTraceBlocks(data []byte) [][]byte {
	var blocks [][]byte
	start := 0
	for i := 0; i < len(data); {
		j := bytes.IndexByte(data[i:], '\n')
		if j < 0 {
			break
		}
		end := i + j + 1
		if bytes.Contains(data[i:end], []byte(`"kind":"summary"`)) {
			blocks = append(blocks, data[start:end])
			start = end
		}
		i = end
	}
	if start < len(data) {
		blocks = append(blocks, data[start:])
	}
	return blocks
}

func connTraceRemote(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return "loopback"
	}
	return "remote"
}

var connTraceWords = map[string]bool{
	"api": true, "ws": true, "wss": true, "plugins": true, "plugin": true, "terminal": true,
	"connect": true, "sessions": true, "events": true, "stream": true, "inspector": true,
	"voice": true, "talk": true, "health": true, "readyz": true,
	"livez": true, "assets": true, "static": true, "proxy": true, "sse": true,
	"settings": true, "audit": true, "dashboard": true, "state": true, "status": true,
}

const connTraceMaxSegs = 5

func connTraceClass(mux *http.ServeMux, req *http.Request) string {
	if pat := connTraceMuxPattern(mux, req); pat != "" {
		return pat
	}
	return connTraceFallbackClass(req)
}

func connTraceMuxPattern(mux *http.ServeMux, req *http.Request) string {
	if mux == nil {
		return ""
	}
	if _, pat := mux.Handler(req); pat != "" && !strings.HasSuffix(pat, "/") {
		return pat
	}
	return ""
}

func connTraceFallbackClass(req *http.Request) string {
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	path := ""
	if req.URL != nil {
		path = req.URL.Path
	}
	return method + " /" + strings.Join(connTracePathSegs(path), "/")
}

func connTracePathSegs(path string) []string {
	var segs []string
	afterPlugins := false
	for _, s := range strings.Split(path, "/") {
		if s == "" {
			continue
		}
		if len(segs) == connTraceMaxSegs {
			segs = append(segs, "*")
			break
		}
		if !afterPlugins && connTraceWords[s] {
			segs = append(segs, s)
		} else {
			segs = append(segs, ":id")
		}
		afterPlugins = s == "plugins" || s == "plugin"
	}
	return segs
}

func stripMethod(class string) string {
	if i := strings.IndexByte(class, ' '); i >= 0 {
		return class[i+1:]
	}
	return class
}
