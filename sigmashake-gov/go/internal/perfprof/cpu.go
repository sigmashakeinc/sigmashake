package perfprof

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const defaultPeriodUs = 10000

const maxRunLength = 1 << 20

type cpuNode struct {
	ID     int
	Parent int
	Func   string
	File   string
	Line   int
}

type cpuRun struct {
	Node  int
	Count int
}

type hotFunc struct {
	Func  string
	File  string
	Line  int
	Self  int64
	Total int64
}

type cpuAnalysis struct {
	Nodes    []cpuNode
	Runs     []cpuRun
	PeriodUs int64
	Samples  int64
	Funcs    []hotFunc
}

type frame struct {
	fn   string
	file string
	line int
}

type nodeKey struct {
	parent int
	frame
}

func pickSampleIndex(p *pprofProfile) int {
	for i, vt := range p.SampleTypes {
		if p.str(vt.Type) == "samples" {
			return i
		}
	}
	return 0
}

func periodUs(p *pprofProfile) int64 {
	if p.Period > 0 && p.str(p.PeriodType.Unit) == "nanoseconds" {
		if us := p.Period / 1000; us > 0 {
			return us
		}
	}
	return defaultPeriodUs
}

func framesOf(p *pprofProfile, locs []uint64) []frame {
	var out []frame
	for i := len(locs) - 1; i >= 0; i-- {
		loc, ok := p.Locations[locs[i]]
		if !ok {
			out = append(out, frame{fn: "(unknown)", line: -1})
			continue
		}
		if len(loc.Lines) == 0 {
			out = append(out, frame{fn: fmt.Sprintf("0x%x", loc.Address), line: -1})
			continue
		}
		for j := len(loc.Lines) - 1; j >= 0; j-- {
			ln := loc.Lines[j]
			fn := p.Functions[ln.FuncID]
			name := fn.Name
			if name == "" {
				name = "(unknown)"
			}
			line := int(ln.Line) - 1
			if line < -1 {
				line = -1
			}
			out = append(out, frame{fn: name, file: fn.File, line: line})
		}
	}
	return out
}

type cpuBuilder struct {
	a        *cpuAnalysis
	children map[nodeKey]int
	funcs    map[string]*hotFunc
}

func (b *cpuBuilder) node(parent int, f frame) int {
	k := nodeKey{parent: parent, frame: f}
	if id, ok := b.children[k]; ok {
		return id
	}
	id := len(b.a.Nodes) + 1
	b.a.Nodes = append(b.a.Nodes, cpuNode{ID: id, Parent: parent, Func: f.fn, File: f.file, Line: f.line})
	b.children[k] = id
	return id
}

func (b *cpuBuilder) hot(f frame) *hotFunc {
	hf := b.funcs[f.fn]
	if hf == nil {
		hf = &hotFunc{Func: f.fn, File: f.file, Line: f.line}
		b.funcs[f.fn] = hf
	}
	return hf
}

func (b *cpuBuilder) addSample(frames []frame, n int64) int {
	cur := 1
	seen := map[string]bool{}
	for i, f := range frames {
		cur = b.node(cur, f)
		hf := b.hot(f)
		if !seen[f.fn] {
			seen[f.fn] = true
			hf.Total += n
		}
		if i == len(frames)-1 {
			if hf.Self == 0 {
				hf.File, hf.Line = f.file, f.line
			}
			hf.Self += n
		}
	}
	return cur
}

func sampleWeight(s pprofSample, idx int) (int64, bool) {
	if idx >= len(s.Values) {
		return 0, false
	}
	n := s.Values[idx]
	if n <= 0 {
		return 0, false
	}
	return min(n, maxRunLength), true
}

func sortFuncs(funcs []hotFunc) {
	sort.Slice(funcs, func(i, j int) bool {
		x, y := funcs[i], funcs[j]
		if x.Self != y.Self {
			return x.Self > y.Self
		}
		if x.Total != y.Total {
			return x.Total > y.Total
		}
		return x.Func < y.Func
	})
}

func analyzeCPU(p *pprofProfile) *cpuAnalysis {
	b := &cpuBuilder{
		a: &cpuAnalysis{
			Nodes:    []cpuNode{{ID: 1, Parent: 0, Func: "(root)", Line: -1}},
			PeriodUs: periodUs(p),
		},
		children: map[nodeKey]int{},
		funcs:    map[string]*hotFunc{},
	}
	idx := pickSampleIndex(p)
	for _, s := range p.Samples {
		n, ok := sampleWeight(s, idx)
		if !ok {
			continue
		}
		leaf := b.addSample(framesOf(p, s.Locs), n)
		b.a.Runs = append(b.a.Runs, cpuRun{Node: leaf, Count: int(n)})
		b.a.Samples += n
	}
	for _, hf := range b.funcs {
		b.a.Funcs = append(b.a.Funcs, *hf)
	}
	sortFuncs(b.a.Funcs)
	return b.a
}

type HotFunc struct {
	Func     string  `json:"fn"`
	File     string  `json:"file"`
	SelfPct  float64 `json:"self_pct"`
	TotalPct float64 `json:"total_pct"`
}

func (a *cpuAnalysis) hotFuncs(top int) []HotFunc {
	out := []HotFunc{}
	if a == nil || a.Samples == 0 {
		return out
	}
	for _, f := range a.Funcs {
		if f.Self == 0 || len(out) >= top {
			break
		}
		out = append(out, HotFunc{
			Func:     f.Func,
			File:     shortFile(f.File, f.Line),
			SelfPct:  pct(f.Self, a.Samples),
			TotalPct: pct(f.Total, a.Samples),
		})
	}
	return out
}

func pct(n, d int64) float64 {
	if d <= 0 {
		return 0
	}
	return math.Round(float64(n)/float64(d)*1000) / 10
}

func shortFile(file string, line0 int) string {
	if file == "" {
		return ""
	}
	file = strings.ReplaceAll(file, `\`, "/")
	parts := strings.Split(file, "/")
	if len(parts) > 3 {
		parts = parts[len(parts)-3:]
	}
	s := strings.Join(parts, "/")
	if line0 >= 0 {
		s = fmt.Sprintf("%s:%d", s, line0+1)
	}
	return s
}
