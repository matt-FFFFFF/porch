// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// Runnable is an interface for something that can be run as part of a batch (either a Command or a nested Batch).
// A runnable is built from a compiled plan (see package plan): its working directory and environment
// are resolved when the plan is made, and it does not know the batch it is in.
type Runnable interface {
	// Run executes the command or batch and returns the results.
	// It should handle context cancellation and passing signals to any spawned process.
	Run(context.Context) Results

	// GetCwd returns the working directory resolved when the plan was made.
	// The directory a command runs in is resolved against its batch's at run time.
	GetCwd() string

	// GetLabel returns the label or description of the command or batch.
	GetLabel() string

	// ShouldRun returns true if the command or batch should be run.
	ShouldRun(state CommandStatus) ShouldRunAction

	// SetProgressReporter sets an optional progress reporter for real-time execution updates.
	// If not set (nil), the command will run without progress reporting.
	// This method is thread-safe but should be called before Run() for proper behavior.
	SetProgressReporter(reporter progress.Reporter)

	// GetProgressReporter returns the currently set progress reporter, or nil if none is set.
	// This method is thread-safe.
	GetProgressReporter() progress.Reporter

	// GetType returns the type of the runnable (e.g., "Command", "SerialBatch", "ParallelBatch", etc.).
	GetType() string
}

// RunnableWithChildren is an interface for runnables that can have child commands or batches.
type RunnableWithChildren interface {
	// GetChildren returns the child commands or batches of this runnable.
	GetChildren() []Runnable
}
