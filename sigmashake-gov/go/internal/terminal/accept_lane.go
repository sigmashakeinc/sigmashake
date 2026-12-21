package terminal

import (
	"context"
	"sync"
)

type inputLane struct {
	slot chan struct{}
	refs int
}

var (
	inputLanesMu sync.Mutex
	inputLanes   = map[string]*inputLane{}
)

func pinInputLane(id string) *inputLane {
	inputLanesMu.Lock()
	defer inputLanesMu.Unlock()
	l := inputLanes[id]
	if l == nil {
		l = &inputLane{slot: make(chan struct{}, 1)}
		inputLanes[id] = l
	}
	l.refs++
	return l
}

func unpinInputLane(id string, l *inputLane) {
	inputLanesMu.Lock()
	defer inputLanesMu.Unlock()
	l.refs--
	if l.refs == 0 && inputLanes[id] == l {
		delete(inputLanes, id)
	}
}

func laneRelease(id string, l *inputLane) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			<-l.slot
			unpinInputLane(id, l)
		})
	}
}

func (s *Session) AcquireInputLane(ctx context.Context) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return func() {}, err
	}
	l := pinInputLane(s.ID)
	select {
	case l.slot <- struct{}{}:
		return laneRelease(s.ID, l), nil
	case <-ctx.Done():
		unpinInputLane(s.ID, l)
		return func() {}, ctx.Err()
	}
}

func (s *Session) TryInputLane() (release func(), ok bool) {
	l := pinInputLane(s.ID)
	select {
	case l.slot <- struct{}{}:
		return laneRelease(s.ID, l), true
	default:
		unpinInputLane(s.ID, l)
		return func() {}, false
	}
}
