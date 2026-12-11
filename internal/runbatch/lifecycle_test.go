// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/signalbroker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testShell = "/bin/sh"

// sleepFunc returns a function command that waits for d or until the context is done.
func sleepFunc(label string, d time.Duration, err error) *FunctionCommand {
	return &FunctionCommand{
		BaseCommand: NewBaseCommand(label, "", RunOnSuccess, nil, nil),
		Func: func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
			select {
			case <-time.After(d):
				return FunctionCommandReturn{Err: err}
			case <-ctx.Done():
				return FunctionCommandReturn{Err: ctx.Err()}
			}
		},
	}
}

func TestParallelBatch_FailFast(t *testing.T) {
	failFast := true
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		FailFast:    &failFast,
		Commands: []Runnable{
			sleepFunc("fail", 10*time.Millisecond, errors.New("boom")),
			sleepFunc("slow1", 10*time.Second, nil),
			sleepFunc("slow2", 10*time.Second, nil),
		},
	}

	start := time.Now()
	res := batch.Run(context.Background())[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusError, res.Status)
	require.Len(t, res.Children, 3)
	assert.Equal(t, "fail", res.Children[0].Label, "children keep definition order")
	assert.Equal(t, ResultStatusError, res.Children[0].Status)
	assert.Equal(t, ResultStatusCancelled, res.Children[1].Status)
	assert.Equal(t, ResultStatusCancelled, res.Children[2].Status)
}

func TestParallelBatch_FailFastFromRunOptions(t *testing.T) {
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		Commands: []Runnable{
			sleepFunc("fail", 10*time.Millisecond, errors.New("boom")),
			sleepFunc("slow", 10*time.Second, nil),
		},
	}

	res := batch.Run(WithRunOptions(context.Background(), RunOptions{FailFast: true}))[0]
	assert.Equal(t, ResultStatusCancelled, res.Children[1].Status)

	// The batch's own setting takes precedence over the run-wide default.
	off := false
	batch.FailFast = &off
	batch.Commands = []Runnable{
		sleepFunc("fail", 10*time.Millisecond, errors.New("boom")),
		sleepFunc("quick", 100*time.Millisecond, nil),
	}
	res = batch.Run(WithRunOptions(context.Background(), RunOptions{FailFast: true}))[0]
	assert.Equal(t, ResultStatusSuccess, res.Children[1].Status)
}

func TestParallelBatch_NoFailFastWaitsForAll(t *testing.T) {
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		Commands: []Runnable{
			sleepFunc("fail", 10*time.Millisecond, errors.New("boom")),
			sleepFunc("ok", 100*time.Millisecond, nil),
		},
	}

	res := batch.Run(context.Background())[0]
	assert.Equal(t, ResultStatusError, res.Status)
	assert.Equal(t, ResultStatusSuccess, res.Children[1].Status)
}

func TestParallelBatch_MaxParallel(t *testing.T) {
	var running, peak atomic.Int32

	counting := func(label string) *FunctionCommand {
		return &FunctionCommand{
			BaseCommand: NewBaseCommand(label, "", RunOnSuccess, nil, nil),
			Func: func(_ context.Context, _ string, _ ...string) FunctionCommandReturn {
				n := running.Add(1)

				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}

				time.Sleep(50 * time.Millisecond)
				running.Add(-1)

				return FunctionCommandReturn{}
			},
		}
	}

	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		MaxParallel: 2,
		Commands:    []Runnable{counting("a"), counting("b"), counting("c"), counting("d"), counting("e")},
	}

	res := batch.Run(context.Background())[0]

	assert.Equal(t, ResultStatusSuccess, res.Status)
	assert.Len(t, res.Children, 5)
	assert.EqualValues(t, 2, peak.Load())
}

func TestParallelBatch_FailFastCancelsQueuedChildren(t *testing.T) {
	failFast := true
	started := atomic.Bool{}
	never := &FunctionCommand{
		BaseCommand: NewBaseCommand("queued", "", RunOnSuccess, nil, nil),
		Func: func(_ context.Context, _ string, _ ...string) FunctionCommandReturn {
			started.Store(true)
			return FunctionCommandReturn{}
		},
	}
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		MaxParallel: 1,
		FailFast:    &failFast,
		Commands:    []Runnable{sleepFunc("fail", 10*time.Millisecond, errors.New("boom")), never},
	}

	res := batch.Run(context.Background())[0]

	// With one slot, "queued" either never started or started after the failure was handled;
	// in the first case it must be recorded as cancelled.
	if !started.Load() {
		assert.Equal(t, ResultStatusCancelled, res.Children[1].Status)
	}
}

func TestSerialBatch_Timeout(t *testing.T) {
	batch := &SerialBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		Commands: []Runnable{
			sleepFunc("first", 10*time.Second, nil),
			sleepFunc("second", time.Millisecond, nil),
		},
	}
	batch.Timeout = 100 * time.Millisecond

	start := time.Now()
	res := batch.Run(context.Background())[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
	require.ErrorIs(t, res.Error, ErrTimeoutExceeded)
	require.Len(t, res.Children, 2, "commands that did not run are still recorded")
	assert.Equal(t, ResultStatusTimedOut, res.Children[0].Status)
	assert.Equal(t, ResultStatusTimedOut, res.Children[1].Status)
}

func TestSerialBatch_CleanupRunsAfterTimedOutBatch(t *testing.T) {
	inner := &SerialBatch{
		BaseCommand: NewBaseCommand("inner", "", RunOnSuccess, nil, nil),
		Commands:    []Runnable{sleepFunc("slow", 10*time.Second, nil)},
	}
	inner.Timeout = 50 * time.Millisecond

	cleanup := sleepFunc("cleanup", time.Millisecond, nil)
	cleanup.RunsOnCondition = RunOnError

	outer := &SerialBatch{
		BaseCommand: NewBaseCommand("outer", "", RunOnAlways, nil, nil),
		Commands:    []Runnable{inner, cleanup},
	}

	res := outer.Run(context.Background())[0]

	require.Len(t, res.Children, 2)
	assert.Equal(t, ResultStatusTimedOut, res.Children[0].Status)
	assert.Equal(t, ResultStatusSuccess, res.Children[1].Status, "runs_on_condition: error runs after a timeout")
}

func TestSerialBatch_TimeoutThroughNestedBatch(t *testing.T) {
	inner := &ParallelBatch{
		BaseCommand: NewBaseCommand("inner", "", RunOnSuccess, nil, nil),
		Commands:    []Runnable{sleepFunc("slow", 10*time.Second, nil)},
	}
	outer := &SerialBatch{
		BaseCommand: NewBaseCommand("outer", "", RunOnAlways, nil, nil),
		Commands:    []Runnable{inner},
	}
	outer.Timeout = 50 * time.Millisecond

	res := outer.Run(context.Background())[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status, "the batch whose timeout expired reports it")
	require.ErrorIs(t, res.Error, ErrTimeoutExceeded)
}

func TestFunctionCommand_DefaultCommandTimeout(t *testing.T) {
	cmd := sleepFunc("slow", 10*time.Second, nil)

	res := cmd.Run(WithRunOptions(context.Background(), RunOptions{CommandTimeout: 50 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestFunctionCommand_ContextErrorKeepsStopReason(t *testing.T) {
	// The function returns ctx.Err() as soon as the context is done, racing with ctx.Done() in Run.
	for range 20 {
		cmd := sleepFunc("slow", 10*time.Second, nil)
		cmd.Timeout = 5 * time.Millisecond

		res := cmd.Run(context.Background())[0]
		require.Equal(t, ResultStatusTimedOut, res.Status)
	}
}

func TestForEachCommand_TimeoutCoversDiscovery(t *testing.T) {
	fe := NewForEachCommand(NewBaseCommand("each", "", RunOnSuccess, nil, nil),
		func(ctx context.Context, _ string) ([]string, error) {
			<-ctx.Done()

			return nil, ctx.Err()
		}, ForEachParallel, []Runnable{sleepFunc("x", time.Millisecond, nil)})
	fe.Timeout = 50 * time.Millisecond

	res := fe.Run(context.Background())[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestForEachCommand_TimeoutCoversItems(t *testing.T) {
	fe := NewForEachCommand(NewBaseCommand("each", "", RunOnSuccess, nil, nil),
		func(_ context.Context, _ string) ([]string, error) { return []string{"a", "b"}, nil },
		ForEachParallel, []Runnable{sleepFunc("slow", 10*time.Second, nil)})
	fe.Timeout = 50 * time.Millisecond

	res := fe.Run(context.Background())[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func interruptibleCtx(t *testing.T) (context.Context, func()) {
	t.Helper()

	ctx := signalbroker.WithInterruptNotifier(context.Background())
	ctx, cancel := context.WithCancel(ctx)
	sigCh := make(chan os.Signal, 1)
	watchDone := make(chan struct{})

	go func() {
		defer close(watchDone)

		signalbroker.Watch(ctx, sigCh, cancel)
	}()

	t.Cleanup(func() {
		close(sigCh) // stops Watch
		<-watchDone
		cancel()
	})

	return ctx, func() { sigCh <- os.Interrupt }
}

func TestParallelBatch_InterruptCancelsQueuedChildren(t *testing.T) {
	ctx, interrupt := interruptibleCtx(t)

	// Whichever child gets the single slot waits for the interrupt; the other one is queued.
	waitForInterrupt := func(label string) *FunctionCommand {
		return &FunctionCommand{
			BaseCommand: NewBaseCommand(label, "", RunOnSuccess, nil, nil),
			Func: func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
				<-signalbroker.Interrupted(ctx)

				return FunctionCommandReturn{Err: errors.New("interrupted")}
			},
		}
	}
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		MaxParallel: 1,
		Commands:    []Runnable{waitForInterrupt("a"), waitForInterrupt("b")},
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		interrupt()
	}()

	res := batch.Run(ctx)[0]

	require.Len(t, res.Children, 2)

	statuses := []ResultStatus{res.Children[0].Status, res.Children[1].Status}
	assert.ElementsMatch(t, []ResultStatus{ResultStatusError, ResultStatusCancelled}, statuses)

	for _, c := range res.Children {
		if c.Status == ResultStatusCancelled {
			require.ErrorIs(t, c.Error, ErrInterrupted)
		}
	}
}

func TestSerialBatch_InterruptStopsRemainingCommands(t *testing.T) {
	ctx, interrupt := interruptibleCtx(t)

	var alwaysRan atomic.Bool

	first := &FunctionCommand{
		BaseCommand: NewBaseCommand("first", "", RunOnSuccess, nil, nil),
		Func: func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
			interrupt()

			deadline := time.Now().Add(5 * time.Second)
			for !signalbroker.IsInterrupted(ctx) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}

			return FunctionCommandReturn{}
		},
	}
	always := &FunctionCommand{
		BaseCommand: NewBaseCommand("cleanup", "", RunOnAlways, nil, nil),
		Func: func(context.Context, string, ...string) FunctionCommandReturn {
			alwaysRan.Store(true)

			return FunctionCommandReturn{}
		},
	}

	batch := &SerialBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnSuccess, nil, nil),
		Commands:    []Runnable{first, always},
	}

	res := batch.Run(ctx)[0]

	assert.False(t, alwaysRan.Load(), "no command may start after an interrupt")
	require.Len(t, res.Children, 2)
	assert.Equal(t, ResultStatusCancelled, res.Children[1].Status)
	require.ErrorIs(t, res.Children[1].Error, ErrInterrupted)
	assert.Equal(t, ResultStatusCancelled, res.Status)
}

func TestRunOptions_InterruptCancelsProcessQueue(t *testing.T) {
	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctx, RunOptions{MaxProcesses: 1})
	opts := runOptionsFrom(ctx)

	release, err := opts.acquireProcess(ctx)
	require.NoError(t, err)

	defer release()

	errCh := make(chan error, 1)

	go func() {
		_, err := opts.acquireProcess(ctx)
		errCh <- err
	}()

	interrupt()

	select {
	case err := <-errCh:
		require.ErrorIs(t, err, ErrInterrupted)
	case <-time.After(5 * time.Second):
		t.Fatal("queued process was not cancelled by the interrupt")
	}
}

func TestCappedBuffer(t *testing.T) {
	b := newCappedBuffer(5)

	n, err := b.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	n, err = b.Write([]byte("defgh"))
	require.NoError(t, err)
	assert.Equal(t, 5, n, "writes always report the full length so the writer isn't blocked")

	_, _ = b.Write([]byte("ijk"))

	out, err := b.Result()
	require.ErrorIs(t, err, ErrBufferOverflow)
	assert.Equal(t, "abcde", string(out))

	ok := newCappedBuffer(5)
	_, _ = ok.Write([]byte("abcde"))
	out, err = ok.Result()
	require.NoError(t, err)
	assert.Equal(t, "abcde", string(out))
}

func TestResultStatus_NewStatuses(t *testing.T) {
	assert.Equal(t, "timed-out", ResultStatusTimedOut.String())
	assert.Equal(t, "cancelled", ResultStatusCancelled.String())
	assert.True(t, Results{{Status: ResultStatusTimedOut}}.HasError())
	assert.False(t, Results{{Status: ResultStatusCancelled}}.HasError())

	var buf bytes.Buffer

	in := Results{{Label: "t", Status: ResultStatusTimedOut}, {Label: "c", Status: ResultStatusCancelled}}
	require.NoError(t, in.WriteBinary(&buf))

	var out Results

	require.NoError(t, gob.NewDecoder(&buf).Decode(&out))
	assert.Equal(t, ResultStatusTimedOut, out[0].Status)
	assert.Equal(t, ResultStatusCancelled, out[1].Status)
}

func TestResultFormatter_NewStatuses(t *testing.T) {
	var buf bytes.Buffer

	res := Results{
		{Label: "slow", Status: ResultStatusTimedOut, ExitCode: -1, Error: timeoutError(time.Minute)},
		{Label: "sibling", Status: ResultStatusCancelled, ExitCode: -1, Error: ErrFailFast},
	}
	require.NoError(t, res.WriteText(&buf))

	out := buf.String()
	assert.Contains(t, out, "⏱")
	assert.Contains(t, out, "timed out after 1m0s")
	assert.Contains(t, out, "⊘")
	assert.Contains(t, out, "fail_fast")
}
