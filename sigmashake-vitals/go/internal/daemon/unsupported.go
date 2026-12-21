package daemon

import (
	"runtime"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

const (
	reasonForkAttrOff = "The fork attribution reads /proc cgroup data. This OS has none."
	reasonVMProbeOff  = "The Windows-VM probe works on Linux only."
)

type unsupportedInputs struct {
	BreakerReason string
	AttributorOff bool
	VMProbeOff    bool
}

func withUnsupported(h vmodel.Host, goos string, in unsupportedInputs) vmodel.Host {
	if h.OS == "" {
		h.OS = goos
	}
	list := append([]vmodel.Unsupported(nil), h.Unsupported...)
	add := func(key, reason string) {
		for _, u := range list {
			if u.Key == key {
				return
			}
		}
		list = append(list, vmodel.Unsupported{Key: key, Reason: reason})
	}
	if in.BreakerReason != "" {
		add(vmodel.MetricCgroup, in.BreakerReason)
	}
	if in.AttributorOff {
		add(vmodel.MetricCgroup, reasonForkAttrOff)
	}
	if in.VMProbeOff {
		add(vmodel.MetricVM, reasonVMProbeOff)
	}
	h.Unsupported = list
	if len(list) == 0 {
		h.Unsupported = nil
	}
	return h
}

func (d *Daemon) markUnsupported(h *vmodel.Host) {
	in := unsupportedInputs{VMProbeOff: !vmProbeSupported()}
	if d.forkBreaker != nil {
		in.BreakerReason = d.forkBreaker.Unsupported()
	}
	if d.forkAttr != nil {
		in.AttributorOff = !d.forkAttr.Supported()
	}
	*h = withUnsupported(*h, runtime.GOOS, in)
}
