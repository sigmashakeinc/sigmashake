//go:build !linux && !darwin && !windows

package procancestry

type hostSource struct{}

func (hostSource) Lookup(int) (int, string, bool) { return 0, "", false }
