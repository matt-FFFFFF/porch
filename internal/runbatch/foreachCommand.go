// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
)

var _ Runnable = (*ForEachCommand)(nil)

const (
	// ItemEnvVar is the environment variable name used to store the current item in the iteration.
	ItemEnvVar = "ITEM"
	// ForEachCommandType is the type identifier for ForEachCommand runnables.
	ForEachCommandType = "ForEachCommand"
)

const (
	forEachSerialString    = "serial"
	forEachParallelString  = "parallel"
	cwdStrategyNoneStr     = "none"
	cwdStrategyRelativeStr = "item_relative"
	unknownValue           = "unknown"
)

// ItemsProviderFunc is a function that returns a list of items to iterate over.
// It takes a context and the current working directory,
// and returns a list of items and an error.
type ItemsProviderFunc func(ctx context.Context, workingDirectory string) ([]string, error)

var (
	// ErrItemsProviderFailed is returned when the items provider function fails.
	ErrItemsProviderFailed = errors.New("items provider function failed")
	// ErrInvalidForEachMode is returned when an invalid foreach mode is specified.
	ErrInvalidForEachMode = errors.New("invalid foreach mode specified, must be 'serial' or 'parallel'")
	// ErrInvalidCwdStrategy is returned when an invalid cwd strategy is specified.
	ErrInvalidCwdStrategy = errors.New(
		"invalid cwd strategy specified, must be 'none', 'item_relative', or 'item_absolute'",
	)
)

// ForEachMode determines whether the commands are executed in serial or parallel.
type ForEachMode int

const (
	// ForEachSerial executes commands in series for each item.
	ForEachSerial ForEachMode = iota
	// ForEachParallel executes commands in parallel for each item.
	ForEachParallel
)

func (m ForEachMode) String() string {
	switch m {
	case ForEachSerial:
		return forEachSerialString
	case ForEachParallel:
		return forEachParallelString
	default:
		return unknownValue
	}
}

// ForEachCwdStrategy determines how the current working directory (cwd) is modified for each item.
type ForEachCwdStrategy int

const (
	// CwdStrategyNone means no cwd modification.
	CwdStrategyNone ForEachCwdStrategy = iota
	// CwdStrategyItemRelative modifies the cwd to be relative to the item and
	// the working directory of the foreach command.
	CwdStrategyItemRelative
)

// String implements the Stringer interface for ForEachCwdStrategy.
func (s ForEachCwdStrategy) String() string {
	switch s {
	case CwdStrategyNone:
		return cwdStrategyNoneStr
	case CwdStrategyItemRelative:
		return cwdStrategyRelativeStr
	default:
		return unknownValue
	}
}

// ParseCwdStrategy converts a string to a ForEachCwdStrategy.
func ParseCwdStrategy(strategy string) (ForEachCwdStrategy, error) {
	switch strategy {
	case cwdStrategyNoneStr:
		return CwdStrategyNone, nil
	case cwdStrategyRelativeStr:
		return CwdStrategyItemRelative, nil
	default:
		return -1, ErrInvalidCwdStrategy
	}
}

// ForEachCommand executes a list of commands for each item returned by an items provider function.
type ForEachCommand struct {
	*BaseCommand
	// ItemsProvider is a function that returns a list of items to iterate over.
	ItemsProvider ItemsProviderFunc
	// Commands is the list of commands to execute for each item.
	Commands []Runnable
	// Mode determines how the commands are executed for each item.
	Mode ForEachMode
	// CwdStrategy is for modifying the current working directory for each item
	CwdStrategy ForEachCwdStrategy
	// ItemsSkipOnErrors is a list of errors that will not cause the foreach items provider to fail.
	// Must be a list of errors that can be used with errors.Is.
	ItemsSkipOnErrors []error
	// MaxParallel limits how many items run at once in parallel mode. Zero means no limit.
	MaxParallel int
	// FailFast cancels the remaining items when one fails, in parallel mode.
	// Nil means use the run-wide default.
	FailFast *bool
}

// ParseForEachMode converts a string to a ForEachMode.
// If the string is not valid, it returns an ErrInvalidForEachMode error.
func ParseForEachMode(mode string) (ForEachMode, error) {
	switch mode {
	case forEachSerialString:
		return ForEachSerial, nil
	case forEachParallelString:
		return ForEachParallel, nil
	default:
		return -1, ErrInvalidForEachMode
	}
}

// Run implements the Runnable interface for ForEachCommand.
func (f *ForEachCommand) Run(ctx context.Context) Results {
	ctx = ensureRunOptions(ctx)
	start := time.Now()

	// The items are listed in the foreach's working directory, and the commands run in it
	// (or in each item, with item_relative).
	cwd := cwdFor(ctx, f)
	ctx = withCwd(ctx, cwd)

	label := FullLabel(f)
	logger := ctxlog.Logger(ctx).
		With("label", label).
		With("runnableType", "ForEachCommand")

	// The timeout covers the whole iteration, including directory discovery.
	ctx, cancelTimeout, ownTimeout := withTimeout(ctx, f.Timeout)
	defer cancelTimeout()

	result := &Result{
		Label:    f.Label,
		ExitCode: 0,
		Children: Results{},
		Status:   ResultStatusSuccess,
		Cwd:      cwd,
		Type:     f.GetType(),
	}

	// Get the items to iterate over
	items, err := f.ItemsProvider(ctx, cwd)
	if ctx.Err() != nil {
		result.Status, result.Error = stopStatus(ctx)
		result.ExitCode = -1
		result.markTimes(start)

		reportStartedAt(f.GetProgressReporter(), f.Label, f.GetType(), start)

		ReportExecutionComplete(ctx, f.GetProgressReporter(), f.Label, Results{result}, "", "Stopped while listing items")

		return Results{result}
	}

	if err != nil {
		for _, skipErr := range f.ItemsSkipOnErrors {
			// If the error is in the skip list, treat it as a skipped result.
			if errors.Is(err, skipErr) {
				result.Status = ResultStatusSkipped
				result.Error = fmt.Errorf("%w: %v", ErrSkipIntentional, err)

				ReportSkipped(f.GetProgressReporter(), result, result.Error.Error())

				return Results{result}
			}
		}

		// If the error is not in the skip list, return an error result.
		result.Error = fmt.Errorf("%w: %v", ErrItemsProviderFailed, err)
		result.Status = ResultStatusError
		result.ExitCode = -1
		result.markTimes(start)

		reportStartedAt(f.GetProgressReporter(), f.Label, f.GetType(), start)
		ReportExecutionComplete(ctx, f.GetProgressReporter(), f.Label, Results{result}, "", result.Error.Error())

		return Results{result}
	}

	logger.Debug("items to iterate over",
		"count", len(items),
		"items", items)

	// Handle empty list
	if len(items) == 0 {
		// Not an error, just an empty list - return success
		result.markTimes(start)

		reportStartedAt(f.GetProgressReporter(), f.Label, f.GetType(), start)
		ReportExecutionComplete(ctx, f.GetProgressReporter(), f.Label, Results{result}, "No items to iterate over", "")

		return Results{result}
	}

	// This is the main runnable that will be executed.
	// We use an interface type here to allow for different implementations (e.g., ParallelBatch).
	var run Runnable

	runLabel := f.Label + " (" + f.Mode.String() + ")"

	// The generated batch takes the foreach's place: its label path replaces the foreach's last
	// label, and it keeps the foreach's node ID, since the foreach itself does not report.
	fPath := labelPathOf(f)
	runPath := append(slices.Clone(fPath[:len(fPath)-1]), runLabel)

	// the child command of a foreach must be a single batch, or a single command
	foreachCommands := make([]Runnable, len(items))

	for i, item := range items {
		// The commands' env was merged with the foreach's when the plan was made; ITEM is added
		// to what they inherit, so a command's own ITEM still wins.
		base := NewBaseCommand(
			fmt.Sprintf("[%s]", item),
			"",
			f.RunsOnCondition,
			f.RunsOnExitCodes,
			map[string]string{ItemEnvVar: item},
		)

		itemPath := append(slices.Clone(runPath), base.Label)
		base.LabelPath = itemPath

		itemID := ""
		if f.NodeID != "" {
			itemID = f.NodeID + "/" + strconv.Itoa(i)
			base.NodeID = itemID
		}

		if f.CwdStrategy == CwdStrategyItemRelative {
			base.SetCwd(filepath.Join(cwd, item), item)
		} else {
			base.SetCwd(cwd, "")
		}

		// Create the serial batch for this item
		serialBatch := &SerialBatch{
			BaseCommand: base,
			scopeEnv:    map[string]string{ItemEnvVar: item},
		}

		// Clone the commands for each iteration to avoid shared state, and give the copies
		// run-time node IDs and label paths under this item.
		clonedCommands := make([]Runnable, len(f.Commands))
		for j, cmd := range f.Commands {
			clonedCommands[j] = cloneRunnable(cmd)
			rebase(clonedCommands[j], f.NodeID, itemID, fPath, itemPath, itemPath)
		}

		serialBatch.Commands = clonedCommands

		foreachCommands[i] = serialBatch
	}

	// This is the runnable that will execute all of the foreach commands in the specified mode.
	// It runs in the foreach's working directory, which is already in the context.
	base := NewBaseCommand(
		runLabel, "", f.RunsOnCondition, f.RunsOnExitCodes, maps.Clone(f.Env),
	)
	base.SetCwd(cwd, "")
	base.LabelPath = runPath
	base.NodeID = f.NodeID

	switch f.Mode {
	case ForEachParallel:
		run = &ParallelBatch{
			BaseCommand:      base,
			Commands:         foreachCommands,
			MaxParallel:      f.MaxParallel,
			FailFast:         f.FailFast,
			startedAt:        start,
			inheritedTimeout: ownTimeout,
		}
	case ForEachSerial:
		run = &SerialBatch{
			BaseCommand:      base,
			Commands:         foreachCommands,
			startedAt:        start,
			inheritedTimeout: ownTimeout,
		}
	}

	// If we have a progress reporter, use a transparent reporter so the batch reports
	// directly without the ForEach layer showing up in the hierarchy
	if rep := f.GetProgressReporter(); rep != nil {
		transparentReporter := NewTransparentReporter(rep)
		run.SetProgressReporter(transparentReporter)
	}

	// The generated batch takes the foreach's start time and timeout, so its result and its
	// completion event already include the time spent listing items and a foreach timeout.
	results := run.Run(ctx)

	// If any child has an error, set the error on the parent
	if results.HasError() {
		result.Error = ErrResultChildrenHasError
		result.ExitCode = -1
		result.Status = ResultStatusError
	}

	return results
}

// NewForEachCommand creates a new ForEachCommand.
func NewForEachCommand(
	base *BaseCommand,
	provider ItemsProviderFunc,
	mode ForEachMode,
	commands []Runnable,
) *ForEachCommand {
	return &ForEachCommand{
		BaseCommand:   base,
		ItemsProvider: provider,
		Commands:      commands,
		Mode:          mode,
	}
}

// GetType returns the type of the runnable (e.g., "Command", "SerialBatch", "ParallelBatch", etc.).
func (f *ForEachCommand) GetType() string {
	return ForEachCommandType
}
