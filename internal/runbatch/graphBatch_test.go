// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errGraphTestFailure = errors.New("graph test failure")

// timeline records when each function command started and finished.
type timeline struct {
	mu         sync.Mutex
	start, end map[string]time.Time
	running    atomic.Int32
	maxRunning atomic.Int32
	runCount   atomic.Int32
}

func newTimeline() *timeline {
	return &timeline{start: map[string]time.Time{}, end: map[string]time.Time{}}
}

func (tl *timeline) fn(name string, d time.Duration, err error) FunctionCommandFunc {
	return func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
		n := tl.running.Add(1)
		for {
			m := tl.maxRunning.Load()
			if n <= m || tl.maxRunning.CompareAndSwap(m, n) {
				break
			}
		}

		tl.runCount.Add(1)
		tl.mu.Lock()
		tl.start[name] = time.Now()
		tl.mu.Unlock()

		defer func() {
			tl.running.Add(-1)
			tl.mu.Lock()
			tl.end[name] = time.Now()
			tl.mu.Unlock()
		}()

		select {
		case <-time.After(d):
		case <-ctx.Done():
			return FunctionCommandReturn{Err: ctx.Err()}
		}

		return FunctionCommandReturn{Err: err}
	}
}

func (tl *timeline) times(name string) (time.Time, time.Time) {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	return tl.start[name], tl.end[name]
}

func (tl *timeline) ran(name string) bool {
	s, _ := tl.times(name)

	return !s.IsZero()
}

type nodeConfig struct {
	deps []string
	cond RunCondition
	err  error
}

type nodeOpt func(*nodeConfig)

func withDeps(ids ...string) nodeOpt {
	return func(c *nodeConfig) { c.deps = ids }
}

func withCondition(cond RunCondition) nodeOpt {
	return func(c *nodeConfig) { c.cond = cond }
}

func withErr(err error) nodeOpt {
	return func(c *nodeConfig) { c.err = err }
}

// node makes a function command named name, with id name, that runs for d.
func (tl *timeline) node(name string, d time.Duration, opts ...nodeOpt) *FunctionCommand {
	cfg := nodeConfig{cond: RunOnSuccess}
	for _, o := range opts {
		o(&cfg)
	}

	f := &FunctionCommand{
		BaseCommand: NewBaseCommand(name, "", cfg.cond, nil, nil),
		Func:        tl.fn(name, d, cfg.err),
	}
	f.ID = name
	f.DependsOn = cfg.deps

	return f
}

func newGraph(label string, cmds ...Runnable) *GraphBatch {
	g := &GraphBatch{
		BaseCommand: NewBaseCommand(label, "", RunOnAlways, nil, nil),
		Commands:    cmds,
	}
	for _, c := range cmds {
		c.SetParent(g)
	}

	return g
}

func resultByLabel(t *testing.T, res Results, label string) *Result {
	t.Helper()

	for _, r := range res {
		if r.Label == label {
			return r
		}
	}

	require.Failf(t, "result not found", "label %q", label)

	return nil
}

// TestGraphBatch_StartsWhenDependenciesFinish is the acceptance test of issue #62:
// B needs A, C needs A and X, and X is independent and slow.
func TestGraphBatch_StartsWhenDependenciesFinish(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph",
		tl.node("a", 100*time.Millisecond),
		tl.node("x", 400*time.Millisecond),
		tl.node("b", 50*time.Millisecond, withDeps("a")),
		tl.node("c", 10*time.Millisecond, withDeps("a", "x")),
	)
	require.NoError(t, g.Validate())

	res := g.Run(context.Background())
	require.Len(t, res, 1)
	assert.Equal(t, ResultStatusSuccess, res[0].Status)

	aStart, aEnd := tl.times("a")
	xStart, xEnd := tl.times("x")
	bStart, _ := tl.times("b")
	cStart, _ := tl.times("c")

	assert.True(t, xStart.Before(aEnd), "x runs in parallel with a")
	assert.False(t, bStart.Before(aEnd), "b starts after a")
	assert.True(t, bStart.Before(xEnd), "b starts before x finishes")
	assert.False(t, cStart.Before(aEnd), "c starts after a")
	assert.False(t, cStart.Before(xEnd), "c starts after x")
	assert.WithinDuration(t, aStart, xStart, 50*time.Millisecond)

	labels := make([]string, 0, len(res[0].Children))
	for _, c := range res[0].Children {
		labels = append(labels, c.Label)
	}

	assert.Equal(t, []string{"a", "x", "b", "c"}, labels, "results keep definition order")
}

func TestGraphBatch_FailedDependency(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph",
		tl.node("a", 0, withErr(errGraphTestFailure)),
		tl.node("b", 0, withDeps("a")),
		tl.node("c", 0, withDeps("b")),
		tl.node("always", 0, withDeps("a"), withCondition(RunOnAlways)),
		tl.node("onerror", 0, withDeps("a"), withCondition(RunOnError)),
		tl.node("independent", 0),
		tl.node("onerror-root", 0, withCondition(RunOnError)),
	)

	res := g.Run(context.Background())
	require.Len(t, res, 1)
	assert.Equal(t, ResultStatusError, res[0].Status)

	b := resultByLabel(t, res[0].Children, "b")
	assert.Equal(t, ResultStatusSkipped, b.Status)
	require.ErrorIs(t, b.Error, ErrSkipOnError)

	c := resultByLabel(t, res[0].Children, "c")
	assert.Equal(t, ResultStatusSkipped, c.Status, "the skip passes down the chain")

	assert.False(t, tl.ran("b"))
	assert.False(t, tl.ran("c"))
	assert.True(t, tl.ran("always"))
	assert.True(t, tl.ran("onerror"))
	assert.True(t, tl.ran("independent"), "a failure does not affect commands that do not depend on it")
	assert.False(t, tl.ran("onerror-root"), "a command with no dependencies sees a success status")
}

func TestGraphBatch_MaxParallel(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph",
		// b is first so its goroutine waits for a; it must not hold the only slot while waiting.
		tl.node("b", 20*time.Millisecond, withDeps("a")),
		tl.node("a", 20*time.Millisecond),
		tl.node("c", 20*time.Millisecond),
	)
	g.MaxParallel = 1

	done := make(chan Results)

	go func() { done <- g.Run(context.Background()) }()

	select {
	case res := <-done:
		assert.Equal(t, ResultStatusSuccess, res[0].Status)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "graph deadlocked")
	}

	assert.Equal(t, int32(1), tl.maxRunning.Load())
	assert.Equal(t, int32(3), tl.runCount.Load())
}

func TestGraphBatch_FailFast(t *testing.T) {
	tl := newTimeline()
	failFast := true
	g := newGraph("graph",
		tl.node("a", 10*time.Millisecond, withErr(errGraphTestFailure)),
		tl.node("x", 5*time.Second),
		tl.node("b", 0, withDeps("x"), withCondition(RunOnAlways)),
	)
	g.FailFast = &failFast

	start := time.Now()
	res := g.Run(context.Background())

	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Equal(t, ResultStatusError, res[0].Status)
	assert.Equal(t, ResultStatusCancelled, resultByLabel(t, res[0].Children, "x").Status)

	b := resultByLabel(t, res[0].Children, "b")
	assert.Equal(t, ResultStatusCancelled, b.Status)
	require.ErrorIs(t, b.Error, ErrFailFast)
	assert.False(t, tl.ran("b"))
}

func TestGraphBatch_Timeout(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph",
		tl.node("a", 5*time.Second),
		tl.node("b", 0, withDeps("a")),
	)
	g.Timeout = 100 * time.Millisecond

	res := g.Run(context.Background())
	assert.Equal(t, ResultStatusTimedOut, res[0].Status)
	require.ErrorIs(t, res[0].Error, ErrTimeoutExceeded)
	assert.False(t, tl.ran("b"))
}

func TestGraphBatch_Validate(t *testing.T) {
	tl := newTimeline()

	tests := []struct {
		name    string
		cmds    []Runnable
		wantErr error
		msg     string
	}{
		{
			name:    "duplicate id",
			cmds:    []Runnable{tl.node("a", 0), tl.node("a", 0)},
			wantErr: ErrDuplicateID,
			msg:     `"a" is used by both`,
		},
		{
			name:    "unknown id",
			cmds:    []Runnable{tl.node("a", 0, withDeps("nope"))},
			wantErr: ErrUnknownDependency,
			msg:     `"a" depends on "nope"`,
		},
		{
			name:    "cycle",
			cmds:    []Runnable{tl.node("a", 0, withDeps("b")), tl.node("b", 0, withDeps("c")), tl.node("c", 0, withDeps("a"))},
			wantErr: ErrDependencyCycle,
			msg:     "a → b → c → a",
		},
		{
			name:    "self dependency",
			cmds:    []Runnable{tl.node("a", 0, withDeps("a"))},
			wantErr: ErrDependencyCycle,
			msg:     "a → a",
		},
		{
			name: "cycle not reachable from the first command",
			cmds: []Runnable{
				tl.node("a", 0),
				tl.node("b", 0, withDeps("a", "c")),
				tl.node("c", 0, withDeps("b")),
			},
			wantErr: ErrDependencyCycle,
			msg:     "b → c → b",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newGraph("g", tc.cmds...).Validate()
			require.ErrorIs(t, err, tc.wantErr)
			assert.Contains(t, err.Error(), tc.msg)
		})
	}

	t.Run("run validates when Validate was not called", func(t *testing.T) {
		res := newGraph("g", tl.node("a", 0, withDeps("a"))).Run(context.Background())
		assert.Equal(t, ResultStatusError, res[0].Status)
		require.ErrorIs(t, res[0].Error, ErrDependencyCycle)
		assert.False(t, tl.ran("a"))
	})

	t.Run("commands without ids are allowed", func(t *testing.T) {
		f := &FunctionCommand{BaseCommand: NewBaseCommand("no-id", "", RunOnSuccess, nil, nil)}
		require.NoError(t, newGraph("g", f, tl.node("a", 0)).Validate())
	})
}

func TestGraphBatch_ContainsForEach(t *testing.T) {
	tl := newTimeline()

	items := []string{"one", "two", "three"}

	var lastItemEnd atomic.Int64

	itemCmd := &FunctionCommand{
		BaseCommand: NewBaseCommand("item", "", RunOnSuccess, nil, nil),
		Func: func(_ context.Context, _ string, _ ...string) FunctionCommandReturn {
			time.Sleep(50 * time.Millisecond)

			now := time.Now().UnixNano()

			for {
				old := lastItemEnd.Load()
				if now <= old || lastItemEnd.CompareAndSwap(old, now) {
					break
				}
			}

			return FunctionCommandReturn{}
		},
	}

	fe := NewForEachCommand(NewBaseCommand("foreach", "", RunOnSuccess, nil, nil),
		func(_ context.Context, _ string) ([]string, error) { return items, nil },
		ForEachParallel, []Runnable{itemCmd})
	fe.ID = "each"
	itemCmd.SetParent(fe)

	g := newGraph("graph", fe, tl.node("after", 0, withDeps("each")))

	res := g.Run(context.Background())
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	afterStart, _ := tl.times("after")
	assert.GreaterOrEqual(t, afterStart.UnixNano(), lastItemEnd.Load(), "dependent starts after every item")
}

func TestGraphBatch_InsideForEach(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph",
		tl.node("a", 10*time.Millisecond),
		tl.node("b", 0, withDeps("a")),
	)
	require.NoError(t, g.Validate())

	fe := NewForEachCommand(NewBaseCommand("foreach", "", RunOnAlways, nil, nil),
		func(_ context.Context, _ string) ([]string, error) { return []string{"1", "2"}, nil },
		ForEachSerial, []Runnable{g})
	g.SetParent(fe)

	res := fe.Run(context.Background())
	require.False(t, res.HasError())
	assert.Equal(t, int32(4), tl.runCount.Load())
}

func TestGraphBatch_Nested(t *testing.T) {
	tl := newTimeline()
	inner := newGraph("inner",
		tl.node("i1", 20*time.Millisecond),
		tl.node("i2", 0, withDeps("i1")),
	)
	inner.ID = "inner"

	outer := newGraph("outer", inner, tl.node("after", 0, withDeps("inner")))

	res := outer.Run(context.Background())
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	_, i2End := tl.times("i2")
	afterStart, _ := tl.times("after")
	assert.False(t, afterStart.Before(i2End))
}

func TestCloneRunnable_GraphBatch(t *testing.T) {
	tl := newTimeline()
	g := newGraph("graph", tl.node("a", 0), tl.node("b", 0, withDeps("a")))
	g.ID = "g"
	require.NoError(t, g.Validate())

	c, ok := cloneRunnable(g).(*GraphBatch)
	require.True(t, ok)
	assert.Equal(t, g.deps, c.deps)
	assert.Equal(t, "g", c.ID)

	for _, child := range c.Commands {
		assert.Same(t, c, child.GetParent())
	}

	c.deps[1][0] = 99
	assert.Equal(t, 0, g.deps[1][0], "deps are deep copied")
}

// fixedResultCmd returns a fixed result, to stand in for an OS command whose exit code was
// allowed by success_exit_codes or skip_exit_codes.
type fixedResultCmd struct {
	*BaseCommand
	exitCode int
	err      error
}

func (f *fixedResultCmd) Run(_ context.Context) Results {
	return Results{&Result{Label: f.Label, Status: ResultStatusSuccess, ExitCode: f.exitCode, Error: f.err}}
}

func TestGraphBatch_SuccessfulDependencyKeepsExitCodeAndError(t *testing.T) {
	tl := newTimeline()

	skipper := &fixedResultCmd{BaseCommand: NewBaseCommand("skipper", "", RunOnSuccess, nil, nil), err: ErrSkipIntentional}
	skipper.ID = "skipper"

	allowed := &fixedResultCmd{BaseCommand: NewBaseCommand("allowed", "", RunOnSuccess, nil, nil), exitCode: 2}
	allowed.ID = "allowed"

	onTwo := tl.node("on-two", 0, withDeps("allowed"), withCondition(RunOnExitCodes))
	onTwo.RunsOnExitCodes = []int{2}

	g := newGraph("graph",
		skipper,
		allowed,
		tl.node("after-skip", 0, withDeps("allowed", "skipper")),
		onTwo,
		tl.node("after-allowed", 0, withDeps("allowed")),
	)

	res := g.Run(context.Background())
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	afterSkip := resultByLabel(t, res[0].Children, "after-skip")
	assert.Equal(t, ResultStatusSkipped, afterSkip.Status, "an intentional skip skips its dependents")
	require.ErrorIs(t, afterSkip.Error, ErrSkipIntentional)
	assert.False(t, tl.ran("after-skip"))

	assert.True(t, tl.ran("on-two"), "exit-codes sees the allowed exit code of its dependency")
	assert.True(t, tl.ran("after-allowed"), "a success with an allowed nonzero exit code still counts as success")
}

// With max_parallel and fail-fast, a failing child cancels the batch before it gives up its slot,
// so no queued sibling starts after the failure.
func TestGraphBatch_FailFastWithMaxParallel(t *testing.T) {
	failFast := true

	for range 25 {
		tl := newTimeline()
		g := newGraph("graph",
			tl.node("fail", 0, withErr(errGraphTestFailure)),
			tl.node("b", 0),
			tl.node("c", 0),
			tl.node("d", 0),
		)
		g.MaxParallel = 1
		g.FailFast = &failFast

		res := g.Run(context.Background())
		require.Equal(t, ResultStatusError, res[0].Status)

		_, failEnd := tl.times("fail")

		for _, name := range []string{"b", "c", "d"} {
			if start, _ := tl.times(name); !start.IsZero() {
				assert.True(t, start.Before(failEnd), "%s started after the failing command finished", name)
			}
		}
	}
}
