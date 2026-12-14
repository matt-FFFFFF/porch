// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import (
	"sync"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// subscriber delivers events to an async subscriber on its own goroutine.
// Its queue has no limit, so pushing never blocks.
type subscriber struct {
	rep progress.Reporter

	mu    sync.Mutex
	cond  *sync.Cond
	queue []progress.Event
	done  bool
}

func newSubscriber(rep progress.Reporter) *subscriber {
	s := &subscriber{rep: rep}
	s.cond = sync.NewCond(&s.mu)

	return s
}

// push queues an event.
func (s *subscriber) push(e progress.Event) {
	s.mu.Lock()
	s.queue = append(s.queue, e)
	s.mu.Unlock()
	s.cond.Signal()
}

// finish tells the subscriber that no more events will come. run returns once the queue is empty.
func (s *subscriber) finish() {
	s.mu.Lock()
	s.done = true
	s.mu.Unlock()
	s.cond.Signal()
}

// run delivers the queued events in order until finish has been called and the queue is empty.
func (s *subscriber) run() {
	for {
		s.mu.Lock()
		for len(s.queue) == 0 && !s.done {
			s.cond.Wait()
		}

		batch := s.queue
		s.queue = nil
		done := s.done
		s.mu.Unlock()

		for _, e := range batch {
			s.rep.Report(e)
		}

		if done && len(batch) == 0 {
			return
		}
	}
}
