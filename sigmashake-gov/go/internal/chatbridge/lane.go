package chatbridge

import (
	"context"
	"log"
	"sync"
	"time"
)

type InputLaner interface {
	AcquireInputLane(ctx context.Context, sessionID string) (release func(), err error)
}

const inputLaneWait = 120 * time.Second

func holdInputLane(ctx context.Context, port any, sessionID string, wait time.Duration) func() {
	l, ok := port.(InputLaner)
	if !ok {
		return func() {}
	}
	if wait <= 0 {
		wait = inputLaneWait
	}
	lctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	release, err := l.AcquireInputLane(lctx, sessionID)
	if err != nil || release == nil {
		log.Printf("[chatbridge] session %s: input lane not acquired (%v); typing anyway", sessionID, err)
		return func() {}
	}
	var once sync.Once
	return func() { once.Do(release) }
}
