package rulechain

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type RepairInput struct {
	Base     any
	Attempt  int
	Feedback []string
}

type Validate func(out any) []string

func RepairUntil(inner Step, validate Validate, maxAttempts int) Step {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	return &repairStep{inner: inner, validate: validate, max: maxAttempts}
}

type repairStep struct {
	inner    Step
	validate Validate
	max      int
}

func (r *repairStep) Name() string { return "repair(" + r.inner.Name() + ")" }

func (r *repairStep) Run(ctx context.Context, in any, tr *Trace) (any, error) {
	var (
		feedback []string
		lastOut  any
		lastErr  error
	)

	for attempt := 1; attempt <= r.max; attempt++ {
		start := time.Now()
		out, err := r.inner.Run(ctx, RepairInput{Base: in, Attempt: attempt, Feedback: feedback}, tr)
		dur := time.Since(start)
		lastOut = out

		if err != nil {
			lastErr = err
			feedback = []string{err.Error()}
			tr.Record(r.Name(), attempt, in, nil, err, dur)
			continue
		}

		if errs := r.validate(out); len(errs) > 0 {
			lastErr = fmt.Errorf("validation failed: %s", errs[0])
			feedback = errs
			tr.Record(r.Name(), attempt, in, out, lastErr, dur)
			continue
		}

		tr.Record(r.Name(), attempt, in, out, nil, dur)
		return out, nil
	}

	if lastErr == nil {
		lastErr = errors.New("repair: exhausted attempts with no recorded error")
	}
	return lastOut, fmt.Errorf("%s: exhausted %d attempt(s): %w", r.Name(), r.max, lastErr)
}
