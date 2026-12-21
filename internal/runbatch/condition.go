// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"

	"github.com/matt-FFFFFF/porch/internal/expression"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

// ErrConditionFalse is the base error for a command skipped because its if expression was false.
var ErrConditionFalse = errors.New("if expression evaluated to false")

// ErrSelfSkipped is the error recorded for a command that exited with SelfSkipExitCode.
var ErrSelfSkipped = fmt.Errorf("command exited with %d: skipped itself", SelfSkipExitCode)

// SelfSkipExitCode is the exit code a command uses to mark itself as skipped, without skipping
// the rest of its batch. success_exit_codes and skip_exit_codes take precedence if they list it.
const SelfSkipExitCode = 78

// ConditionFalseError is recorded for a command skipped because its if expression was false.
type ConditionFalseError struct {
	Expr string
}

// Error implements the error interface.
func (e *ConditionFalseError) Error() string {
	return fmt.Sprintf("skipped: if %q evaluated to false", e.Expr)
}

// Unwrap allows errors.Is(err, ErrConditionFalse).
func (e *ConditionFalseError) Unwrap() error {
	return ErrConditionFalse
}

// runState records the status of the whole run, for the status functions of if expressions.
type runState struct {
	failed    atomic.Bool
	cancelled atomic.Bool
}

// recordOutcome records the results of a finished child in the run state.
func recordOutcome(ctx context.Context, r Results) {
	st := runOptionsFrom(ctx).state
	if st == nil {
		return
	}

	if r.HasError() {
		st.failed.Store(true)
	}

	if hasCancelled(r) {
		st.cancelled.Store(true)
	}
}

func hasCancelled(results Results) bool {
	for _, r := range results {
		if r.Status == ResultStatusCancelled || hasCancelled(r.Children) {
			return true
		}
	}

	return false
}

// conditional is implemented by runnables that can carry an if expression.
// Every runnable that embeds *BaseCommand implements it.
type conditional interface {
	GetIf() *expression.Program
	GetEnv() map[string]string
}

// conditionEnv returns what the if expression of cmd can read. The command's env values are
// expanded against the environment it inherits, as OSCommand.Run expands them, so the condition
// sees the values the process would; an expansion error is returned.
func conditionEnv(ctx context.Context, cmd Runnable) (expression.Env, error) {
	scope := scopeFrom(ctx)

	var env map[string]string
	if c, ok := cmd.(conditional); ok {
		env = c.GetEnv()
	}

	// The same environment the command's process would get, PATH included.
	_, procEnv, err := expandCommandEnv(ctx, env)
	if err != nil {
		return expression.Env{}, err
	}

	vars := exprVars(envToMap(procEnv), runtime.GOOS == goosWindows)

	st := runOptionsFrom(ctx).state
	cwd := cwdFor(ctx, cmd)

	return expression.Env{
		Vars:    vars,
		Outputs: scope.Outputs,
		Exists: func(p string) bool {
			if !filepath.IsAbs(p) {
				p = filepath.Join(cwd, p)
			}

			_, err := os.Stat(p)

			return err == nil
		},
		Success: func() bool {
			return st == nil || (!st.failed.Load() && !st.cancelled.Load() && !signalbroker.IsInterrupted(ctx))
		},
		Failure: func() bool { return st != nil && st.failed.Load() },
		Cancelled: func() bool {
			return (st != nil && st.cancelled.Load()) || signalbroker.IsInterrupted(ctx)
		},
	}, nil
}

// checkRun decides whether cmd may start. It returns nil when it may, or the result to record
// instead, which it has already reported. checkRunsOn says whether the batch applies
// runs_on_condition (a parallel batch does not); onErrorMsg is the message for a command skipped
// because of the previous result. An if expression that calls a status function replaces
// runs_on_condition.
func checkRun(ctx context.Context, cmd Runnable, prev CommandStatus, checkRunsOn bool, onErrorMsg string) *Result {
	var prog *expression.Program
	if c, ok := cmd.(conditional); ok {
		prog = c.GetIf()
	}

	if checkRunsOn && (prog == nil || !prog.UsesStatusFunc()) {
		switch cmd.ShouldRun(prev) {
		case ShouldRunActionSkip:
			r := skippedResult(ctx, cmd, &reasonError{err: ErrSkipIntentional, reason: "Command skipped intentionally"})
			reportSkipped(cmd, r, r.Error.Error())

			return r
		case ShouldRunActionError:
			r := skippedResult(ctx, cmd, &reasonError{err: ErrSkipOnError, reason: onErrorMsg})
			reportSkipped(cmd, r, r.Error.Error())

			return r
		}
	}

	if prog == nil {
		return nil
	}

	// An OS command may still wait for a process slot (--max-processes), and the status of the
	// run can change meanwhile, so it evaluates a status function once it has the slot.
	if prog.UsesStatusFunc() && waitsForProcessSlot(ctx, cmd) {
		return nil
	}

	return evalIf(ctx, cmd, prog)
}

// waitsForProcessSlot reports whether cmd starts a process that may wait for a slot.
func waitsForProcessSlot(ctx context.Context, cmd Runnable) bool {
	_, isOS := cmd.(*OSCommand)

	return isOS && runOptionsFrom(ctx).procSem != nil
}

// statusIfAfterSlot evaluates an if expression that calls a status function, for an OS command
// that has taken a process slot (--max-processes); checkRun leaves it to this. It returns nil when
// the command may start.
func statusIfAfterSlot(ctx context.Context, cmd Runnable) *Result {
	c, ok := cmd.(conditional)
	if !ok || c.GetIf() == nil || !c.GetIf().UsesStatusFunc() {
		return nil
	}

	return evalIf(ctx, cmd, c.GetIf())
}

// evalIf evaluates the if expression of cmd. It returns nil when it is true, or the result to
// record instead, which it has already reported.
func evalIf(ctx context.Context, cmd Runnable, prog *expression.Program) *Result {
	env, err := conditionEnv(ctx, cmd)

	ok := false
	if err == nil {
		ok, err = prog.Eval(env)
	}

	if err != nil {
		// The expression or a value in the error may hold a masked value.
		err = maskError(runOptionsFrom(ctx), err)

		r := &Result{
			Label:    cmd.GetLabel(),
			ExitCode: -1,
			Error:    err,
			Status:   ResultStatusError,
			Cwd:      cwdFor(ctx, cmd),
			Type:     cmd.GetType(),
		}
		reportFinished(ctx, cmd, Results{r})

		return r
	}

	if !ok {
		r := skippedResult(ctx, cmd, &ConditionFalseError{Expr: runOptionsFrom(ctx).Masks.Mask(prog.String())})
		reportSkipped(cmd, r, r.Error.Error())

		return r
	}

	return nil
}

// skippedWithoutRunning reports whether r is a command that skipped itself (exit 78) or was skipped
// by its if expression, which leave the previous state of a serial batch as it was.
func skippedWithoutRunning(r *Result) bool {
	return r.Status == ResultStatusSkipped &&
		(errors.Is(r.Error, ErrSelfSkipped) || errors.Is(r.Error, ErrConditionFalse))
}

// reasonError is an error whose message is a reason given to the user, and which wraps a sentinel
// error. A command skipped by runs_on_condition gets one, so its result gives the same reason as the
// skipped progress event, and errors.Is still finds ErrSkipIntentional or ErrSkipOnError.
type reasonError struct {
	err    error
	reason string
}

func (e *reasonError) Error() string { return e.reason }

func (e *reasonError) Unwrap() error { return e.err }

func skippedResult(ctx context.Context, cmd Runnable, err error) *Result {
	return &Result{
		Label:  cmd.GetLabel(),
		Status: ResultStatusSkipped,
		Error:  err,
		Cwd:    cwdFor(ctx, cmd),
		Type:   cmd.GetType(),
	}
}
