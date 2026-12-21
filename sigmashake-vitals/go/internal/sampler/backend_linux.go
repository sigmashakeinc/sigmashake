//go:build linux

package sampler

func newDefault() *Sampler {
	return NewWithRoot("/proc")
}
