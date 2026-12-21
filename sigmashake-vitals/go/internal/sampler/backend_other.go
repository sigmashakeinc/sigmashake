//go:build !linux && !darwin && !windows

package sampler

func newDefault() *Sampler {
	return NewWithRoot("/proc")
}
