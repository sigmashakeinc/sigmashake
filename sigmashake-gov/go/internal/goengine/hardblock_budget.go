package goengine

import (
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const HardBlockSlowReason = "tamper protect: the check took too long for this command; split it into smaller commands"

const hardBlockBudgetDefault = 2 * time.Second

var hardBlockBudget = hardBlockBudgetDefault

var hardBlockCheck = evalHardBlock

const hardBlockOverrunCapDefault = 4

var hardBlockOverrunCap int32 = hardBlockOverrunCapDefault

var hardBlockOverrun atomic.Int32

func HardBlockBudget() time.Duration { return hardBlockBudget }

type hardBlockOutcome struct {
	resp    EvalResponse
	forms   symlinkForms
	blocked bool
	hookAsk bool
}

func evalHardBlockBounded(req EvalRequest, fields Fields) hardBlockOutcome {
	return evalHardBlockWithin(req, fields, hardBlockBudget)
}

func runHardBlockStep(check func(EvalRequest, Fields) (EvalResponse, symlinkForms, bool), req EvalRequest, fields Fields) hardBlockOutcome {
	resp, forms, blocked := check(req, fields)
	out := hardBlockOutcome{resp: resp, forms: forms, blocked: blocked}
	if !blocked {
		out.hookAsk = hookConfigWriteCall(req.Tool, fields.Command, forms.cmds, forms.paths)
	}
	return out
}

const (
	checkRunning int32 = iota
	checkAbandoned
	checkFinished
)

func evalHardBlockWithin(req EvalRequest, fields Fields, limit time.Duration) hardBlockOutcome {
	check := hardBlockCheck
	out, ok := runBounded(limit, func() hardBlockOutcome { return runHardBlockStep(check, req, fields) })
	if !ok {
		return hardBlockOutcome{resp: blockResponse(-5, wire.RuleIDHardblockTamper, HardBlockSlowReason), blocked: true}
	}
	return out
}

func runBounded[T any](limit time.Duration, f func() T) (out T, ok bool) {
	if limit <= 0 || hardBlockOverrun.Load() >= hardBlockOverrunCap {
		return f(), true
	}
	type result struct {
		val      T
		panicked bool
		panicVal any
	}
	done := make(chan result, 1)
	var state atomic.Int32
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{panicked: true, panicVal: r}
			}
			if !state.CompareAndSwap(checkRunning, checkFinished) {
				hardBlockOverrun.Add(-1)
			}
		}()
		done <- result{val: f()}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var res result
	select {
	case res = <-done:
	case <-timer.C:
		if !state.CompareAndSwap(checkRunning, checkAbandoned) {
			res = <-done
			break
		}
		hardBlockOverrun.Add(1)
		return out, false
	}
	if res.panicked {
		panic(res.panicVal)
	}
	return res.val, true
}

func CheckHardBlocksCwdBounded(tool, cmd, path, cwd string, ruleWriteEnforcement bool) (code HardBlockCode, slow bool) {
	c, ok := runBounded(hardBlockBudget, func() HardBlockCode {
		return CheckHardBlocksCwd(tool, cmd, path, cwd, ruleWriteEnforcement)
	})
	if !ok {
		return HardBlockTamperProtect, true
	}
	return c, false
}
