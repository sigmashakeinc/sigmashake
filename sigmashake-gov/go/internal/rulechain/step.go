package rulechain

import (
	"context"
	"time"
)

type Step interface {
	Name() string
	Run(ctx context.Context, in any, tr *Trace) (any, error)
}

type StepFunc func(ctx context.Context, in any) (any, error)

type funcStep struct {
	name   string
	fn     StepFunc
	record bool
}

func (f *funcStep) Name() string { return f.name }

func (f *funcStep) Run(ctx context.Context, in any, tr *Trace) (any, error) {
	start := time.Now()
	out, err := f.fn(ctx, in)
	if f.record {
		tr.Record(f.name, 1, in, out, err, time.Since(start))
	}
	return out, err
}

func Func(name string, fn StepFunc) Step {
	return &funcStep{name: name, fn: fn, record: true}
}

func RawFunc(name string, fn StepFunc) Step {
	return &funcStep{name: name, fn: fn, record: false}
}

type Chain struct {
	name  string
	steps []Step
}

func NewChain(name string, steps ...Step) *Chain {
	return &Chain{name: name, steps: steps}
}

func (c *Chain) Name() string { return c.name }

func (c *Chain) Run(ctx context.Context, in any, tr *Trace) (any, error) {
	out := in
	for _, step := range c.steps {
		var err error
		out, err = step.Run(ctx, out, tr)
		if err != nil {
			return nil, &ChainError{Chain: c.name, Step: step.Name(), Err: err}
		}
	}
	return out, nil
}

type ChainError struct {
	Chain string
	Step  string
	Err   error
}

func (e *ChainError) Error() string {
	return e.Chain + ": " + e.Step + ": " + e.Err.Error()
}

func (e *ChainError) Unwrap() error { return e.Err }
