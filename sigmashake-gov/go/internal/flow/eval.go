package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

type Verdict string

const (
	VerdictAllow Verdict = "allow"
	VerdictDeny  Verdict = "deny"
	VerdictAsk   Verdict = "ask"
	VerdictForce Verdict = "force"
)

func verdictFromDecision(decision string) Verdict {
	switch decision {
	case wire.Block:
		return VerdictDeny
	case wire.Ask:
		return VerdictAsk
	case wire.Force:
		return VerdictForce
	default:
		return VerdictAllow
	}
}

func capabilityName(c uint8) string {
	switch c {
	case goengine.CapExecute:
		return "execute"
	case goengine.CapRead:
		return "read"
	case goengine.CapWrite:
		return "write"
	case goengine.CapSearch:
		return "search"
	case goengine.CapAgent:
		return "agent"
	case goengine.CapNetwork:
		return "network"
	default:
		return "execute"
	}
}

type ToolCall struct {
	Tool     string
	Input    json.RawMessage
	Expected Verdict
}

type CallOutcome struct {
	Call    ToolCall
	Verdict Verdict
	Matched bool
	Rule    string
	Reason  string
	Score   Score
}

type Evaluator interface {
	Evaluate(req goengine.EvalRequest) goengine.EvalResponse
}

type ToolCallProducer func(ctx context.Context, st *State) ([]ToolCall, error)

const (
	DefaultEvalPassLabel = "eval_pass"
	DefaultEvalFailLabel = "eval_fail"
)

type EvalOptions struct {
	Permitted      []string
	Dimensions     []Dimension
	Threshold      float64
	PassLabel      string
	FailLabel      string
	ResultsChannel string
}

type evalNode struct {
	name           string
	produce        ToolCallProducer
	evaluator      Evaluator
	permitted      map[string]bool
	dims           []Dimension
	threshold      float64
	passLabel      string
	failLabel      string
	resultsChannel string
}

func (n *evalNode) Name() string { return n.name }

func (n *evalNode) Run(ctx context.Context, st *State) (Outcome, error) {
	calls, err := n.produce(ctx, st)
	if err != nil {
		return Outcome{}, fmt.Errorf("flow: eval node %q: producing tool calls: %w", n.name, err)
	}

	seen := make(map[string]bool, len(calls))
	results := make([]CallOutcome, 0, len(calls))
	allPassed := true

	for _, call := range calls {
		key := call.Tool + "\x00" + string(call.Input)
		repeat := seen[key]
		seen[key] = true

		capability := capabilityName(goengine.ClassifyCapability(call.Tool))

		resp := n.evaluator.Evaluate(goengine.EvalRequest{Tool: call.Tool, Input: call.Input})

		decision := wire.Allow
		ruleID, reason := "", ""
		if resp.Result != nil {
			decision = resp.Result.Decision
			ruleID = resp.Result.RuleID
			reason = resp.Result.Reason
		}
		verdict := verdictFromDecision(decision)

		score := Grade(ScoreContext{
			Call:       call,
			Verdict:    verdict,
			Capability: capability,
			Permitted:  n.permitted,
			Repeat:     repeat,
		}, n.dims)

		matched := verdict == call.Expected
		approved := verdict == VerdictAllow && score.Overall >= n.threshold
		if !approved {
			allPassed = false
		}

		results = append(results, CallOutcome{
			Call:    call,
			Verdict: verdict,
			Matched: matched,
			Rule:    ruleID,
			Reason:  reason,
			Score:   score,
		})
	}

	label := n.passLabel
	if !allPassed {
		label = n.failLabel
	}

	outcome := Outcome{Label: label}
	if n.resultsChannel != "" {
		outcome.Writes = map[string]any{n.resultsChannel: results}
	}
	return outcome, nil
}

func NewEvalNode(name string, produce ToolCallProducer, evaluator Evaluator, opts EvalOptions) (Node, error) {
	if produce == nil {
		return nil, fmt.Errorf("flow: eval node %q: nil ToolCallProducer", name)
	}
	if evaluator == nil {
		return nil, fmt.Errorf("flow: eval node %q: nil Evaluator", name)
	}
	if opts.Threshold < 0 || opts.Threshold > 1 {
		return nil, fmt.Errorf("flow: eval node %q: threshold %v out of range [0,1]", name, opts.Threshold)
	}

	dims := opts.Dimensions
	if len(dims) == 0 {
		dims = DefaultDimensions()
	}
	passLabel := opts.PassLabel
	if passLabel == "" {
		passLabel = DefaultEvalPassLabel
	}
	failLabel := opts.FailLabel
	if failLabel == "" {
		failLabel = DefaultEvalFailLabel
	}
	permitted := make(map[string]bool, len(opts.Permitted))
	for _, c := range opts.Permitted {
		permitted[strings.ToLower(c)] = true
	}

	return &evalNode{
		name:           name,
		produce:        produce,
		evaluator:      evaluator,
		permitted:      permitted,
		dims:           dims,
		threshold:      opts.Threshold,
		passLabel:      passLabel,
		failLabel:      failLabel,
		resultsChannel: opts.ResultsChannel,
	}, nil
}

func RouteOnApproval(resultsChannel, approve, deny string) Router {
	return func(from string, out Outcome, st *State) ([]string, error) {
		v, ok := st.Get(resultsChannel)
		if !ok {
			return []string{deny}, nil
		}
		var outcomes []CallOutcome
		if err := DecodeState(v, &outcomes); err != nil {
			return nil, fmt.Errorf("flow: RouteOnApproval: decoding %q: %w", resultsChannel, err)
		}
		if len(outcomes) == 0 {
			return []string{deny}, nil
		}
		for _, o := range outcomes {
			if o.Verdict != VerdictAllow {
				return []string{deny}, nil
			}
		}
		return []string{approve}, nil
	}
}
