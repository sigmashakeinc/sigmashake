package resourceguard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type ExecRunner func(ctx context.Context, name string, args ...string) (string, error)

type Reader struct {
	FSRoot string

	Exec ExecRunner
}

func DefaultReader() Reader {
	return Reader{
		FSRoot: "",
		Exec:   realExec,
	}
}

func realExec(ctx context.Context, name string, args ...string) (string, error) {
	return execCommand(ctx, name, args...)
}

//goperf:ignore GP001 wire key order
type Pressure struct {
	CPUSome10        float64
	MemSome10        float64
	Load1            float64
	MemAvailMB       int64
	MemTotalMB       int64
	GPUUtil          int
	GPUDrawW         int
	GPUCapW          int
	GPUCapUnreadable bool
	Source           string
	Degraded         bool
	Notes            []string
}

func (r Reader) Read() Pressure {
	var p Pressure
	sources := make([]string, 0, 4)

	if v, ok := r.readPSI("pressure/cpu"); ok {
		p.CPUSome10 = v
		sources = append(sources, "psi-cpu")
	} else {
		p.Degraded = true
		p.Notes = append(p.Notes, "psi-cpu: unavailable or unparseable (degraded)")
	}

	if v, ok := r.readPSI("pressure/memory"); ok {
		p.MemSome10 = v
		sources = append(sources, "psi-mem")
	} else {
		p.Degraded = true
		p.Notes = append(p.Notes, "psi-mem: unavailable or unparseable (degraded)")
	}

	if v, ok := r.readLoadAvg(); ok {
		p.Load1 = v
		sources = append(sources, "loadavg")
	} else {
		p.Degraded = true
		p.Notes = append(p.Notes, "loadavg: unavailable or unparseable (degraded)")
	}

	if avail, total, ok := r.readMemInfo(); ok {
		p.MemAvailMB = avail
		p.MemTotalMB = total
		sources = append(sources, "meminfo")
	} else {
		p.Degraded = true
		p.Notes = append(p.Notes, "meminfo: unavailable or unparseable (degraded)")
	}

	g := r.readGPU()
	p.GPUUtil, p.GPUDrawW, p.GPUCapW = g.util, g.draw, g.cap
	p.GPUCapUnreadable = g.capUnreadable
	if g.ok {
		sources = append(sources, "nvidia-smi")
	} else {
		p.Degraded = true
		fields := strings.Join(g.bad, ", ")
		switch {
		case g.runErr != nil:
			p.Notes = append(p.Notes, fmt.Sprintf("nvidia-smi: run failed: %v (degraded; admission fails closed)", g.runErr))
		case g.capUnreadable:
			p.Notes = append(p.Notes, fmt.Sprintf("nvidia-smi: %s unreadable (degraded; admission fails closed)", fields))
		case len(g.bad) > 0:
			p.Notes = append(p.Notes, fmt.Sprintf("nvidia-smi: %s unreadable (degraded; the power.limit check still runs)", fields))
		default:
			p.Notes = append(p.Notes, "nvidia-smi: not found or no output (degraded; GPU co-spike gating disabled)")
		}
	}

	if len(sources) > 0 {
		p.Source = strings.Join(sources, ",")
	} else {
		p.Source = "none"
	}
	return p
}

func (r Reader) procPath(rel string) string {
	root := r.FSRoot
	if root == "" {
		root = "/proc"
	} else {
		root = root + "/proc"
	}
	return root + "/" + rel
}

func (r Reader) openProc(rel string) (fs.File, error) {
	return os.Open(r.procPath(rel))
}

func (r Reader) readPSI(rel string) (float64, bool) {
	f, err := r.openProc(rel)
	if err != nil {
		return 0, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "some ") {
			continue
		}
		for _, field := range strings.Fields(line[5:]) {
			if strings.HasPrefix(field, "avg10=") {
				v, err := strconv.ParseFloat(strings.TrimPrefix(field, "avg10="), 64)
				if err != nil {
					return 0, false
				}
				return v, true
			}
		}
	}
	return 0, false
}

func (r Reader) readLoadAvg() (float64, bool) {
	f, err := r.openProc("loadavg")
	if err != nil {
		return 0, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, false
	}
	parts := strings.Fields(sc.Text())
	if len(parts) < 1 {
		return 0, false
	}
	v, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (r Reader) readMemInfo() (int64, int64, bool) {
	f, err := r.openProc("meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	var avail, total int64
	foundAvail, foundTotal := false, false

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		mb, field, ok := memInfoLineMB(sc.Text())
		if !ok {
			return 0, 0, false
		}
		switch field {
		case "total":
			total, foundTotal = mb, true
		case "avail":
			avail, foundAvail = mb, true
		}
		if foundAvail && foundTotal {
			break
		}
	}
	if !foundAvail || !foundTotal {
		return 0, 0, false
	}
	return avail, total, true
}

func memInfoLineMB(line string) (mb int64, field string, ok bool) {
	switch {
	case strings.HasPrefix(line, "MemTotal:"):
		field = "total"
	case strings.HasPrefix(line, "MemAvailable:"):
		field = "avail"
	default:
		return 0, "", true
	}
	kb, parsed := parseMemInfoKB(line)
	if !parsed {
		return 0, field, false
	}
	return kb / 1024, field, true
}

func parseMemInfoKB(line string) (int64, bool) {
	colon := strings.IndexByte(line, ':')
	if colon < 0 {
		return 0, false
	}
	rest := strings.TrimSpace(line[colon+1:])
	parts := strings.Fields(rest)
	if len(parts) < 1 {
		return 0, false
	}
	v, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

type gpuRead struct {
	util, draw, cap int
	ok              bool
	capUnreadable   bool
	bad             []string
	runErr          error
}

func (g *gpuRead) markBad(field string) {
	g.ok = false
	for _, b := range g.bad {
		if b == field {
			return
		}
	}
	g.bad = append(g.bad, field)
}

func (r Reader) readGPU() gpuRead {
	var g gpuRead
	if r.Exec == nil {
		return g
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	out, err := r.Exec(ctx, "nvidia-smi",
		"--query-gpu=utilization.gpu,power.draw,power.limit",
		"--format=csv,noheader,nounits",
	)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return g
		}
		g.capUnreadable, g.runErr = true, err
		return g
	}

	g.ok = true
	seen := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		seen = true
		g.addLine(line)
	}
	if !seen {
		return gpuRead{}
	}
	return g
}

func (g *gpuRead) addLine(line string) {
	parts := strings.SplitN(line, ",", 3)
	if len(parts) != 3 {
		g.capUnreadable = true
		g.markBad("power.limit")
		return
	}
	g.addCap(parts[2])
	g.addUtilDraw(parts[0], parts[1])
}

func (g *gpuRead) addCap(field string) {
	capF, err := strconv.ParseFloat(strings.TrimSpace(field), 64)
	if err != nil || math.IsNaN(capF) || math.IsInf(capF, 0) || capF < 0 {
		g.capUnreadable = true
		g.markBad("power.limit")
	} else if c := int(math.Ceil(capF)); c > g.cap {
		g.cap = c
	}
}

func (g *gpuRead) addUtilDraw(utilField, drawField string) {
	util, err := strconv.Atoi(strings.TrimSpace(utilField))
	if err != nil {
		g.markBad("utilization.gpu")
		return
	}
	drawF, err := strconv.ParseFloat(strings.TrimSpace(drawField), 64)
	if err != nil || math.IsNaN(drawF) || math.IsInf(drawF, 0) {
		g.markBad("power.draw")
		return
	}
	if util > g.util {
		g.util = util
	}
	if d := int(drawF); d > g.draw {
		g.draw = d
	}
}
