package rulechain

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const authorMaxIntentChars = 2000

type AuthorInput struct {
	Intent string
}

func AuthorRule(model Model, maxAttempts int) *Chain {
	plan := Func("plan", func(_ context.Context, in any) (any, error) {
		ai, ok := in.(AuthorInput)
		if !ok {
			return nil, errors.New("rulechain: AuthorRule expects AuthorInput")
		}
		intent := strings.TrimSpace(ai.Intent)
		if intent == "" {
			return nil, errors.New("rulechain: intent is required")
		}
		if len(intent) > authorMaxIntentChars {
			return nil, fmt.Errorf("rulechain: intent exceeds %d characters", authorMaxIntentChars)
		}
		return authorPrompt(intent), nil
	})

	draft := RepairUntil(
		RawFunc("draft", func(ctx context.Context, in any) (any, error) {
			ri, ok := in.(RepairInput)
			if !ok {
				return nil, errors.New("rulechain: draft step expects RepairInput")
			}
			base, ok := ri.Base.(string)
			if !ok {
				return nil, errors.New("rulechain: draft step base must be a prompt string")
			}
			prompt := base
			if len(ri.Feedback) > 0 {
				prompt = base + "\n\nThe previous attempt failed validation:\n- " +
					strings.Join(ri.Feedback, "\n- ") + "\n\nFix these issues and try again."
			}
			return model.Complete(ctx, prompt)
		}),
		func(out any) []string {
			text, ok := out.(string)
			if !ok {
				return []string{"draft step did not return text"}
			}
			return ValidateRulesText(text)
		},
		maxAttempts,
	)

	return NewChain("author-rule", plan, draft)
}

func authorPrompt(intent string) string {
	return "Generate ONE SigmaShake .rules guardrail for the following operator intent. " +
		"Be conservative: prefer ASK over DENY unless the action is unambiguously destructive. " +
		"Operator intent: " + intent
}
