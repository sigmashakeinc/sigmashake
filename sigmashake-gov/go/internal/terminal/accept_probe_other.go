//go:build !linux && !darwin && !windows

package terminal

const acceptProbeImplemented = false

func probeAcceptClaudePid(_ *Session, _, _ string) int { return 0 }

func probeAcceptSession(_ *Session, _, _ string) acceptProbe { return acceptProbe{} }
