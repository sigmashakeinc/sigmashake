package sampler

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	gpuProbeInterval        = 5 * time.Second
	gpuProbeTimeout         = 1500 * time.Millisecond
	gpuProbeErrorInterval   = 30 * time.Second
	gpuMissingToolBackoff   = time.Minute
	nvidiaSMICoreFields     = "name,utilization.gpu,memory.total,memory.used,power.draw,power.limit,temperature.gpu"
	nvidiaSMIIdentityFields = "uuid,pci.bus_id,driver_version,pstate"
	nvidiaSMIMemoryFields   = "utilization.memory,memory.free"
	nvidiaSMIFanClockFields = "fan.speed,clocks.current.graphics,clocks.current.memory,clocks.current.sm"
	nvidiaSMIMediaFields    = "utilization.encoder,utilization.decoder"
	nvidiaSMIPCIeFields     = "pcie.link.gen.current,pcie.link.width.current"
)

type gpuProbeFunc func(context.Context, time.Time) (vmodel.GPUSet, error)

type coreStat struct {
	idle  uint64
	total uint64
}

type Sampler struct {
	procRoot     string
	prevStat     []coreStat
	prevTime     time.Time
	gpuProbe     gpuProbeFunc
	gpuSource    string
	gpuCache     *vmodel.GPUSet
	nextGPUProbe time.Time

	native nativeBackend

	prevForks     uint64
	prevForksTime time.Time
	forkBander    *forkBander

	prevSwapIn   uint64
	prevSwapOut  uint64
	prevSwapTime time.Time

	clock          func() time.Time
	gpuMemUnknown  bool
	prevForksValid bool
	prevSwapValid  bool
}

type nativeBackend interface {
	fill(s *Sampler, now time.Time, h *vmodel.Host)
}

func New() *Sampler {
	return newDefault()
}

func NewWithRoot(root string) *Sampler {
	s := &Sampler{
		procRoot:   root,
		forkBander: newForkBander(),
		clock:      time.Now,
	}
	if root == "/proc" {
		s.gpuProbe = probeNvidiaSMI
	}
	return s
}

func (s *Sampler) Sample() (vmodel.Host, error) {
	now := s.clock()

	h := vmodel.Host{
		NumCPU:      runtime.NumCPU(),
		SampledAt:   now,
		OS:          runtime.GOOS,
		Unsupported: vmodel.PlatformUnsupported(runtime.GOOS),
	}

	if s.native != nil {
		gpuCh := make(chan *vmodel.GPUSet, 1)
		go func() { gpuCh <- s.sampleGPU(now) }()
		s.native.fill(s, now, &h)
		h.GPU = <-gpuCh
		if s.gpuMemUnknown && h.GPU != nil && len(h.GPU.GPUs) > 0 {
			h.Unsupported = append(h.Unsupported, vmodel.Unsupported{
				Key: vmodel.MetricGPUMemUsed, Reason: "The OS gives no GPU memory-in-use value on this host."})
		}
	} else {
		s.sampleProc(now, &h)
		h.GPU = s.sampleGPU(now)
	}

	return h, nil
}

func (s *Sampler) sampleProc(now time.Time, h *vmodel.Host) {
	statBytes, err := os.ReadFile(fmt.Sprintf("%s/stat", s.procRoot))
	if err == nil {
		curr := parseStat(statBytes)
		if s.prevStat != nil && len(curr) == len(s.prevStat) {
			h.CPU = computeCPU(s.prevStat, curr)
		} else {
			h.CPU.PerCore = make([]float64, len(curr)-1)
		}
		s.prevStat = curr
	}
	s.prevTime = now

	h.ForkRate, h.ForkBand = s.sampleForkRate(now, statBytes, err)

	meminfoBytes, err := os.ReadFile(fmt.Sprintf("%s/meminfo", s.procRoot))
	if err == nil {
		h.Mem = parseMeminfo(meminfoBytes)
	}

	h.Mem.SwapInPPS, h.Mem.SwapOutPPS, h.Mem.SwapRateKnown = s.sampleSwapActivity(now)

	h.PSI = readPSI(s.procRoot)

	lavgBytes, err := os.ReadFile(fmt.Sprintf("%s/loadavg", s.procRoot))
	if err == nil {
		h.Load1, h.Load5, h.Load15 = parseLoadavg(lavgBytes)
	}
}

func (s *Sampler) sampleGPU(now time.Time) *vmodel.GPUSet {
	if s.gpuProbe == nil {
		return nil
	}
	if s.gpuCache != nil && now.Before(s.nextGPUProbe) {
		cached := *s.gpuCache
		return &cached
	}

	ctx, cancel := context.WithTimeout(context.Background(), gpuProbeTimeout)
	defer cancel()

	info, err := s.gpuProbe(ctx, now)
	if err != nil {
		msg := compactError(err)
		if s.gpuCache != nil && len(s.gpuCache.GPUs) > 0 {
			cached := *s.gpuCache
			cached.Stale = true
			cached.Err = msg
			s.gpuCache = &cached
			s.nextGPUProbe = now.Add(gpuRetryAfter(err))
			return &cached
		}
		info = vmodel.GPUSet{Source: s.errSource(), SampledAt: now, Err: msg}
		s.gpuCache = &info
		s.nextGPUProbe = now.Add(gpuRetryAfter(err))
		return &info
	}

	if info.Source == "" {
		info.Source = "nvidia-smi"
	}
	if info.SampledAt.IsZero() {
		info.SampledAt = now
	}
	s.gpuCache = &info
	s.nextGPUProbe = now.Add(gpuProbeInterval)
	if info.Err != "" {
		s.nextGPUProbe = now.Add(gpuProbeErrorInterval)
	}
	return &info
}

func (s *Sampler) errSource() string {
	if s.gpuSource != "" {
		return s.gpuSource
	}
	return "nvidia-smi"
}

func gpuRetryAfter(err error) time.Duration {
	if errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "executable file not found") {
		return gpuMissingToolBackoff
	}
	return gpuProbeErrorInterval
}

const nvidiaSMIAllFields = nvidiaSMICoreFields + "," + nvidiaSMIIdentityFields + "," +
	nvidiaSMIMemoryFields + "," + nvidiaSMIFanClockFields + "," +
	nvidiaSMIMediaFields + "," + nvidiaSMIPCIeFields

const nvidiaSMIAllColumns = 7 + 4 + 2 + 4 + 2 + 2

var runNvidiaSMI = execNvidiaSMI

func probeNvidiaSMI(ctx context.Context, sampledAt time.Time) (vmodel.GPUSet, error) {
	out, err := runNvidiaSMI(ctx, nvidiaSMIAllFields)
	if err == nil {
		if set, ok := parseNvidiaSMIAll(out, sampledAt); ok {
			return set, nil
		}
	} else if errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "executable file not found") || ctx.Err() != nil {
		return vmodel.GPUSet{Source: "nvidia-smi", SampledAt: sampledAt}, wrapNvidiaSMIError(err, out)
	}
	return probeNvidiaSMIGroups(ctx, sampledAt)
}

func parseNvidiaSMIAll(out []byte, sampledAt time.Time) (vmodel.GPUSet, bool) {
	recs := readGPURecords(out)
	if len(recs) == 0 {
		return vmodel.GPUSet{}, false
	}
	for _, rec := range recs {
		if len(rec) < nvidiaSMIAllColumns {
			return vmodel.GPUSet{}, false
		}
	}
	set := parseNvidiaSMI(out, sampledAt)
	if set.Err != "" || len(set.GPUs) != len(recs) {
		return vmodel.GPUSet{}, false
	}
	mergeNvidiaIdentity(&set, gpuColumns(recs, 7, 4))
	mergeNvidiaMemory(&set, gpuColumns(recs, 11, 2))
	mergeNvidiaFanClocks(&set, gpuColumns(recs, 13, 4))
	mergeNvidiaMedia(&set, gpuColumns(recs, 17, 2))
	mergeNvidiaPCIe(&set, gpuColumns(recs, 19, 2))
	return set, true
}

func gpuColumns(recs [][]string, from, n int) []byte {
	var b strings.Builder
	for _, rec := range recs {
		b.WriteString(strings.Join(rec[from:from+n], ", "))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func probeNvidiaSMIGroups(ctx context.Context, sampledAt time.Time) (vmodel.GPUSet, error) {
	out, err := runNvidiaSMI(ctx, nvidiaSMICoreFields)
	if err != nil {
		return vmodel.GPUSet{Source: "nvidia-smi", SampledAt: sampledAt}, wrapNvidiaSMIError(err, out)
	}
	set := parseNvidiaSMI(out, sampledAt)
	var extraErrs []string
	for _, g := range []struct {
		fields string
		merge  func(*vmodel.GPUSet, []byte)
	}{
		{nvidiaSMIIdentityFields, mergeNvidiaIdentity},
		{nvidiaSMIMemoryFields, mergeNvidiaMemory},
		{nvidiaSMIFanClockFields, mergeNvidiaFanClocks},
		{nvidiaSMIMediaFields, mergeNvidiaMedia},
		{nvidiaSMIPCIeFields, mergeNvidiaPCIe},
	} {
		if gout, gerr := runNvidiaSMI(ctx, g.fields); gerr == nil {
			g.merge(&set, gout)
		} else {
			extraErrs = append(extraErrs, compactError(gerr))
		}
	}
	if len(extraErrs) > 0 {
		set.Err = compactError(errors.New("partial gpu metrics: " + strings.Join(extraErrs, "; ")))
	}
	return set, nil
}

func execNvidiaSMI(ctx context.Context, fields string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu="+fields,
		"--format=csv,noheader,nounits")
	return cmd.CombinedOutput()
}

func wrapNvidiaSMIError(err error, out []byte) error {
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

func parseNvidiaSMI(data []byte, sampledAt time.Time) vmodel.GPUSet {
	set := vmodel.GPUSet{Source: "nvidia-smi", SampledAt: sampledAt}
	r := csv.NewReader(strings.NewReader(strings.TrimSpace(string(data))))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		set.Err = compactError(err)
		return set
	}
	for i, rec := range records {
		if len(rec) < 7 {
			continue
		}
		memTotal := parseGPUInt(rec[2])
		memUsed := parseGPUInt(rec[3])
		gpu := vmodel.GPU{
			Index:           i,
			Name:            strings.TrimSpace(rec[0]),
			UtilPct:         parseGPUFloat(rec[1]),
			MemTotalMB:      memTotal,
			MemUsedMB:       memUsed,
			PowerWatts:      parseGPUFloat(rec[4]),
			PowerLimitWatts: parseGPUFloat(rec[5]),
			TempC:           parseGPUFloat(rec[6]),
		}
		if memTotal > 0 {
			gpu.MemUsedPct = float64(memUsed) / float64(memTotal) * 100
		}
		set.GPUs = append(set.GPUs, gpu)
	}
	return set
}

func mergeNvidiaIdentity(set *vmodel.GPUSet, data []byte) {
	for i, rec := range readGPURecords(data) {
		if i >= len(set.GPUs) {
			break
		}
		set.GPUs[i].UUID = parseGPUString(gpuField(rec, 0))
		set.GPUs[i].PCIBusID = parseGPUString(gpuField(rec, 1))
		set.GPUs[i].DriverVersion = parseGPUString(gpuField(rec, 2))
		set.GPUs[i].PState = parseGPUString(gpuField(rec, 3))
	}
}

func mergeNvidiaMemory(set *vmodel.GPUSet, data []byte) {
	for i, rec := range readGPURecords(data) {
		if i >= len(set.GPUs) {
			break
		}
		set.GPUs[i].MemUtilPct = parseGPUFloat(gpuField(rec, 0))
		set.GPUs[i].MemFreeMB = parseGPUInt(gpuField(rec, 1))
	}
}

func mergeNvidiaFanClocks(set *vmodel.GPUSet, data []byte) {
	for i, rec := range readGPURecords(data) {
		if i >= len(set.GPUs) {
			break
		}
		set.GPUs[i].FanPct = parseGPUFloat(gpuField(rec, 0))
		set.GPUs[i].ClockGraphicsMHz = parseGPUInt(gpuField(rec, 1))
		set.GPUs[i].ClockMemoryMHz = parseGPUInt(gpuField(rec, 2))
		set.GPUs[i].ClockSMMHz = parseGPUInt(gpuField(rec, 3))
	}
}

func mergeNvidiaMedia(set *vmodel.GPUSet, data []byte) {
	for i, rec := range readGPURecords(data) {
		if i >= len(set.GPUs) {
			break
		}
		set.GPUs[i].EncoderUtilPct = parseGPUFloat(gpuField(rec, 0))
		set.GPUs[i].DecoderUtilPct = parseGPUFloat(gpuField(rec, 1))
	}
}

func mergeNvidiaPCIe(set *vmodel.GPUSet, data []byte) {
	for i, rec := range readGPURecords(data) {
		if i >= len(set.GPUs) {
			break
		}
		set.GPUs[i].PCIeLinkGen = parseGPUInt(gpuField(rec, 0))
		set.GPUs[i].PCIeLinkWidth = parseGPUInt(gpuField(rec, 1))
	}
}

func readGPURecords(data []byte) [][]string {
	r := csv.NewReader(strings.NewReader(strings.TrimSpace(string(data))))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil
	}
	return records
}

func gpuField(rec []string, idx int) string {
	if idx < 0 || idx >= len(rec) {
		return ""
	}
	return rec[idx]
}

func parseGPUString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "N/A") || strings.EqualFold(s, "[N/A]") || strings.EqualFold(s, "[Not Supported]") {
		return ""
	}
	return s
}

func parseGPUFloat(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "N/A") || strings.EqualFold(s, "[N/A]") || strings.EqualFold(s, "[Not Supported]") {
		return 0
	}
	s = strings.TrimSuffix(s, "%")
	s = strings.TrimSuffix(s, "MiB")
	s = strings.TrimSuffix(s, "W")
	s = strings.TrimSuffix(s, "C")
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func parseGPUInt(s string) int64 {
	return int64(math.Round(parseGPUFloat(s)))
}

func compactError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if len(msg) > 160 {
		return msg[:157] + "..."
	}
	return msg
}

func computeCPU(prev, curr []coreStat) vmodel.CPU {
	var c vmodel.CPU
	if len(prev) == 0 || len(curr) == 0 {
		return c
	}

	c.TotalPct = pctDelta(prev[0], curr[0])

	n := len(curr) - 1
	if n < 0 {
		n = 0
	}
	c.PerCore = make([]float64, n)
	for i := 0; i < n && i+1 < len(prev) && i+1 < len(curr); i++ {
		c.PerCore[i] = pctDelta(prev[i+1], curr[i+1])
	}
	return c
}

func pctDelta(prev, curr coreStat) float64 {
	dt := curr.total - prev.total
	if dt == 0 {
		return 0
	}
	di := curr.idle - prev.idle
	if di > dt {
		di = dt
	}
	return float64(dt-di) / float64(dt) * 100
}

func parseStat(data []byte) []coreStat {
	var out []coreStat
	var aggregate *coreStat

	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		label := fields[0]

		var cs coreStat
		for i, f := range fields[1:] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				continue
			}
			cs.total += v
			if i == 3 {
				cs.idle += v
			}
		}

		if label == "cpu" {
			aggregate = &coreStat{idle: cs.idle, total: cs.total}
		} else {
			out = append(out, cs)
		}
	}

	if aggregate == nil {
		return nil
	}
	return append([]coreStat{*aggregate}, out...)
}

func parseMeminfo(data []byte) vmodel.Mem {
	var m vmodel.Mem
	var totalKB, availKB, swapTotalKB, swapFreeKB int64

	for _, line := range strings.Split(string(data), "\n") {
		kv := strings.SplitN(line, ":", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		valStr := strings.TrimSpace(kv[1])
		valStr = strings.TrimSuffix(valStr, " kB")
		v, err := strconv.ParseInt(strings.TrimSpace(valStr), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "MemTotal":
			totalKB = v
		case "MemAvailable":
			availKB = v
		case "SwapTotal":
			swapTotalKB = v
		case "SwapFree":
			swapFreeKB = v
		}
	}

	m.TotalMB = totalKB / 1024
	m.AvailMB = availKB / 1024
	m.UsedMB = m.TotalMB - m.AvailMB
	if m.TotalMB > 0 {
		m.UsedPct = float64(m.UsedMB) / float64(m.TotalMB) * 100
	}
	m.SwapTotalMB = swapTotalKB / 1024
	m.SwapUsedMB = m.SwapTotalMB - swapFreeKB/1024
	if m.SwapTotalMB > 0 {
		m.SwapUsedPct = float64(m.SwapUsedMB) / float64(m.SwapTotalMB) * 100
	}
	return m
}

func readPSI(procRoot string) vmodel.PSI {
	var p vmodel.PSI

	if b, err := os.ReadFile(fmt.Sprintf("%s/pressure/cpu", procRoot)); err == nil {
		some10, _ := parsePSI(b)
		p.CPUSome10 = some10
	}
	if b, err := os.ReadFile(fmt.Sprintf("%s/pressure/memory", procRoot)); err == nil {
		some10, full10 := parsePSI(b)
		p.MemSome10 = some10
		p.MemFull10 = full10
	}
	if b, err := os.ReadFile(fmt.Sprintf("%s/pressure/io", procRoot)); err == nil {
		some10, _ := parsePSI(b)
		p.IOSome10 = some10
	}

	return p
}

func parsePSI(data []byte) (some10, full10 float64) {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kind := fields[0]
		var avg10 float64
		for _, kv := range fields[1:] {
			if strings.HasPrefix(kv, "avg10=") {
				v, err := strconv.ParseFloat(strings.TrimPrefix(kv, "avg10="), 64)
				if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
					avg10 = v
				}
				break
			}
		}
		switch kind {
		case "some":
			some10 = avg10
		case "full":
			full10 = avg10
		}
	}
	return some10, full10
}

func parseLoadavg(data []byte) (l1, l5, l15 float64) {
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return
}
