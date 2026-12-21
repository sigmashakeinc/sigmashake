package perfprof

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

const MaxTraceBytes = 20 << 20

const (
	pidServe      = 1
	tidGoCPU      = 1
	tidHTTP       = 2
	tidMain       = 1
	tidNetwork    = 2
	firstClientID = 2
)

type metaEvent struct {
	Ph   string         `json:"ph"`
	Name string         `json:"name"`
	Pid  int            `json:"pid"`
	Tid  int            `json:"tid,omitempty"`
	Ts   int64          `json:"ts"`
	Args map[string]any `json:"args"`
}

type spanEvent struct {
	Ph   string `json:"ph"`
	Name string `json:"name"`
	Cat  string `json:"cat"`
	Pid  int    `json:"pid"`
	Tid  int    `json:"tid"`
	Ts   int64  `json:"ts"`
	Dur  int64  `json:"dur"`
	Args any    `json:"args"`
}

type profileEvent struct {
	Ph   string `json:"ph"`
	Name string `json:"name"`
	Pid  int    `json:"pid"`
	Tid  int    `json:"tid"`
	Ts   int64  `json:"ts"`
	ID   string `json:"id"`
	Args any    `json:"args"`
}

type dataArgs struct {
	Data any `json:"data"`
}

type httpData struct {
	Status int   `json:"status"`
	Bytes  int64 `json:"bytes"`
}

type callFrame struct {
	FunctionName string `json:"functionName"`
	URL          string `json:"url"`
	LineNumber   int    `json:"lineNumber"`
	ColumnNumber int    `json:"columnNumber"`
}

type cpuProfileNode struct {
	ID        int       `json:"id"`
	Parent    int       `json:"parent,omitempty"`
	CallFrame callFrame `json:"callFrame"`
}

type traceInput struct {
	ID      string
	Start   time.Time
	Spans   []Span
	Clients []ClientTracks
	CPU     *cpuAnalysis
	Window  time.Duration
}

var maxCPUSamples = 1 << 19

type encoder struct{ err error }

func (e *encoder) json(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil && e.err == nil {
		e.err = fmt.Errorf("perfprof: encode: %w", err)
	}
	return b
}

func fileURL(file string) string {
	if file == "" {
		return ""
	}
	if len(file) > 0 && file[0] == '/' {
		return "file://" + file
	}
	return "file:///" + file
}

func buildTrace(in traceInput) ([]byte, []string, error) {
	return buildTraceLimit(in, MaxTraceBytes)
}

type traceParts struct {
	meta, spans, clients, cpu [][]byte
}

func (t *traceParts) groups() [][][]byte {
	return [][][]byte{t.meta, t.spans, t.clients, t.cpu}
}

func (t *traceParts) size() int {
	n := 0
	for _, g := range t.groups() {
		for _, e := range g {
			n += len(e) + 1
		}
	}
	return n + 256
}

func (t *traceParts) dropOver(limit int) []string {
	drops := []struct {
		part *[][]byte
		note string
	}{
		{&t.cpu, "go cpu samples dropped: trace is over the size limit"},
		{&t.clients, "client entries dropped: trace is over the size limit"},
		{&t.spans, "request spans dropped: trace is over the size limit"},
	}
	var notes []string
	for _, d := range drops {
		if t.size() > limit && len(*d.part) > 0 {
			*d.part = nil
			notes = append(notes, d.note)
		}
	}
	return notes
}

func (t *traceParts) render(enc *encoder, id string) []byte {
	var buf bytes.Buffer
	buf.WriteString(`{"traceEvents":[`)
	first := true
	for _, g := range t.groups() {
		for _, e := range g {
			if !first {
				buf.WriteByte(',')
			}
			first = false
			buf.Write(e)
		}
	}
	buf.WriteString(`],"displayTimeUnit":"ms","otherData":`)
	buf.Write(enc.json(map[string]any{
		"ssg_profile_v": 1,
		"id":            id,
		"go_cpu_note":   "pprof keeps no sample times: the go cpu samples are spread evenly over the capture window",
	}))
	buf.WriteByte('}')
	return buf.Bytes()
}

func buildTraceLimit(in traceInput, limit int) ([]byte, []string, error) {
	var truncated []string
	enc := &encoder{}
	t := &traceParts{
		meta:    buildMetaEvents(enc, in),
		spans:   buildSpanEvents(enc, in.Spans),
		clients: buildClientEvents(enc, in),
	}
	var thinNote string
	t.cpu, thinNote = buildCPUEvents(enc, in.CPU, in.Start.UnixMicro(), in.Window.Microseconds())
	if thinNote != "" {
		truncated = append(truncated, thinNote)
	}
	truncated = append(truncated, t.dropOver(limit)...)
	out := t.render(enc, in.ID)
	if enc.err != nil {
		return nil, nil, enc.err
	}
	return out, truncated, nil
}

func nameEvent(enc *encoder, kind string, pid, tid int, name string) []byte {
	return enc.json(metaEvent{Ph: "M", Name: kind, Pid: pid, Tid: tid, Args: map[string]any{"name": name}})
}

func buildMetaEvents(enc *encoder, in traceInput) [][]byte {
	out := [][]byte{
		nameEvent(enc, "process_name", pidServe, 0, "ssg serve"),
		nameEvent(enc, "thread_name", pidServe, tidGoCPU, "go cpu"),
		nameEvent(enc, "thread_name", pidServe, tidHTTP, "http requests"),
	}
	for i, c := range in.Clients {
		pid := firstClientID + i
		out = append(out,
			nameEvent(enc, "process_name", pid, 0, "ssg spa "+c.Client),
			nameEvent(enc, "thread_name", pid, tidMain, "main thread"),
			nameEvent(enc, "thread_name", pid, tidNetwork, "network"),
		)
	}
	return out
}

func buildSpanEvents(enc *encoder, spans []Span) [][]byte {
	out := make([][]byte, 0, len(spans))
	for _, s := range spans {
		out = append(out, enc.json(spanEvent{
			Ph: "X", Name: s.Route, Cat: "http", Pid: pidServe, Tid: tidHTTP,
			Ts: s.StartUs, Dur: int64(s.Dur / time.Microsecond),
			Args: dataArgs{Data: httpData{Status: s.Status, Bytes: s.Bytes}},
		}))
	}
	return out
}

func ms2us(ms float64) int64 { return int64(ms * 1000) }

func buildClientEvents(enc *encoder, in traceInput) [][]byte {
	var out [][]byte
	for i, c := range in.Clients {
		pid := firstClientID + i
		for _, l := range c.Lag {
			//goperf:ignore GP003 the count is the lag samples of each client plus its entries, not known before the loop
			out = append(out, enc.json(spanEvent{
				Ph: "X", Name: "event loop lag", Cat: "lag", Pid: pid, Tid: tidMain,
				Ts: ms2us(l.T - l.Ms), Dur: ms2us(l.Ms),
				Args: dataArgs{Data: map[string]any{"ms": l.Ms}},
			}))
		}
		for _, e := range c.Entries {
			tid := tidMain
			data := map[string]any{}
			if e.Type == "resource" {
				tid = tidNetwork
				data["bytes"] = int64(e.Bytes)
			}
			if len(e.Scripts) > 0 {
				data["scripts"] = e.Scripts
			}
			name := e.Name
			if name == "" {
				name = e.Type
			}
			//goperf:ignore GP003 the count is the lag samples of each client plus its entries, not known before the loop
			out = append(out, enc.json(spanEvent{
				Ph: "X", Name: name, Cat: e.Type, Pid: pid, Tid: tid,
				Ts: ms2us(e.T), Dur: ms2us(e.Dur),
				Args: dataArgs{Data: data},
			}))
		}
	}
	return out
}

func cpuNodes(a *cpuAnalysis) []cpuProfileNode {
	nodes := make([]cpuProfileNode, 0, len(a.Nodes))
	for _, n := range a.Nodes {
		nodes = append(nodes, cpuProfileNode{
			ID:     n.ID,
			Parent: n.Parent,
			CallFrame: callFrame{
				FunctionName: n.Func,
				URL:          fileURL(n.File),
				LineNumber:   n.Line,
				ColumnNumber: -1,
			},
		})
	}
	return nodes
}

func thinCount(count int, total int64) int {
	if total <= int64(maxCPUSamples) {
		return count
	}
	return max(1, int(int64(count)*int64(maxCPUSamples)/total))
}

func runCounts(a *cpuAnalysis) ([]int, int64) {
	counts := make([]int, len(a.Runs))
	var sum int64
	for i, r := range a.Runs {
		counts[i] = thinCount(r.Count, a.Samples)
		sum += int64(counts[i])
	}
	if sum <= int64(maxCPUSamples) {
		return counts, sum
	}
	return keepHeaviest(a.Runs, counts)
}

func keepHeaviest(runs []cpuRun, counts []int) ([]int, int64) {
	order := make([]int, len(runs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool { return runs[order[x]].Count > runs[order[y]].Count })
	kept := make([]int, len(counts))
	var emit int64
	for _, i := range order {
		c := min(int64(counts[i]), int64(maxCPUSamples)-emit)
		if c <= 0 {
			break
		}
		kept[i] = int(c)
		emit += c
	}
	return kept, emit
}

func sampleDelta(periodUs, windowUs, emit int64) int64 {
	if windowUs > 0 && emit > 0 {
		return max(1, windowUs/emit)
	}
	return periodUs
}

func sampleArrays(a *cpuAnalysis, counts []int, delta int64) (samples, deltas bytes.Buffer) {
	samples.WriteByte('[')
	deltas.WriteByte('[')
	first := true
	for i, r := range a.Runs {
		for k := 0; k < counts[i]; k++ {
			if !first {
				samples.WriteByte(',')
				deltas.WriteByte(',')
			}
			first = false
			fmt.Fprintf(&samples, "%d", r.Node)
			fmt.Fprintf(&deltas, "%d", delta)
		}
	}
	samples.WriteByte(']')
	deltas.WriteByte(']')
	return samples, deltas
}

func buildCPUEvents(enc *encoder, a *cpuAnalysis, startUs, windowUs int64) ([][]byte, string) {
	if a == nil || a.Samples == 0 {
		return nil, ""
	}
	nodes := cpuNodes(a)
	counts, emit := runCounts(a)
	note := ""
	if a.Samples > int64(maxCPUSamples) {
		note = fmt.Sprintf("go cpu samples thinned to %d of %d", emit, a.Samples)
	}
	samples, deltas := sampleArrays(a, counts, sampleDelta(a.PeriodUs, windowUs, emit))

	start := enc.json(profileEvent{
		Ph: "P", Name: "Profile", Pid: pidServe, Tid: tidGoCPU, Ts: startUs, ID: "0x1",
		Args: dataArgs{Data: map[string]any{"startTime": startUs}},
	})
	var chunk bytes.Buffer
	chunk.WriteString(`{"ph":"P","name":"ProfileChunk","pid":1,"tid":1,"ts":`)
	fmt.Fprintf(&chunk, "%d", startUs)
	chunk.WriteString(`,"id":"0x1","args":{"data":{"cpuProfile":{"nodes":`)
	chunk.Write(enc.json(nodes))
	chunk.WriteString(`,"samples":`)
	chunk.Write(samples.Bytes())
	chunk.WriteString(`},"timeDeltas":`)
	chunk.Write(deltas.Bytes())
	chunk.WriteString(`}}}`)
	return [][]byte{start, chunk.Bytes()}, note
}
