//go:build darwin

package sampler

import (
	"context"
	"errors"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
)

func newDefault() *Sampler {
	s := NewWithRoot("/proc")
	s.native = newDarwinBackend(realDarwinSource{})
	s.gpuProbe = memKnownProbe(&s.gpuMemUnknown, probeDarwinGPU)
	s.gpuSource = gpuSourceIOReg
	return s
}

func probeDarwinGPU(ctx context.Context, at time.Time) (vmodel.GPUSet, bool, error) {
	out, err := pscache.Output(ctx, "/usr/sbin/ioreg", "-r", "-d", "1", "-c", "IOAccelerator")
	if err == nil {
		if set, known := parseIOReg(out, at); len(set.GPUs) > 0 {
			return set, known, nil
		}
	}
	if set, nerr := probeNvidiaSMI(ctx, at); nerr == nil {
		return set, true, nil
	}
	if err == nil {
		err = errors.New("ioreg reported no GPU accelerator")
	}
	return vmodel.GPUSet{Source: gpuSourceIOReg, SampledAt: at}, true, err
}
