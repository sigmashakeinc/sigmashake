package engine

import (
	"context"

	"github.com/sigmashakeinc/diskd/internal/run"
)

const PitstopURL = run.PitstopURL

func PitstopHeld(ctx context.Context, url string, optional bool) (reason string, held bool) {
	reason = run.PitstopReason(ctx, url, optional)
	return reason, reason != ""
}
