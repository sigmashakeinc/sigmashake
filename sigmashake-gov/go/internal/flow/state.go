package flow

import (
	"fmt"
	"sync"
)

type Reducer func(current, incoming any) any

func LastWrite(_, incoming any) any { return incoming }

type ChannelSpec struct {
	Name    string
	Reducer Reducer
	Zero    any
}

type Schema map[string]ChannelSpec

type State struct {
	mu     sync.Mutex
	schema Schema
	values map[string]any
}

func NewState(schema Schema) *State {
	values := make(map[string]any, len(schema))
	for name, spec := range schema {
		values[name] = spec.Zero
	}
	return &State{schema: schema, values: values}
}

func (s *State) Get(channel string) (value any, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok = s.values[channel]
	return value, ok
}

func (s *State) Write(channel string, incoming any) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, ok := s.schema[channel]
	if !ok {
		return fmt.Errorf("flow: undeclared channel %q", channel)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("flow: reducer for channel %q panicked: %v", channel, r)
		}
	}()
	s.values[channel] = spec.Reducer(s.values[channel], incoming)
	return nil
}

func (s *State) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.values))
	for k, v := range s.values {
		out[k] = v
	}
	return out
}
