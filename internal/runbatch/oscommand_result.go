// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
)

// collectExports parses what the command wrote to PORCH_OUTPUT, PORCH_ENV and PORCH_PATH into
// the result. Malformed or oversized data fails a command that otherwise succeeded or skipped itself.
func (c *OSCommand) collectExports(res *Result, data *dataPipes, opts *RunOptions) {
	exports, outputs, err := data.exports(c.ID)
	if err != nil {
		// What the command wrote, such as a heredoc delimiter, may hold a masked value.
		res.Error = errors.Join(res.Error, maskError(opts, err))

		if res.Status == ResultStatusSuccess || res.Status == ResultStatusSkipped {
			res.Status = ResultStatusError
			res.ExitCode = -1
		}

		return
	}

	if exports != nil {
		opts.maskEnv(exports.Env) // registers the values of masked variables
	}

	res.exports = exports

	if len(outputs) > 0 {
		res.Outputs = make(map[string]string, len(outputs))
		for k, v := range outputs {
			res.Outputs[k] = opts.Masks.Mask(v)
		}
	}
}

// failBeforeStart completes a command that failed before its process started: it runs the
// closes the progress log channel (if any) and reports the failure.
func (c *OSCommand) failBeforeStart(ctx context.Context, res *Result, err error, logCh chan<- string) Results {
	res.Error = err
	res.ExitCode = -1
	res.Status = ResultStatusError

	if logCh != nil {
		close(logCh)
	}

	ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{res},
		"", "Command failed: "+c.GetLabel())

	return Results{res}
}

// stoppedBeforeStart completes a command that was stopped (cancelled or timed out) after its
// setup began but before its process started: it closes the progress log channel (if any) and
// reports the stop.
func (c *OSCommand) stoppedBeforeStart(ctx context.Context, res *Result, reason error, logCh chan<- string) Results {
	stopped := stoppedResultFor(ctx, c, statusForStopCause(reason), reason)
	stopped.LogFile = res.LogFile

	ctxlog.Logger(ctx).Debug("command not started after a stop", "error", stopped.Error)

	if logCh != nil {
		close(logCh)
	}

	ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{stopped},
		"", "Command stopped before it started")

	return Results{stopped}
}
