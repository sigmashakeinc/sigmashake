package anomalies

import (
	"context"
	"time"
)

func Build(ctx context.Context, q Querier, s *Sampler, now time.Time, w Window) Response {
	lanes := make([]Lane, 0, 3)
	lanes = append(lanes, AuditLane(ctx, q, now, w))
	lanes = append(lanes, s.Lanes(now, w)...)
	return Response{
		GeneratedAt: now.UnixMilli(),
		WindowS:     w.Seconds,
		BucketS:     w.Bucket,
		Lanes:       lanes,
	}
}
