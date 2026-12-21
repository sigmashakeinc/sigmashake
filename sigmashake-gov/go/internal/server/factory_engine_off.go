//go:build !ssgprivate

package server

func factoryEngineEmbedded() ([]byte, bool) { return nil, false }
