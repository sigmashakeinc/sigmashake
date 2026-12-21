package webview

import (
	"os"
	"sync/atomic"
)

const gpuAccelUnknown = "unknown"

var gpuAccelReadback atomic.Value

var gpuAccelLogger atomic.Value

var gpuAccelHook atomic.Value

func SetGPUAccelLogger(fn func(string)) {
	gpuAccelLogger.Store(fn)
}

func GPUAccelPolicyName(enum int) string {
	switch enum {
	case 0:
		return "on-demand"
	case 1:
		return "always"
	case 2:
		return "never"
	}
	return gpuAccelUnknown
}

func FormatGPUAccelLine(requested, readback string, forceDmabuf bool) string {
	state := "unset"
	if forceDmabuf {
		state = "set"
	}
	return "gpu-accel: requested=" + requested + " readback=" + readback + " force_dmabuf=" + state
}

func GPUAccelReadback() string {
	if v, ok := gpuAccelReadback.Load().(string); ok && v != "" {
		return v
	}
	return gpuAccelUnknown
}

func GPUAccelMismatchNote(requested, readback string) string {
	switch {
	case requested == "on" && readback == "never":
		return "off"
	case requested == "off" && (readback == "on-demand" || readback == "always"):
		return readback
	}
	return ""
}

func SetGPUAccelReadbackHook(fn func()) {
	gpuAccelHook.Store(fn)
}

func RecordGPUAccelReadback(requestedOn bool, enum int) {
	readback := GPUAccelPolicyName(enum)
	gpuAccelReadback.Store(readback)
	requested := "off"
	if requestedOn {
		requested = "on"
	}
	line := FormatGPUAccelLine(requested, readback, os.Getenv("WEBKIT_FORCE_DMABUF_RENDERER") == "1")
	if fn, ok := gpuAccelLogger.Load().(func(string)); ok && fn != nil {
		fn(line)
	}
	if fn, ok := gpuAccelHook.Load().(func()); ok && fn != nil {
		fn()
	}
}
