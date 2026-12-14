// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import (
	"slices"
	"sync"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// DefaultOutputLimit is how many output events the store keeps for each node by default.
// Older ones are dropped; the full output is in the command's log file.
const DefaultOutputLimit = 10000

// Masker replaces masked values in a string. outputpipe.MaskRegistry implements it.
type Masker interface {
	Mask(s string) string
}

// Mode says how a subscriber receives events.
type Mode int

const (
	// Async subscribers get events on their own goroutine, through a queue with no limit, so a slow
	// subscriber neither blocks the run nor loses events.
	Async Mode = iota
	// Sync subscribers are called while the event is reported, before Report returns, so they must
	// be quick. Use it for subscribers that commands ask for state, such as a trace context.
	Sync
)

// Store is the event log of a run. It implements progress.Reporter, so commands report to it
// directly, and progress.TraceContextProvider, by asking its sync subscribers.
// Every subscriber sees the events in the same order.
type Store struct {
	masks       Masker
	outputLimit int

	mu      sync.Mutex
	events  []progress.Event
	output  map[string]*ring
	syncs   []progress.Reporter
	asyncs  []*subscriber
	closed  bool
	stopped sync.WaitGroup
}

// Option configures a Store.
type Option func(*Store)

// WithOutputLimit sets how many output events the store keeps for each node.
func WithOutputLimit(n int) Option {
	return func(s *Store) { s.outputLimit = n }
}

// New returns a store that masks events with masks, which may be nil.
func New(masks Masker, opts ...Option) *Store {
	s := &Store{
		masks:       masks,
		outputLimit: DefaultOutputLimit,
		output:      make(map[string]*ring),
	}

	for _, o := range opts {
		o(s)
	}

	return s
}

// Subscribe adds a subscriber. It receives the events reported after it subscribed, until the
// store is closed. The store does not close it: whoever made it does, after closing the store.
func (s *Store) Subscribe(rep progress.Reporter, mode Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}

	if mode == Sync {
		s.syncs = append(s.syncs, rep)

		return
	}

	sub := newSubscriber(rep)
	s.asyncs = append(s.asyncs, sub)
	s.stopped.Add(1)

	go func() {
		defer s.stopped.Done()

		sub.run()
	}()
}

// Report implements progress.Reporter. It masks the event, records it and passes it on.
// Events reported after Close are dropped.
func (s *Store) Report(e progress.Event) {
	e = s.mask(e)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}

	if e.Kind == progress.KindOutput {
		r := s.output[e.NodeID]
		if r == nil {
			r = newRing(s.outputLimit)
			s.output[e.NodeID] = r
		}

		r.add(e)
	} else {
		s.events = append(s.events, e)
	}

	for _, sub := range s.syncs {
		sub.Report(e)
	}

	for _, sub := range s.asyncs {
		sub.push(e)
	}
}

// TraceContext implements progress.TraceContextProvider with the first sync subscriber that has
// a trace context for the node.
func (s *Store) TraceContext(nodeID string) (traceparent, tracestate string) {
	s.mu.Lock()
	syncs := slices.Clone(s.syncs)
	s.mu.Unlock()

	for _, sub := range syncs {
		if tp, ts := progress.TraceContextFor(sub, nodeID); tp != "" {
			return tp, ts
		}
	}

	return "", ""
}

// Events returns the lifecycle events reported so far (every kind but output), in order.
func (s *Store) Events() []progress.Event {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.events)
}

// Output returns the output events kept for the node, oldest first, and how many older ones were
// dropped to keep within the limit.
func (s *Store) Output(nodeID string) (events []progress.Event, dropped int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r := s.output[nodeID]
	if r == nil {
		return nil, 0
	}

	return r.items(), r.dropped
}

// Close implements progress.Reporter. It stops taking events and waits until every async subscriber
// has received the events reported before. It does not close the subscribers. Calling it again,
// even concurrently, only waits for that.
func (s *Store) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()

		// Another Close may still be draining: wait for it, so no caller sees a half-drained store.
		s.stopped.Wait()

		return
	}

	s.closed = true
	asyncs := s.asyncs
	s.mu.Unlock()

	for _, sub := range asyncs {
		sub.finish()
	}

	s.stopped.Wait()
}

// mask returns a copy of the event with masked values replaced in everything shown to people.
// Node IDs are not masked: porch refuses to run a plan whose IDs contain a masked value.
func (s *Store) mask(e progress.Event) progress.Event {
	if s.masks == nil {
		return e
	}

	m := s.masks.Mask

	if len(e.LabelPath) > 0 {
		path := make([]string, len(e.LabelPath))
		for i, l := range e.LabelPath {
			path[i] = m(l)
		}

		e.LabelPath = path
	}

	e.Label = m(e.Label)
	e.Cwd = m(e.Cwd)
	e.Reason = m(e.Reason)
	e.Diagnostic = m(e.Diagnostic)
	e.Chunk = m(e.Chunk)
	e.Stdout = m(e.Stdout)
	e.Stderr = m(e.Stderr)
	e.NewCwd = m(e.NewCwd)
	e.LogFile = m(e.LogFile)

	if len(e.Outputs) > 0 {
		outputs := make(map[string]string, len(e.Outputs))
		for k, v := range e.Outputs {
			outputs[k] = m(v)
		}

		e.Outputs = outputs
	}

	if e.Err != nil {
		if msg := m(e.Err.Error()); msg != e.Err.Error() {
			e.Err = &maskedError{err: e.Err, msg: msg}
		}
	}

	if len(e.Items) > 0 {
		items := slices.Clone(e.Items)
		for i := range items {
			items[i].Label = m(items[i].Label)
		}

		e.Items = items
	}

	return e
}

// maskedError is an error whose message has masked values replaced. It keeps the original
// error for errors.Is and errors.As.
type maskedError struct {
	err error
	msg string
}

func (e *maskedError) Error() string { return e.msg }
func (e *maskedError) Unwrap() error { return e.err }
