//go:build !linux

package rovolume

func volumeIsReadOnly(string) (bool, error) { return false, nil }
