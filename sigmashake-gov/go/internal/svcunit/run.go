package svcunit

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func Tail(out string) string {
	out = strings.TrimSpace(out)
	if len(out) > 300 {
		out = "..." + out[len(out)-300:]
	}
	return out
}

type RunFunc func(ctx context.Context, argv []string) (string, error)

func RunCmds(ctx context.Context, run RunFunc, p Plan, skipFirst bool) error {
	for _, c := range p.Pre {
		_, _ = run(ctx, c)
	}
	for i, c := range p.Cmds {
		if i == 0 && skipFirst {
			continue
		}
		out, err := run(ctx, c)
		if err == nil {
			continue
		}
		if i == len(p.Cmds)-1 && p.Alt != nil {
			if out2, err2 := run(ctx, p.Alt); err2 != nil {
				return fmt.Errorf("%s: %v: %s", QuoteJoin(p.Alt), err2, Tail(out2))
			}
			continue
		}
		return fmt.Errorf("%s: %v: %s", QuoteJoin(c), err, Tail(out))
	}
	return nil
}

func WaitHealthy(ctx context.Context, probe func(context.Context, string) bool, url string, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	interval := wait / 8
	if interval <= 0 {
		interval = time.Millisecond
	}
	if interval > 500*time.Millisecond {
		interval = 500 * time.Millisecond
	}
	for {
		if probe(ctx, url) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}
	}
}
