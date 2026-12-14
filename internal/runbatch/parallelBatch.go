// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

var _ Runnable = (*ParallelBatch)(nil)

const (
	// ParallelBatchType is the type identifier for ParallelBatch runnables.
	ParallelBatchType = "ParallelBatch"
)

// ParallelBatch represents a collection of commands, which can be run in parallel.
type ParallelBatch struct {
	*BaseCommand
	Commands []Runnable // The commands or nested batches to run
	// MaxParallel limits how many children run at once. Zero means no limit.
	MaxParallel int
	// FailFast cancels the remaining children when one fails.
	// Nil means use the run-wide default (RunOptions.FailFast).
	FailFast *bool
	// startedAt, if set, is used as the start time instead of when Run is called.
	// A foreach sets it on the batch it generates, so the time spent listing items counts.
	startedAt time.Time
	// inheritedTimeout, if set, is treated as the batch's own timeout. A foreach sets it on the
	// batch it generates, so the batch reports the foreach timeout as timed out.
	inheritedTimeout error
}

// Run implements the Runnable interface for ParallelBatch.
func (b *ParallelBatch) Run(ctx context.Context) Results {
	ctx = ensureRunOptions(ctx)

	start := b.startedAt
	if start.IsZero() {
		start = time.Now()
	}

	label := FullLabel(b)
	logger := ctxlog.Logger(ctx).
		With("label", label).
		With("runnableType", "ParallelBatch")

	ctx, cancelTimeout, ownTimeout := withTimeout(ctx, b.Timeout)
	defer cancelTimeout()

	// Services started in this batch run until it ends.
	ctx, services := withServiceScope(ctx)
	defer services.stopAll(ctx)

	if ownTimeout == nil {
		ownTimeout = b.inheritedTimeout
	}

	failFast := runOptionsFrom(ctx).FailFast
	if b.FailFast != nil {
		failFast = *b.FailFast
	}

	// Cancelled with ErrFailFast when fail-fast is on and a child fails.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	// Report that this batch is starting if we have a reporter
	if rep := b.GetProgressReporter(); rep != nil {
		ReportBatchStarted(rep, b.Label, "parallel", b.GetType())
	}

	// Propagate reporter to child commands
	PropagateReporterToChildren(b.GetProgressReporter(), b.Label, b.Commands)

	for _, cmd := range b.Commands {
		cmd.InheritEnv(b.Env)

		logger.Debug("setting environment for child commands",
			"commandLabel", cmd.GetLabel(),
			"env", runOptionsFrom(ctx).maskEnv(b.Env))
	}

	var sem chan struct{}
	if b.MaxParallel > 0 {
		sem = make(chan struct{}, b.MaxParallel)
	}

	// Results are stored by index so they keep the order of the definition.
	childResults := make([]Results, len(b.Commands))
	wg := &sync.WaitGroup{}

	for i, cmd := range b.Commands {
		wg.Add(1)

		go func(i int, c Runnable) {
			defer wg.Done()

			if sem != nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
				case <-signalbroker.Interrupted(ctx):
				}
			}

			if reason := notStartedReason(ctx); reason != nil {
				r := stoppedResultFor(c, statusForStopCause(reason), reason)
				ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{r},
					"", "Command stopped before it started")

				childResults[i] = Results{r}

				return
			}

			// Every child sees what was exported before the batch started, never what its siblings export.
			if r := checkRun(ctx, c, CommandStatus{State: ResultStatusSuccess}, false, ""); r != nil {
				recordOutcome(ctx, Results{r})

				childResults[i] = Results{r}

				// An if expression that could not be evaluated is a failure, so fail-fast applies.
				if failFast && childResults[i].HasError() {
					cancel(ErrFailFast)
				}

				return
			}

			r := c.Run(ctx)
			recordOutcome(ctx, r)
			childResults[i] = r

			if failFast && r.HasError() {
				logger.Debug("child failed, cancelling remaining children (fail_fast)", "child", c.GetLabel())
				cancel(ErrFailFast)
			}
		}(i, cmd)
	}

	wg.Wait()

	children := slices.Concat(childResults...)

	// Stop the services first: one that exited on its own fails the batch.
	services.stopAll(ctx)

	status, err := batchOutcome(ctx, children, ownTimeout)

	res := Results{&Result{
		Label:    b.Label,
		Children: children,
		Status:   status,
		Error:    err,
		Cwd:      b.GetCwd(),
		Type:     b.GetType(),
	}}
	if status != ResultStatusSuccess {
		res[0].ExitCode = -1
	}

	res[0].exports = mergeChildExports(childResults)

	res[0].markTimes(start)

	// Report completion based on results if we have a reporter
	if rep := b.GetProgressReporter(); rep != nil {
		ReportExecutionComplete(ctx, rep, b.Label, res,
			"Parallel batch completed successfully",
			"Parallel batch failed")
	}

	return res
}

// SetProgressReporter sets the progress reporter and propagates it to all child commands.
func (b *ParallelBatch) SetProgressReporter(reporter progress.Reporter) {
	b.BaseCommand.SetProgressReporter(reporter)
	// Note: We don't propagate here as it's done in Run() with a child reporter
}

// GetType returns the type of the runnable (e.g., "Command", "SerialBatch", "ParallelBatch", etc.).
func (b *ParallelBatch) GetType() string {
	return ParallelBatchType
}
