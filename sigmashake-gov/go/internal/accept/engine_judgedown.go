package accept

import (
	"context"
	"errors"
	"time"
)

const judgeDownStreak = 5

type judgeHealth struct {
	streak int
	last   string
	first  time.Time
	down   bool
}

type breakerReporter interface {
	GatewayBreakerUntil() time.Time
}

func isJudgeFailure(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, ErrNoJudge) && !errors.Is(err, errJudgeBudget)
}

func (e *Engine) noteJudgeResult(ctx context.Context, v Verdict, err error) {
	switch {
	case isJudgeFailure(ctx, err):
		e.judgeFailed(err)
	case err == nil && !v.Cached:
		e.judgeWorked()
	}
}

func (e *Engine) judgeFailed(err error) {
	detail := truncate(redactToken(err.Error(), []string{"ANTHROPIC_AUTH_TOKEN=" + gatewayToken()}), maxFailText)
	now := e.cfg.Now()
	e.cbMu.Lock()
	defer e.cbMu.Unlock()
	e.mu.Lock()
	h := &e.jh
	if h.streak == 0 {
		h.first = now
	}
	h.streak++
	h.last = detail
	fire := h.streak >= judgeDownStreak && !h.down
	if fire {
		h.down = true
	}
	e.mu.Unlock()
	if fire && e.cfg.OnJudgeDown != nil {
		e.cfg.OnJudgeDown(detail)
	}
}

func (e *Engine) judgeWorked() {
	e.cbMu.Lock()
	defer e.cbMu.Unlock()
	e.mu.Lock()
	wasDown := e.jh.down
	e.jh = judgeHealth{}
	e.mu.Unlock()
	if wasDown && e.cfg.OnJudgeUp != nil {
		e.cfg.OnJudgeUp()
	}
}

func (e *Engine) withJudgeHealth(s Status) Status {
	e.mu.Lock()
	h := e.jh
	e.mu.Unlock()
	s.JudgeErrorStreak, s.JudgeLastError = h.streak, h.last
	if h.down {
		first := h.first
		s.JudgeDownSince = &first
	}
	if br, ok := e.cfg.Judge.(breakerReporter); ok {
		if until := br.GatewayBreakerUntil(); !until.IsZero() {
			s.JudgeGatewayBreakerUntil = &until
		}
	}
	return s
}
