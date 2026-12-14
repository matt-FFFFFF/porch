// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package runbatch provides helper functions for progress reporting.
package runbatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

// ReportBatchStarted reports that a batch operation has started.
// If reporter is nil, this is a no-op.
func ReportBatchStarted(reporter progress.Reporter, label, batchType, runnableType string) {
	if reporter == nil {
		return
	}

	reporter.Report(progress.Event{
		CommandPath:  []string{label},
		Type:         progress.EventStarted,
		Message:      fmt.Sprintf("Starting %s batch", batchType),
		Timestamp:    time.Now(),
		RunnableType: runnableType,
	})
}

// ReportCommandStarted reports that a command has started.
// If reporter is nil, this is a no-op.
func ReportCommandStarted(reporter progress.Reporter, label, runnableType string) {
	reportStartedAt(reporter, label, runnableType, time.Now())
}

// reportStartedAt reports that a command started at the given time.
// If reporter is nil, this is a no-op.
func reportStartedAt(reporter progress.Reporter, label, runnableType string, t time.Time) {
	if reporter == nil {
		return
	}

	reporter.Report(progress.Event{
		CommandPath:  []string{label},
		Type:         progress.EventStarted,
		Message:      fmt.Sprintf("Starting %s", label),
		Timestamp:    t,
		RunnableType: runnableType,
	})
}

// ReportSkipped reports that a command or batch was skipped, with the result recorded for it.
// If reporter is nil, this is a no-op.
func ReportSkipped(reporter progress.Reporter, r *Result, msg string) {
	if reporter == nil {
		return
	}

	reporter.Report(progress.Event{
		CommandPath:  []string{r.Label},
		Type:         progress.EventSkipped,
		Message:      msg,
		Timestamp:    time.Now(),
		RunnableType: r.Type,
		Data: progress.EventData{
			ExitCode: r.ExitCode,
			Error:    r.Error,
			Status:   ResultStatusSkipped.String(),
			Cwd:      r.Cwd,
		},
	})
}

// ReportExecutionComplete reports command/batch completion based on results.
// It handles both success and failure cases with appropriate event data.
// If reporter is nil, this is a no-op.
func ReportExecutionComplete(
	ctx context.Context,
	reporter progress.Reporter,
	label string, results Results,
	successMsg, failureMsg string) {
	if reporter == nil {
		return
	}

	logger := ctxlog.Logger(ctx)
	commandPath := []string{label}

	// The status, type and duration of the first result, which is the command or batch itself.
	var (
		status       string
		runnableType string
		cwd          string
		duration     time.Duration
	)

	if len(results) > 0 {
		status = results[0].Status.String()
		runnableType = results[0].Type
		cwd = results[0].Cwd
		duration = results[0].Duration
	}

	// A command that skipped itself is reported as skipped, with the reason.
	if len(results) > 0 && results[0].Status == ResultStatusSkipped {
		msg := "Skipped"
		if results[0].Error != nil {
			msg = results[0].Error.Error()
		}

		ReportSkipped(reporter, results[0], msg)

		return
	}

	if len(results) > 0 && results[0].Status == ResultStatusCancelled {
		reportCancelled(reporter, label, results[0].Error, runnableType, cwd, duration)

		return
	}

	if results.HasError() {
		exitCode := -1
		err := ErrResultChildrenHasError

		outputline := ""

		if len(results) > 0 {
			exitCode = results[0].ExitCode
			err = results[0].Error
			firstErrLine, _, _ := strings.Cut(string(results[0].StdErr), "\n")

			if firstErrLine != "" {
				outputline = firstErrLine
			}
		}

		logger.Debug("ReportExecutionComplete: Reporting failed command",
			"label", label,
			"commandPath", commandPath,
			"exitCode", exitCode,
			"resultsLength", len(results))

		if status == "" || !results[0].Status.IsFailure() {
			// A child failed but the first result does not say so, or there is no result.
			status = ResultStatusError.String()
		}

		reporter.Report(progress.Event{
			CommandPath:  commandPath,
			Type:         progress.EventFailed,
			Message:      failureMsg,
			Timestamp:    time.Now(),
			RunnableType: runnableType,
			Data: progress.EventData{
				ExitCode:   exitCode,
				Error:      err,
				IsStderr:   true,
				OutputLine: outputline,
				Status:     status,
				Duration:   duration,
				Cwd:        cwd,
			},
		})

		return
	}

	var exitCode int
	if len(results) > 0 {
		exitCode = results[0].ExitCode
	}

	reporter.Report(progress.Event{
		CommandPath:  commandPath,
		Type:         progress.EventCompleted,
		Message:      successMsg,
		Timestamp:    time.Now(),
		RunnableType: runnableType,
		Data: progress.EventData{
			ExitCode: exitCode,
			Status:   status,
			Duration: duration,
			Cwd:      cwd,
		},
	})
}

// reportCancelled reports that a command or batch was cancelled.
// If reporter is nil, this is a no-op.
func reportCancelled(reporter progress.Reporter, label string, err error, runnableType, cwd string, d time.Duration) {
	if reporter == nil {
		return
	}

	msg := "Cancelled"
	if err != nil {
		msg = err.Error()
	}

	reporter.Report(progress.Event{
		CommandPath:  []string{label},
		Type:         progress.EventCancelled,
		Message:      msg,
		Timestamp:    time.Now(),
		RunnableType: runnableType,
		Data: progress.EventData{
			ExitCode:   -1,
			Error:      err,
			OutputLine: msg,
			Status:     ResultStatusCancelled.String(),
			Duration:   d,
			Cwd:        cwd,
		},
	})
}

// CreateChildReporterForBatch creates a child reporter for batch operations.
// This consolidates the common pattern of creating child reporters with batch labels.
// If parent is nil, returns nil.
func CreateChildReporterForBatch(parent progress.Reporter, batchLabel string) progress.Reporter {
	if parent == nil {
		return nil
	}

	return NewChildReporter(parent, []string{batchLabel})
}

// PropagateReporterToChildren propagates a parent reporter to all child commands in a batch.
// This is extracted to avoid duplication between SerialBatch and ParallelBatch.
// If parent is nil, this is a no-op.
func PropagateReporterToChildren(parent progress.Reporter, batchLabel string, commands []Runnable) {
	if parent == nil {
		return
	}

	// Each child gets its own child reporter, so siblings with the same label have different node IDs.
	for _, cmd := range commands {
		cmd.SetProgressReporter(CreateChildReporterForBatch(parent, batchLabel))
	}
}
