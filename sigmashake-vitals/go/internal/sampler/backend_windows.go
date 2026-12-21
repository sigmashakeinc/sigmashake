//go:build windows

package sampler

func newDefault() *Sampler {
	s := NewWithRoot("/proc")
	s.native = newWindowsBackend(realWindowsSource{})
	return s
}
