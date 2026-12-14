// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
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
	// NodeID identifies the command in the plan it was built from (see plan.Node.ID). Commands made
	// at run time, such as the copies a foreach makes for each item, get IDs made from it.
	// It is empty for a command that was not built from a plan.
	NodeID string
	// LabelPath is the label of every command from the root of the run down to this one.
	// Empty means just the label.
	LabelPath []string
	// ifProgram is the compiled if expression, see SetIf.
	ifProgram *expression.Program
	// cwd is the working directory resolved when the plan was made, see GetCwd.
	cwd string
	// cwdRel is the working directory as written for this command: relative to its batch's
	// working directory at run time, unless it is absolute. Empty means the batch's.
	cwdRel string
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
		cwdRel:          cwd,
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

// SetCwd sets the working directory: static is the one resolved when the plan was made and rel the
// one written for the command, which is resolved against its batch's working directory at run time.
func (c *BaseCommand) SetCwd(static, rel string) {
	c.cwd = static
	c.cwdRel = rel
}

// GetCwd returns the working directory resolved when the plan was made, or "." if there is none.
// The directory a command runs in can differ, for example after a copycwdtotemp; batches pass it
// to their children in the context.
func (c *BaseCommand) GetCwd() string {
	if c == nil || c.cwd == "" {
		return "."
	}

	return c.cwd
}

// GetCwdRel returns the working directory as written for the command, see SetCwd.
func (c *BaseCommand) GetCwdRel() string {
	return c.cwdRel
}

// GetNodeID returns the node ID of the command, see NodeID.
func (c *BaseCommand) GetNodeID() string {
	return c.NodeID
}

// GetLabelPath returns the labels from the root of the run down to the command.
func (c *BaseCommand) GetLabelPath() []string {
	if len(c.LabelPath) == 0 {
		return []string{c.GetLabel()}
	}

	return c.LabelPath
}

// base returns the BaseCommand itself; types that embed it get the method too.
func (c *BaseCommand) base() *BaseCommand {
	return c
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

	if reporter != nil && c.NodeID != "" {
		reporter = &nodeReporter{parent: reporter, id: c.NodeID}
	}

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
