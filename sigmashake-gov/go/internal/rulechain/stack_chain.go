package rulechain

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type StackInput struct {
	Manifests map[string][]byte
}

type stackCandidates struct {
	Facts []StackFact
	Rules []CandidateRule
	Gaps  []Gap
}

func StackGuardrail(model Model, maxAttempts int) *Chain {
	factsStep := Func("stack-facts", stackFactsFunc)
	candidatesStep := Func("risk-candidates", stackCandidatesFunc)

	assembleStep := RepairUntil(
		RawFunc("assemble", stackAssembler{model: model}.assemble),
		stackValidate,
		maxAttempts,
	)

	return NewChain("stack-guardrail", factsStep, candidatesStep, assembleStep)
}

func stackFactsFunc(_ context.Context, in any) (any, error) {
	si, ok := in.(StackInput)
	if !ok {
		return nil, errors.New("rulechain: StackGuardrail expects StackInput")
	}
	return ParseManifests(si.Manifests)
}

func stackCandidatesFunc(_ context.Context, in any) (any, error) {
	facts, ok := in.([]StackFact)
	if !ok {
		return nil, errors.New("rulechain: risk-candidates step expects []StackFact")
	}
	if len(facts) == 0 {
		return nil, errors.New("rulechain: no stack facts were extracted from the supplied manifests")
	}
	built, gaps := MapRiskSurface(facts)
	if len(built) == 0 && len(gaps) == 0 {
		return nil, errors.New("rulechain: no risk surface detected in the supplied manifests")
	}
	return stackCandidates{Facts: facts, Rules: built, Gaps: gaps}, nil
}

func stackValidate(out any) []string {
	text, ok := out.(string)
	if !ok {
		return []string{"assemble step did not return text"}
	}
	return ValidateRulesText(text)
}

type stackAssembler struct {
	model Model
}

func (a stackAssembler) assemble(ctx context.Context, in any) (any, error) {
	ri, ok := in.(RepairInput)
	if !ok {
		return nil, errors.New("rulechain: assemble step expects RepairInput")
	}
	sc, ok := ri.Base.(stackCandidates)
	if !ok {
		return nil, errors.New("rulechain: assemble step base must be stackCandidates")
	}

	var blocks []string
	for _, c := range sc.Rules {
		text, err := RenderRule(c)
		if err != nil {
			return nil, fmt.Errorf("rendering deterministic candidate %q: %w", c.ID, err)
		}
		blocks = append(blocks, text)
	}

	for _, gap := range sc.Gaps {
		block, err := a.fillGap(ctx, gap, ri.Feedback)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block)
	}

	if len(blocks) == 0 {
		return nil, errors.New("rulechain: no candidate rules were assembled")
	}
	return strings.Join(blocks, "\n"), nil
}

func (a stackAssembler) fillGap(ctx context.Context, gap Gap, feedback []string) (string, error) {
	prompt := stackGapPrompt(gap)
	if len(feedback) > 0 {
		prompt += "\n\nThe previously assembled ruleset failed validation:\n- " +
			strings.Join(feedback, "\n- ") + "\n\nAvoid repeating these issues."
	}
	out, err := a.model.Complete(ctx, prompt)
	if err != nil {
		if errors.Is(err, ErrModelUnavailable) {
			return fmt.Sprintf(
				"# NOTE: no guardrail could be proposed for %s=%s (model unavailable)",
				gap.Fact.Kind, gap.Fact.Value), nil
		}
		return "", fmt.Errorf("gap-fill for %s=%s: %w", gap.Fact.Kind, gap.Fact.Value, err)
	}
	return out, nil
}

func stackGapPrompt(gap Gap) string {
	return fmt.Sprintf(
		"Propose ONE SigmaShake .rules guardrail for this detected project risk. "+
			"Stack fact: %s=%s (found in %s). %s. "+
			"The rule should be specific and low false-positive, and directly address this risk.",
		gap.Fact.Kind, gap.Fact.Value, gap.Fact.Source, gap.Reason,
	)
}
