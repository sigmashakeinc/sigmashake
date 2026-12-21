package rulechain

import (
	"context"
	"errors"
)

type Model interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

var ErrModelUnavailable = errors.New("rulechain: no model available")

type NoModel struct{}

func (NoModel) Complete(context.Context, string) (string, error) {
	return "", ErrModelUnavailable
}
