// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"slices"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

var _ Runnable = (*SerialBatch)(nil)

const (
	// SerialBatchType is the type identifier for SerialBatch runnables.
	SerialBatchType = "SerialBatch"
)

// SerialBatch represents a collection of commands, which are run serially.
type SerialBatch struct {
	*BaseCommand
	Commands []Runnable // The commands or nested batches to run
	// startedAt, if set, is used as the start time instead of when Run is called.
	// A foreach sets it on the batch it generates, so the time spent listing items counts.
	startedAt time.Time
	// inheritedTimeout, if set, is treated as the batch's own timeout. A foreach sets it on the
	// batch it generates, so the batch reports the foreach timeout as timed out.
	inheritedTimeout error
	// scopeEnv, if set, is added to the environment the children inherit. A foreach sets ITEM
	// this way on the batch it generates for each item; a command's own env still wins.
	scopeEnv map[string]string
}

// Run implements the Runnable interface for SerialBatch.
func (b *SerialBatch) Run(ctx context.Context) Results {
	ctx = ensureRunOptions(ctx)

	// The children resolve their working directory against the batch's.
	cwd := cwdFor(ctx, b)
	ctx = withCwd(ctx, cwd)

	start := b.startedAt
	if start.IsZero() {
		start = time.Now()
	}

	label := FullLabel(b)
	logger := ctxlog.Logger(ctx).
		With("label", label).
		With("runnableType", "SerialBatch")

	ctx, cancelTimeout, ownTimeout := withTimeout(ctx, b.Timeout)
	defer cancelTimeout()

	// Services started in this batch run until it ends.
	ctx, services := withServiceScope(ctx)
	defer services.stopAll(ctx)

	if ownTimeout == nil {
		ownTimeout = b.inheritedTimeout
	}

	// Report that this batch is starting if we have a reporter
	if rep := b.GetProgressReporter(); rep != nil {
		ReportBatchStarted(rep, b.Label, "serial", b.GetType())
	}

	// Propagate reporter to child commands
	PropagateReporterToChildren(b.GetProgressReporter(), b.Label, b.Commands)

	results := make(Results, 0, len(b.Commands))
	// runCwd is the working directory the children run in; a copycwdtotemp changes it for the
	// commands after it.
	runCwd := cwd
	scope := scopeFrom(ctx)

	if len(b.scopeEnv) > 0 {
		scope = scope.With(&Exports{Env: b.scopeEnv})
	}

	var exports []*Exports

	prevState := CommandStatus{
		State:    ResultStatusSuccess,
		ExitCode: 0,
		Err:      nil,
	}

OuterLoop:
	for i, cmd := range slices.All(b.Commands) {
		// Stop when the context is done, or porch has been interrupted (the first Ctrl-C
		// doesn't cancel the context). Nothing else starts, even runs_on_condition: always.
		reason := notStartedReason(ctx)

		switch {
		case reason != nil:
			// Record the commands that will not run, rather than dropping them from the results.
			for _, rem := range b.Commands[i:] {
				remCtx := withCwd(ctx, runCwd)

				var r *Result
				if ctx.Err() != nil {
					r = stoppedResult(remCtx, rem)
				} else {
					r = stoppedResultFor(remCtx, rem, statusForStopCause(reason), reason)
				}

				ReportExecutionComplete(ctx, rem.GetProgressReporter(), rem.GetLabel(), Results{r},
					"", "Command stopped before it started")

				results = append(results, r)
			}

			break OuterLoop
		default:
			childCtx := withCwd(withScope(ctx, scope), runCwd)

			if r := checkRun(childCtx, cmd, prevState, true, "Command skipped due to previous error"); r != nil {
				recordOutcome(ctx, Results{r})

				// A skipped command leaves the previous state as it was; one whose if expression
				// could not be evaluated failed, so the commands after it see the failure.
				if r.Status != ResultStatusSkipped {
					prevState = CommandStatus{State: r.Status, ExitCode: r.ExitCode, Err: r.Error}
				}

				results = append(results, r)

				continue OuterLoop
			}

			childResults := cmd.Run(childCtx)
			recordOutcome(ctx, childResults)

			// What the command exported is seen by the commands after it.
			scope = scope.With(exportsOf(childResults))
			exports = append(exports, exportsOf(childResults))

			// A command that skipped itself leaves the previous state as it was, so the rest of the
			// batch runs as if it had not run.
			// The same goes for one whose if expression turned false while it waited for a process slot.
			if !skippedWithoutRunning(childResults[0]) {
				prevState.State = childResults[0].Status
				prevState.ExitCode = childResults[0].ExitCode
				prevState.Err = childResults[0].Error
			}

			if newCwd := childResults[0].newCwd; newCwd != "" && i < len(b.Commands)-1 {
				logger.Debug("newCwd is set, the remaining commands in the batch run in it",
					"newCwd", newCwd,
				)

				runCwd = newCwd
			}

			results = slices.Concat(results, childResults)
		}
	}

	// Stop the services first: one that exited on its own fails the batch.
	services.stopAll(ctx)

	status, err := batchOutcome(ctx, results, ownTimeout)

	res := Results{&Result{
		Label:    b.Label,
		ExitCode: 0,
		Error:    err,
		StdOut:   nil,
		StdErr:   nil,
		Children: results,
		Status:   status,
		Cwd:      cwd,
		Type:     b.GetType(),
	}}
	if status != ResultStatusSuccess {
		res[0].ExitCode = -1
	}

	res[0].exports = mergeExports(exports...)

	res[0].markTimes(start)

	// Report completion based on results if we have a reporter
	if rep := b.GetProgressReporter(); rep != nil {
		ReportExecutionComplete(ctx, rep, b.Label, res,
			"Serial batch completed successfully",
			"Serial batch failed")
	}

	return res
}

// SetProgressReporter sets the progress reporter and propagates it to all child commands.
func (b *SerialBatch) SetProgressReporter(reporter progress.Reporter) {
	b.BaseCommand.SetProgressReporter(reporter)
	// Note: We don't propagate here as it's done in Run() with a child reporter
}

// GetType returns the type of the runnable.
func (b *SerialBatch) GetType() string {
	return SerialBatchType
}
