// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// Runner manages the TUI application and progress event integration.
type Runner struct {
	model    *Model
	program  *tea.Program
	reporter *Reporter
	extra    []progress.Reporter
	mutex    sync.Mutex
}

// Reporter implements ProgressReporter and forwards events to the TUI.
type Reporter struct {
	program *tea.Program
	closed  bool
	mutex   sync.RWMutex
}

// NewTUIReporter creates a new TUI progress reporter.
func NewTUIReporter(program *tea.Program) *Reporter {
	return &Reporter{
		program: program,
	}
}

// Report implements ProgressReporter.Report.
func (tr *Reporter) Report(event progress.Event) {
	tr.mutex.RLock()
	defer tr.mutex.RUnlock()

	if tr.closed || tr.program == nil {
		return
	}

	// Send the event to the TUI program
	tr.program.Send(ProgressEventMsg{Event: event})
}

// Close implements ProgressReporter.Close.
func (tr *Reporter) Close() {
	tr.mutex.Lock()
	defer tr.mutex.Unlock()

	tr.closed = true
}

// NewRunner creates a new TUI runner.
func NewRunner(ctx context.Context) *Runner {
	model := NewModel(ctx)
	program := tea.NewProgram(model, tea.WithAltScreen(), tea.WithoutSignalHandler())
	reporter := NewTUIReporter(program)

	model.SetReporter(reporter)

	return &Runner{
		model:    model,
		program:  program,
		reporter: reporter,
	}
}

// AddReporter adds a reporter that receives the progress events as well as the TUI,
// for example to write them to a file. The runner does not close it.
func (r *Runner) AddReporter(rep progress.Reporter) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	r.extra = append(r.extra, rep)
}

// Run starts the TUI and executes the given runnable with progress reporting.
func (r *Runner) Run(ctx context.Context, runnable runbatch.Runnable) (runbatch.Results, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	// Channel to receive results from the command execution
	resultChan := make(chan runbatch.Results, 1)

	var cmdError error

	var rep progress.Reporter = r.reporter
	if len(r.extra) > 0 {
		// Only the TUI's own reporter is closed below; the caller owns the extra ones.
		rep = progress.NewMultiReporter(append([]progress.Reporter{r.reporter}, r.extra...)...)
	}

	// Start the command execution in a goroutine
	go func() {
		defer close(resultChan)

		// Set the progress reporter on the runnable
		runnable.SetProgressReporter(rep)

		// Run the command
		result := runnable.Run(ctx)
		resultChan <- result
	}()

	// Start the TUI program in a goroutine
	tuiDone := make(chan error, 1)

	go func() {
		_, err := r.program.Run()
		tuiDone <- err
	}()

	// Wait for either the command to complete or context cancellation
	var result runbatch.Results
	select {
	case result = <-resultChan:
		// Command completed, notify TUI but don't quit yet
		r.program.Send(CommandCompletedMsg{Results: result})

		// Wait for user to manually exit the TUI
		err := <-tuiDone
		cmdError = err

		r.reporter.Close()

	case err := <-tuiDone:
		// TUI exited (user pressed 'q' or error occurred)
		cmdError = err

		r.reporter.Close()

		// Wait for command to complete or timeout
		select {
		case result = <-resultChan:
			// Command completed normally
		case <-ctx.Done():
			// Context cancelled, return what we have
			result = runbatch.Results{&runbatch.Result{
				Error: ctx.Err(),
				Cwd:   runnable.GetCwd(),
				Type:  runnable.GetType(),
			}}
		}

	case <-ctx.Done():
		// Context cancelled
		r.reporter.Close()
		r.program.Quit()

		select {
		case result = <-resultChan:
			// Command finished just as context was cancelled
		default:
			// Return cancellation error
			result = runbatch.Results{&runbatch.Result{
				Error: ctx.Err(),
				Cwd:   runnable.GetCwd(),
				Type:  runnable.GetType(),
			}}
		}

		<-tuiDone // Wait for TUI cleanup
	}

	return result, cmdError
}
