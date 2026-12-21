package goengine

import (
	"encoding/json"
	"os"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type GoEvalAdapter struct {
	eng *Engine
}

func NewGoEvalAdapter() *GoEvalAdapter {
	eng := New()
	eng.SetRegexCache(NewRegexCache())
	return &GoEvalAdapter{eng: eng}
}

func (a *GoEvalAdapter) Engine() *Engine {
	return a.eng
}

func (a *GoEvalAdapter) LoadRulesFromDB(rules []db.Rule, meta []engine.RuleMeta, coversAll bool) error {
	return a.eng.LoadRules(rules, meta, coversAll)
}

func (a *GoEvalAdapter) Eval(tool string, input json.RawMessage, pid int, rweEnable bool) (*wire.EvalResult, bool, error) {
	return a.EvalCwd(tool, input, pid, "", rweEnable)
}

func (a *GoEvalAdapter) EvalCwd(tool string, input json.RawMessage, pid int, cwd string, rweEnable bool) (*wire.EvalResult, bool, error) {
	req := EvalRequest{
		Tool:                 tool,
		Input:                input,
		PID:                  pid,
		Cwd:                  cwd,
		RuleWriteEnforcement: rweEnable,
	}
	resp := a.eng.Evaluate(req)

	if !resp.Matched {
		return nil, false, nil
	}
	return resp.Result, true, nil
}

func (a *GoEvalAdapter) EvalRelaxed(tool string, input json.RawMessage, pid int, rweEnable bool, relax func(ruleID string) bool) (res *wire.EvalResult, matched, relaxed bool, err error) {
	return a.EvalRelaxedCwd(tool, input, pid, "", rweEnable, relax)
}

func (a *GoEvalAdapter) EvalRelaxedCwd(tool string, input json.RawMessage, pid int, cwd string, rweEnable bool, relax func(ruleID string) bool) (res *wire.EvalResult, matched, relaxed bool, err error) {
	resp := a.eng.Evaluate(EvalRequest{
		Tool:                 tool,
		Input:                input,
		PID:                  pid,
		Cwd:                  cwd,
		RuleWriteEnforcement: rweEnable,
		RelaxRuleIDs:         relax,
	})
	if !resp.Matched {
		return nil, false, resp.Relaxed, nil
	}
	return resp.Result, true, resp.Relaxed, nil
}

func (a *GoEvalAdapter) Disabled() bool {
	return false
}

func (a *GoEvalAdapter) Shutdown() {}

type GoRuleLoader = GoEvalAdapter

func (a *GoEvalAdapter) LoadRules(wireBytes []byte, strTableStart int, ruleMeta []engine.RuleMeta, coversAll bool) error {
	return nil
}

func UseGoEngine() bool {
	return os.Getenv("SSG_EVAL_ENGINE") != "sidecar"
}
