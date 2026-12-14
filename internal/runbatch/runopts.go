// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

// DefaultKillGracePeriod is the time between sending SIGTERM and SIGKILL when stopping a command.
const DefaultKillGracePeriod = 10 * time.Second

// DefaultLogTailSize is how many bytes of each output stream are kept in the result
// when the full output goes to a log file.
const DefaultLogTailSize = 64 * 1024

var (
	// ErrCancelled is the base error for commands that were stopped or not started because the run was cancelled.
	ErrCancelled = errors.New("cancelled")
	// ErrSiblingFailed is the reason given when a fail-fast parallel batch cancels its remaining children.
	ErrSiblingFailed = errors.New("a sibling command failed (fail_fast)")
	// ErrInterrupted is the reason given for commands that had not started when porch was interrupted.
	ErrInterrupted = fmt.Errorf("%w: porch was interrupted before the command started", ErrCancelled)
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
	// LogDir, when set, is the directory each command's output is written to, in full, as
	// <LogDir>/<label path>.log. The result then keeps only the last LogTailSize bytes.
	LogDir string
	// LogTailSize is how many bytes of each output stream are kept in the result when output
	// goes to a log file. Zero means DefaultLogTailSize.
	LogTailSize int
	// MaskEnv names environment variables whose values are masked in all output.
	MaskEnv []string
	// Masks holds the values masked in all output. WithRunOptions creates it when nil.
	Masks *outputpipe.MaskRegistry

	procSem  chan struct{}
	logPaths *logPathClaims
	state    *runState
	services *serviceScope
	// allServices records every service in the run, see StopServices.
	allServices *serviceRegistry
	// trees records process trees with processes left in them after their command ended, see StopServices.
	trees *procTreeRegistry
}

type runOptionsKey struct{}

// WithRunOptions returns a context that carries the run options.
func WithRunOptions(ctx context.Context, o RunOptions) context.Context {
	return context.WithValue(ctx, runOptionsKey{}, newRunOptions(o))
}

// newRunOptions prepares the run options for use.
func newRunOptions(o RunOptions) *RunOptions {
	if o.MaxProcesses > 0 {
		o.procSem = make(chan struct{}, o.MaxProcesses)
	}

	if o.Masks == nil {
		o.Masks = outputpipe.NewMaskRegistry()
	}

	// Register porch's own values of the masked variables before anything can log them.
	for _, name := range o.MaskEnv {
		o.Masks.Add(os.Getenv(name))
	}

	o.logPaths = newLogPathClaims()
	o.state = &runState{}
	o.services = &serviceScope{}
	o.allServices = &serviceRegistry{}
	o.trees = &procTreeRegistry{}

	return &o
}

// ensureRunOptions returns ctx with run options, adding defaults when it carries none, for
// example when a runnable is run directly by a library caller or a test. Each such top-level
// run gets its own options, so masks and log files are shared only within that run.
func ensureRunOptions(ctx context.Context) context.Context {
	if o, ok := ctx.Value(runOptionsKey{}).(*RunOptions); ok && o != nil {
		return ctx
	}

	return context.WithValue(ctx, runOptionsKey{}, newRunOptions(RunOptions{}))
}

// runOptionsFrom returns the run options from the context, or new defaults if none are set.
func runOptionsFrom(ctx context.Context) *RunOptions {
	if o, ok := ctx.Value(runOptionsKey{}).(*RunOptions); ok && o != nil {
		return o
	}

	return newRunOptions(RunOptions{})
}

const goosWindows = "windows"

// envNameEqual reports whether two environment variable names are the same variable:
// case-insensitively on Windows, exactly elsewhere.
func envNameEqual(a, b string) bool {
	if runtime.GOOS == goosWindows {
		return strings.EqualFold(a, b)
	}

	return a == b
}

// RegisterMaskedEnv adds to reg the values env sets for the variables named in names.
func RegisterMaskedEnv(reg *outputpipe.MaskRegistry, names []string, env map[string]string) {
	for _, name := range names {
		for k, v := range env {
			if envNameEqual(k, name) {
				reg.Add(v)
			}
		}
	}
}

// maskEnv registers the values env sets for the masked variables, and returns a copy of env
// with every masked value replaced, for logging.
func (o *RunOptions) maskEnv(env map[string]string) map[string]string {
	RegisterMaskedEnv(o.Masks, o.MaskEnv, env)

	masked := make(map[string]string, len(env))
	for k, v := range env {
		masked[k] = o.Masks.Mask(v)
	}

	return masked
}

// logTailSize returns the tail size, applying the default.
func (o *RunOptions) logTailSize() int {
	if o.LogTailSize <= 0 {
		return DefaultLogTailSize
	}

	return o.LogTailSize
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
		// Don't start a command after a stop: one started after an interrupt would never be
		// sent the signal and could run forever.
		if err := notStartedReason(ctx); err != nil {
			return nil, err
		}

		return func() {}, nil
	}

	select {
	case o.procSem <- struct{}{}:
	case <-ctx.Done():
		return nil, stopCause(ctx)
	case <-signalbroker.Interrupted(ctx):
		return nil, ErrInterrupted
	}

	// Both cases may have been ready; don't start work after a stop.
	if err := notStartedReason(ctx); err != nil {
		<-o.procSem

		return nil, err
	}

	return func() { <-o.procSem }, nil
}

// notStartedReason returns why work that has not started yet must not start, or nil if it may start:
// the context is done, or porch has received an interrupt.
func notStartedReason(ctx context.Context) error {
	if ctx.Err() != nil {
		return stopCause(ctx)
	}

	if signalbroker.IsInterrupted(ctx) {
		return ErrInterrupted
	}

	return nil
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

	return stoppedResultFor(ctx, r, status, err)
}

// stoppedResultFor builds the result for a runnable that was stopped or not started, with the given reason.
// ctx is the context of r's batch, which r's working directory is resolved against.
func stoppedResultFor(ctx context.Context, r Runnable, status ResultStatus, err error) *Result {
	return &Result{
		Label:    r.GetLabel(),
		ExitCode: -1,
		Error:    err,
		Status:   status,
		Cwd:      cwdFor(ctx, r),
		Type:     r.GetType(),
	}
}

// hasStopped reports whether any result in the tree was timed out or cancelled.
func hasStopped(results Results) bool {
	for _, r := range results {
		if r.Status == ResultStatusTimedOut || r.Status == ResultStatusCancelled || hasStopped(r.Children) {
			return true
		}
	}

	return false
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

	for _, c := range children {
		if c.Status == ResultStatusCancelled {
			firstCancelled = c

			break
		}
	}

	switch {
	case ownTimeout != nil && hasStopped(children) && errors.Is(context.Cause(ctx), ownTimeout):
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
