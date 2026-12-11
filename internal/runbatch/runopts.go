// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// DefaultKillGracePeriod is the time between sending SIGTERM and SIGKILL when stopping a command.
const DefaultKillGracePeriod = 10 * time.Second

var (
	// ErrCancelled is the base error for commands that were stopped or not started because the run was cancelled.
	ErrCancelled = errors.New("cancelled")
	// ErrSiblingFailed is the reason given when a fail-fast parallel batch cancels its remaining children.
	ErrSiblingFailed = errors.New("a sibling command failed (fail_fast)")
	// ErrFailFast is the cause used when a fail-fast parallel batch cancels its remaining children.
	ErrFailFast = fmt.Errorf("%w: %w", ErrCancelled, ErrSiblingFailed)
)

// RunOptions holds run-wide settings that apply to every runnable in a run.
// Set them on the context with WithRunOptions before calling Run.
type RunOptions struct {
	// CommandTimeout is the default timeout for each OS command that does not set its own. Zero means no timeout.
	CommandTimeout time.Duration
	// KillGracePeriod is the time between SIGTERM and SIGKILL when stopping a command.
	// Zero means DefaultKillGracePeriod.
	KillGracePeriod time.Duration
	// FailFast is the default for parallel batches that do not set fail_fast themselves.
	FailFast bool
	// MaxProcesses limits the number of OS processes running at once. Zero means no limit.
	MaxProcesses int

	procSem chan struct{}
}

type runOptionsKey struct{}

// WithRunOptions returns a context that carries the run options.
func WithRunOptions(ctx context.Context, o RunOptions) context.Context {
	if o.MaxProcesses > 0 {
		o.procSem = make(chan struct{}, o.MaxProcesses)
	}

	return context.WithValue(ctx, runOptionsKey{}, &o)
}

// runOptionsFrom returns the run options from the context, or the defaults if none are set.
func runOptionsFrom(ctx context.Context) *RunOptions {
	if o, ok := ctx.Value(runOptionsKey{}).(*RunOptions); ok && o != nil {
		return o
	}

	return &RunOptions{}
}

// killGracePeriod returns the grace period, applying the default.
func (o *RunOptions) killGracePeriod() time.Duration {
	if o.KillGracePeriod <= 0 {
		return DefaultKillGracePeriod
	}

	return o.KillGracePeriod
}

// acquireProcess blocks until a process slot is free or the context is done.
// The returned release function must be called once the process has exited.
func (o *RunOptions) acquireProcess(ctx context.Context) (func(), error) {
	if o.procSem == nil {
		return func() {}, nil
	}

	select {
	case o.procSem <- struct{}{}:
		return func() { <-o.procSem }, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx) //nolint:wrapcheck // returned as is so callers can match the cause
	}
}

// stopStatus maps the cause of a done context to a result status and error.
// Timeouts give ResultStatusTimedOut, fail-fast and other cancellations made by porch give
// ResultStatusCancelled, and anything else (for example an interrupt) gives ResultStatusError.
func stopStatus(ctx context.Context) (ResultStatus, error) {
	cause := stopCause(ctx)
	if cause == nil {
		return ResultStatusError, ctx.Err() //nolint:wrapcheck // returned as is so callers can match it
	}

	return statusForStopCause(cause), cause
}

// stopCause returns why the context is done. A plain deadline (one set without a cause,
// for example by a caller of Run) is reported as a timeout too.
func stopCause(ctx context.Context) error {
	cause := context.Cause(ctx)
	if errors.Is(cause, context.DeadlineExceeded) && !errors.Is(cause, ErrTimeoutExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeoutExceeded, cause)
	}

	return cause //nolint:wrapcheck // returned as is so callers can match the cause
}

// statusForStopCause maps the reason a runnable was stopped to its result status.
func statusForStopCause(cause error) ResultStatus {
	switch {
	case errors.Is(cause, ErrTimeoutExceeded):
		return ResultStatusTimedOut
	case errors.Is(cause, ErrCancelled):
		return ResultStatusCancelled
	default:
		return ResultStatusError
	}
}

// stoppedResult builds the result for a runnable that was not started because the context is done.
func stoppedResult(ctx context.Context, r Runnable) *Result {
	status, err := stopStatus(ctx)

	return &Result{
		Label:    r.GetLabel(),
		ExitCode: -1,
		Error:    err,
		Status:   status,
		Cwd:      r.GetCwd(),
		Type:     r.GetType(),
	}
}

// withTimeout applies the timeout to the context, if one is set.
// A timeout that expires cancels the context with a *TimeoutError as its cause, which is also returned
// so the caller can tell its own timeout apart from one set further up.
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc, error) {
	if d <= 0 {
		return ctx, func() {}, nil
	}

	terr := timeoutError(d)
	ctx, cancel := context.WithTimeoutCause(ctx, d, terr)

	return ctx, cancel, terr
}

// batchOutcome works out the status and error of a batch from its direct children,
// and from whether the batch's own timeout (ownTimeout, may be nil) caused it to stop.
func batchOutcome(ctx context.Context, children Results, ownTimeout error) (ResultStatus, error) {
	var firstCancelled *Result

	anyStopped := false

	for _, c := range children {
		switch c.Status {
		case ResultStatusCancelled:
			anyStopped = true

			if firstCancelled == nil {
				firstCancelled = c
			}
		case ResultStatusTimedOut:
			anyStopped = true
		}
	}

	switch {
	case ownTimeout != nil && anyStopped && errors.Is(context.Cause(ctx), ownTimeout):
		return ResultStatusTimedOut, ownTimeout
	case children.HasError():
		return ResultStatusError, ErrResultChildrenHasError
	case firstCancelled != nil:
		return ResultStatusCancelled, firstCancelled.Error
	default:
		return ResultStatusSuccess, nil
	}
}

// timeoutError returns an error for a timeout of d that wraps ErrTimeoutExceeded.
func timeoutError(d time.Duration) error {
	return &TimeoutError{Timeout: d}
}

// TimeoutError is the error recorded when a command or batch exceeds its timeout.
type TimeoutError struct {
	Timeout time.Duration
}

// Error implements the error interface.
func (e *TimeoutError) Error() string {
	return "timed out after " + e.Timeout.String()
}

// Unwrap allows errors.Is(err, ErrTimeoutExceeded).
func (e *TimeoutError) Unwrap() error {
	return ErrTimeoutExceeded
}
