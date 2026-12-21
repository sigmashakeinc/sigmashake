package flow

import (
	"context"
	"fmt"
)

type Interrupt struct {
	Before []string
	After  []string
}

func (g *Graph) Resume(ctx context.Context, runID string, opts RunOptions) (*Result, error) {
	opts = opts.normalize()
	if opts.Checkpointer == nil {
		return nil, fmt.Errorf("flow: Resume requires a non-nil RunOptions.Checkpointer")
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}

	cp, err := opts.Checkpointer.Load(ctx, runID)
	if err != nil {
		return nil, err
	}

	if fp := SchemaFingerprint(g.schema); fp != cp.SchemaFP {
		return nil, fmt.Errorf("%w: run %q was checkpointed with fingerprint %q, this Graph's Schema fingerprints as %q",
			ErrSchemaMismatch, runID, cp.SchemaFP, fp)
	}

	switch cp.Status {
	case StatusNodeError, StatusCheckpointError:
		return nil, fmt.Errorf("flow: refusing to resume run %q: checkpoint recorded terminal status %q, not a resumable pause", runID, cp.Status)
	}

	opts.RunID = runID
	st := restoreState(g.schema, cp.Values)
	steps := append([]StepRecord(nil), cp.Steps...)

	if cp.Status == StatusCompleted {
		return &Result{Status: StatusCompleted, State: st, Steps: steps, RunID: runID}, nil
	}

	ready := append([]string(nil), cp.Ready...)
	remaining := copyIntMap(cp.Remaining)
	visits := copyIntMap(cp.Visits)

	return g.execute(ctx, st, ready, remaining, visits, steps, cp.TotalSteps, opts)
}

func restoreState(schema Schema, values map[string]any) *State {
	st := NewState(schema)
	st.mu.Lock()
	defer st.mu.Unlock()
	for name := range schema {
		if v, ok := values[name]; ok {
			st.values[name] = v
		}
	}
	return st
}
