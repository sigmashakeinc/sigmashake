package goengine

import "github.com/sigmashakeinc/ssg-go/internal/config"

func applyConfiguredMode(e *Engine) {
	if !config.EnginePathReal() {
		e.SetPathRealMode(PathRealOff)
	}
}

func NewConfigured() *Engine {
	e := New()
	applyConfiguredMode(e)
	return e
}

func NewConfiguredGoEvalAdapter() *GoEvalAdapter {
	a := NewGoEvalAdapter()
	applyConfiguredMode(a.eng)
	return a
}
