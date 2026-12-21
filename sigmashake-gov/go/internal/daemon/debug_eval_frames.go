package daemon

import (
	"encoding/json"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/debugframe"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const evalTraceMaxMarks = 8

type evalMark struct {
	stage  debugframe.Stage
	result debugframe.Result
	ts     int64
}

type evalTrace struct {
	on        bool
	traceID   string
	tool      string
	preview   string
	startedAt int64
	n         int
	marks     [evalTraceMaxMarks]evalMark
	ruleID    string
	err       *debugframe.FrameError
	errStage  debugframe.Stage
}

func (d *Daemon) beginEvalTrace(tool string, input json.RawMessage) evalTrace {
	if !debugframe.Enabled() {
		return evalTrace{}
	}
	return evalTrace{
		on:        true,
		traceID:   debugframe.NewTraceID(),
		tool:      tool,
		preview:   debugframe.SanitizePreview(string(input)),
		startedAt: time.Now().UnixNano(),
	}
}

func (t *evalTrace) mark(stage debugframe.Stage, result debugframe.Result) {
	if !t.on || t.n >= evalTraceMaxMarks {
		return
	}
	t.marks[t.n] = evalMark{stage: stage, result: result, ts: time.Now().UnixNano()}
	t.n++
}

func (t *evalTrace) rule(ruleID string) {
	if !t.on {
		return
	}
	t.ruleID = ruleID
}

func (t *evalTrace) fail(stage debugframe.Stage, errType, message string) {
	if !t.on || t.err != nil {
		return
	}
	t.err = &debugframe.FrameError{Type: errType, Message: message}
	t.errStage = stage
}

func (t *evalTrace) frames() []debugframe.Frame {
	if !t.on || t.n == 0 {
		return nil
	}
	out := make([]debugframe.Frame, 0, t.n)
	prev := t.startedAt
	parent := ""
	for i := 0; i < t.n; i++ {
		m := t.marks[i]
		args := debugframe.NewFrameArgs{
			TraceID:       t.traceID,
			FrameID:       debugframe.NewFrameID(),
			ParentFrameID: parent,
			Stage:         m.stage,
			Tool:          t.tool,
			TsStartNs:     prev,
			TsEndNs:       m.ts,
			RuleID:        t.ruleID,
			Result:        m.result,
			InputPreview:  t.preview,
		}
		if t.err != nil && m.stage == t.errStage {
			args.Result = debugframe.ResultError
			args.Error = t.err
		}
		f := debugframe.MakeFrame(args)
		out = append(out, f)
		parent = f.FrameID
		prev = m.ts
	}
	return out
}

func (t *evalTrace) rcaWorthy(decision string) bool {
	if !t.on {
		return false
	}
	if t.err != nil {
		return true
	}
	switch decision {
	case wire.Block, wire.Ask, wire.Force:
		return true
	}
	return false
}

func (d *Daemon) finishEvalTrace(t *evalTrace, decision string) {
	if !t.on {
		return
	}
	frames := t.frames()
	if len(frames) == 0 {
		return
	}
	d.frameRing().PushAll(frames)
	if t.rcaWorthy(decision) {
		d.rca.composeRcaPack(frames, rcaComposeArgs{TraceID: t.traceID}, time.Now().UnixMilli())
	}
}
