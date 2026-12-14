// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import "github.com/matt-FFFFFF/porch/internal/progress"

// ring keeps the last limit events added to it.
type ring struct {
	buf     []progress.Event
	start   int
	limit   int
	dropped int
}

func newRing(limit int) *ring {
	return &ring{limit: max(limit, 1)}
}

func (r *ring) add(e progress.Event) {
	if len(r.buf) < r.limit {
		r.buf = append(r.buf, e)

		return
	}

	r.buf[r.start] = e
	r.start = (r.start + 1) % r.limit
	r.dropped++
}

// items returns the events, oldest first.
func (r *ring) items() []progress.Event {
	out := make([]progress.Event, 0, len(r.buf))
	out = append(out, r.buf[r.start:]...)

	return append(out, r.buf[:r.start]...)
}
