// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/matt-FFFFFF/porch/internal/expression"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

const (
	// TypeBaseCommand is the type identifier for BaseCommand.
	TypeBaseCommand = "BaseCommand"
)

// ErrSetCwd is returned when setting the working directory fails.
var ErrSetCwd = errors.New("failed to set working directory, please check the path and permissions")

// BaseCommand is a struct that implements the Runnable interface.
// It should be embedded in other command types to provide common functionality.
type BaseCommand struct {
	// Optional label for the command
	Label string
	// The condition under which the command runs
	RunsOnCondition RunCondition
	// Specific exit codes that trigger the command to run
	RunsOnExitCodes []int
	// Environment variables to be passed to the command
	Env map[string]string
	// Timeout for the command or batch. Zero means no timeout.
	Timeout time.Duration
	// ID optionally identifies the command, so other commands in the same graph batch can depend on it.
	// It is local to its graph: the same ID may appear in other graphs, in foreach copies and in
	// command groups used more than once. Anything that needs a run-wide node ID must qualify it
	// with the IDs or labels of the enclosing batches.
	ID string
	// DependsOn lists the IDs of the sibling commands that must finish before this one starts.
	// Only a GraphBatch honours it.
	DependsOn []string
	// ifProgram is the compiled if expression, see SetIf.
	ifProgram *expression.Program
	// The parent command or batch, if any
	parent Runnable
	// The working directory for the command,
	// can be absolute or relative. Use GetCwd() when when executing runnable.
	// to ensure correct resolution from parents.
	cwd string
	// Mutex to protect the reporter field
	reporterMu sync.RWMutex
	// Optional progress reporter for real-time updates
	reporter progress.Reporter
}

// CommandStatus holds the state of the previous command execution.
type CommandStatus struct {
	// State is the result status of the previous command.
	State ResultStatus
	// ExitCode is the exit code of the previous command.
	ExitCode int
	// Err is the error from the previous command, if any.
	Err error
}

// NewBaseCommand creates a new BaseCommand with the specified parameters.
func NewBaseCommand(
	label, cwd string, runsOn RunCondition, runOnExitCodes []int, env map[string]string,
) *BaseCommand {
	if runOnExitCodes == nil {
		runOnExitCodes = []int{0} // Default to running on success (exit code 0)
	}

	if env == nil {
		env = make(map[string]string)
	}

	return &BaseCommand{
		Label:           label,
		cwd:             cwd,
		RunsOnCondition: runsOn,
		RunsOnExitCodes: runOnExitCodes,
		Env:             env,
	}
}

// GetLabel returns the label of the command.
func (c *BaseCommand) GetLabel() string {
	if c.Label == "" {
		return "Command"
	}

	return c.Label
}

// GetID returns the optional ID of the command.
func (c *BaseCommand) GetID() string {
	return c.ID
}

// GetDependsOn returns the IDs of the sibling commands this command depends on.
func (c *BaseCommand) GetDependsOn() []string {
	return c.DependsOn
}

// SetIf compiles and sets the if expression. The command is skipped when it evaluates to false.
// An empty string removes it.
func (c *BaseCommand) SetIf(src string) error {
	if src == "" {
		c.ifProgram = nil

		return nil
	}

	p, err := expression.Compile(src)
	if err != nil {
		return err //nolint:wrapcheck // already describes the expression
	}

	c.ifProgram = p

	return nil
}

// GetIf returns the compiled if expression, or nil.
func (c *BaseCommand) GetIf() *expression.Program {
	return c.ifProgram
}

// GetEnv returns the command's own environment variables, including those inherited from its batch.
func (c *BaseCommand) GetEnv() map[string]string {
	return c.Env
}

// GetParent returns the parent for this command or batch.
func (c *BaseCommand) GetParent() Runnable {
	return c.parent
}

// SetParent sets the parent for this command or batch.
func (c *BaseCommand) SetParent(parent Runnable) {
	c.parent = parent
}

// GetCwd returns the current working directory for the command.
// It resolves the working directory using the following rules:
//   - If the receiver is nil, returns "."
//   - If cwd is empty and no parent exists, returns "."
//   - If cwd is empty and parent exists, inherits parent's cwd
//   - If cwd is absolute, returns it directly
//   - If cwd is relative and no parent exists, returns the relative path
//   - If cwd is relative and parent exists, joins it with parent's cwd
func (c *BaseCommand) GetCwd() string {
	if c == nil {
		return "."
	}

	if c.cwd == "" {
		if c.parent == nil {
			return "."
		}

		return c.parent.GetCwd()
	}

	if filepath.IsAbs(c.cwd) {
		return c.cwd
	}

	if c.parent == nil {
		return c.cwd
	}

	return filepath.Join(c.parent.GetCwd(), c.cwd)
}

// InheritEnv sets additional environment variables for the command.
func (c *BaseCommand) InheritEnv(env map[string]string) {
	if len(c.Env) == 0 {
		c.Env = maps.Clone(env)
		return
	}

	for k, v := range maps.All(env) {
		if _, ok := c.Env[k]; !ok {
			c.Env[k] = v
		}
	}
}

// ShouldRun checks if the command should run based on the current state.
// It returns a ShouldRunAction indicating whether to run, skip, or error.
func (c *BaseCommand) ShouldRun(prev CommandStatus) ShouldRunAction {
	switch c.RunsOnCondition {
	case RunOnAlways:
		return ShouldRunActionRun
	case RunOnSuccess:
		if prev.State != ResultStatusSuccess {
			return ShouldRunActionError
		}

		if errors.Is(prev.Err, ErrSkipIntentional) {
			return ShouldRunActionSkip
		}

		return ShouldRunActionRun
	case RunOnExitCodes:
		if !slices.Contains(c.RunsOnExitCodes, prev.ExitCode) {
			return ShouldRunActionSkip
		}

		return ShouldRunActionRun
	case RunOnError:
		if !prev.State.IsFailure() && prev.State != ResultStatusCancelled {
			return ShouldRunActionError
		}

		return ShouldRunActionRun
	}

	return ShouldRunActionRun
}

// Run does nothing, but is required to implement the Runnable interface.
// It should be overridden by concrete command types to provide actual functionality.
func (c *BaseCommand) Run(_ context.Context) Results {
	return nil
}

// SetProgressReporter sets an optional progress reporter for real-time execution updates.
// If not set (nil), the command will run without progress reporting.
// This method is thread-safe but should be called before Run() for proper behavior.
func (c *BaseCommand) SetProgressReporter(reporter progress.Reporter) {
	c.reporterMu.Lock()
	defer c.reporterMu.Unlock()

	c.reporter = reporter
}

// GetProgressReporter returns the currently set progress reporter, or nil if none is set.
// This method is thread-safe.
func (c *BaseCommand) GetProgressReporter() progress.Reporter {
	if c == nil {
		return nil
	}

	c.reporterMu.RLock()
	defer c.reporterMu.RUnlock()

	return c.reporter
}

// GetType return the type of the runnable.
func (c *BaseCommand) GetType() string {
	return TypeBaseCommand
}
