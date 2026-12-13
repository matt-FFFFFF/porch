// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	inherited := envToMap(buildEnv(os.Environ(), scope.Path, scope.Env))
	base := expression.Env{Vars: inherited, Outputs: scope.Outputs}

	vars := maps.Clone(inherited)

	if c, ok := cmd.(conditional); ok {
		env := c.GetEnv()
		for _, k := range slices.Sorted(maps.Keys(env)) {
			v, err := expression.Interpolate(env[k], base)
			if err != nil {
				return expression.Env{}, fmt.Errorf("%w %s: %w", ErrInterpolate, k, err)
			}

			setEnvName(vars, k, v)
		}
	}

	st := runOptionsFrom(ctx).state
	cwd := cmd.GetCwd()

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
			r := skippedResult(cmd, ErrSkipIntentional)
			ReportSkipped(cmd.GetProgressReporter(), r, "Command skipped intentionally")

			return r
		case ShouldRunActionError:
			r := skippedResult(cmd, ErrSkipOnError)
			ReportSkipped(cmd.GetProgressReporter(), r, onErrorMsg)

			return r
		}
	}

	if prog == nil {
		return nil
	}

	env, err := conditionEnv(ctx, cmd)

	ok := false
	if err == nil {
		ok, err = prog.Eval(env)
	}

	if err != nil {
		r := &Result{
			Label:    cmd.GetLabel(),
			ExitCode: -1,
			Error:    err,
			Status:   ResultStatusError,
			Cwd:      cmd.GetCwd(),
			Type:     cmd.GetType(),
		}
		ReportExecutionComplete(ctx, cmd.GetProgressReporter(), cmd.GetLabel(), Results{r}, "", err.Error())

		return r
	}

	if !ok {
		r := skippedResult(cmd, &ConditionFalseError{Expr: prog.String()})
		ReportSkipped(cmd.GetProgressReporter(), r, r.Error.Error())

		return r
	}

	return nil
}

func skippedResult(cmd Runnable, err error) *Result {
	return &Result{
		Label:  cmd.GetLabel(),
		Status: ResultStatusSkipped,
		Error:  err,
		Cwd:    cmd.GetCwd(),
		Type:   cmd.GetType(),
	}
}
