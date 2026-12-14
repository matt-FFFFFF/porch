// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recorder struct {
	mu     sync.Mutex
	events []progress.Event
	delay  time.Duration
	closed bool
}

func (r *recorder) Report(e progress.Event) {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.events = append(r.events, e)
}

func (r *recorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closed = true
}

func (r *recorder) got() []progress.Event {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]progress.Event(nil), r.events...)
}

func ids(evs []progress.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.NodeID
	}

	return out
}

// TestStore_SlowSubscriberLosesNothing checks that every subscriber gets every event, in the same
// order, and that a slow async subscriber does not hold up Report.
func TestStore_SlowSubscriberLosesNothing(t *testing.T) {
	t.Parallel()

	s := New(nil)
	fast, slow, inline := &recorder{}, &recorder{delay: time.Millisecond}, &recorder{}
	s.Subscribe(fast, Async)
	s.Subscribe(slow, Async)
	s.Subscribe(inline, Sync)

	const n = 300

	var wg sync.WaitGroup

	start := time.Now()

	for g := range 3 {
		wg.Go(func() {
			for i := range n / 3 {
				s.Report(progress.Event{Kind: progress.KindStarted, NodeID: strconv.Itoa(g) + "/" + strconv.Itoa(i)})
			}
		})
	}

	wg.Wait()
	assert.Less(t, time.Since(start), 150*time.Millisecond, "reporting does not wait for the slow subscriber")

	s.Close()

	require.Len(t, fast.got(), n)
	require.Len(t, slow.got(), n)
	require.Len(t, inline.got(), n)
	assert.Equal(t, ids(inline.got()), ids(fast.got()), "same order for every subscriber")
	assert.Equal(t, ids(inline.got()), ids(slow.got()))
	assert.Equal(t, ids(inline.got()), ids(s.Events()))
	assert.False(t, slow.closed, "the store does not close its subscribers")

	s.Report(progress.Event{Kind: progress.KindStarted, NodeID: "late"})
	assert.Len(t, fast.got(), n, "events after Close are dropped")
	s.Close() // again: no-op
}

func TestStore_Masks(t *testing.T) {
	t.Parallel()

	reg := outputpipe.NewMaskRegistry()
	reg.Add("hunter2")

	s := New(reg)
	r := &recorder{}
	s.Subscribe(r, Sync)

	base := errors.New("token hunter2 rejected")
	s.Report(progress.Event{
		Kind: progress.KindFinished, NodeID: "deploy", LabelPath: []string{"root", "deploy hunter2"},
		Cwd: "/tmp/hunter2", Err: base, Diagnostic: "bad hunter2",
	})
	s.Report(progress.Event{Kind: progress.KindSkipped, NodeID: "s", Reason: "skipped hunter2"})
	s.Report(progress.Event{Kind: progress.KindOutput, NodeID: "deploy", Chunk: "hunter2\n"})
	s.Report(progress.Event{
		Kind: progress.KindExpanded, NodeID: "f", Items: []progress.Item{{NodeID: "f/0", Label: "[hunter2]"}},
	})
	s.Close()

	for _, e := range r.got() {
		all := strings.Join(e.LabelPath, "|") + e.Cwd + e.Diagnostic + e.Reason + e.Chunk
		for _, it := range e.Items {
			all += it.Label
		}

		if e.Err != nil {
			all += e.Err.Error()
		}

		assert.NotContains(t, all, "hunter2", "%s event", e.Kind)
	}

	finished := r.got()[0]
	assert.Equal(t, []string{"root", "deploy ***"}, finished.LabelPath)
	require.ErrorIs(t, finished.Err, base, "the masked error wraps the original")

	out, dropped := s.Output("deploy")
	require.Len(t, out, 1)
	assert.Equal(t, "***\n", out[0].Chunk)
	assert.Zero(t, dropped)
}

func TestStore_MasksResultFields(t *testing.T) {
	t.Parallel()

	reg := outputpipe.NewMaskRegistry()
	reg.Add("hunter2")

	s := New(reg)

	outputs := map[string]string{"token": "hunter2"}
	s.Report(progress.Event{
		Kind: progress.KindFinished, NodeID: "deploy", Label: "deploy hunter2", Stdout: "out hunter2", Stderr: "err hunter2",
		NewCwd: "/tmp/hunter2", LogFile: "/logs/hunter2.log", Outputs: outputs,
	})
	s.Report(progress.Event{Kind: progress.KindSkipped, NodeID: "s", Stderr: "hunter2"})
	s.Close()

	got := s.Events()
	require.Len(t, got, 2)

	e := got[0]
	assert.Equal(t, "deploy ***", e.Label)
	assert.Equal(t, "out ***", e.Stdout)
	assert.Equal(t, "err ***", e.Stderr)
	assert.Equal(t, "/tmp/***", e.NewCwd)
	assert.Equal(t, "/logs/***.log", e.LogFile)
	assert.Equal(t, map[string]string{"token": "***"}, e.Outputs)
	assert.Equal(t, "hunter2", outputs["token"], "the reporter's map is not changed")
	assert.Equal(t, "***", got[1].Stderr)
}

func TestStore_OutputRing(t *testing.T) {
	t.Parallel()

	s := New(nil, WithOutputLimit(3))

	for i := range 5 {
		s.Report(progress.Event{Kind: progress.KindOutput, NodeID: "a", Chunk: strconv.Itoa(i)})
	}

	out, dropped := s.Output("a")
	assert.Equal(t, 2, dropped)
	require.Len(t, out, 3)
	assert.Equal(t, []string{"2", "3", "4"}, []string{out[0].Chunk, out[1].Chunk, out[2].Chunk})
	assert.Empty(t, s.Events(), "output is not in the lifecycle log")

	none, _ := s.Output("b")
	assert.Empty(t, none)
}

type tracer struct{ recorder }

func (t *tracer) TraceContext(nodeID string) (string, string) {
	if nodeID == "x" {
		return "00-tp", "ts"
	}

	return "", ""
}

func TestStore_TraceContext(t *testing.T) {
	t.Parallel()

	s := New(nil)
	s.Subscribe(&recorder{}, Sync)
	s.Subscribe(&tracer{}, Sync)

	tp, ts := progress.TraceContextFor(s, "x")
	assert.Equal(t, "00-tp", tp)
	assert.Equal(t, "ts", ts)

	tp, _ = progress.TraceContextFor(s, "y")
	assert.Empty(t, tp)
}

// TestStore_ConcurrentCloseWaitsForDrain checks that every Close returns only once the subscribers
// have received every event, even when another Close is draining them.
func TestStore_ConcurrentCloseWaitsForDrain(t *testing.T) {
	t.Parallel()

	s := New(nil)
	slow := &recorder{delay: 2 * time.Millisecond}
	s.Subscribe(slow, Async)

	const n = 50

	for i := range n {
		s.Report(progress.Event{Kind: progress.KindStarted, NodeID: strconv.Itoa(i)})
	}

	var wg sync.WaitGroup

	for range 3 {
		wg.Go(func() {
			s.Close()
			assert.Len(t, slow.got(), n, "Close returned before the queue was drained")
		})
	}

	wg.Wait()
}
