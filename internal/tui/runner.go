// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

// Runner shows a run of a plan in the terminal. Subscribe it to the run's event store before the
// run starts; it is the store's progress.Reporter and hands each event to the Bubble Tea program.
type Runner struct {
	program *tea.Program
}

// NewRunner returns a runner for a run of the plan that started at start. Signals porch receives
// while ctx lasts are shown. mask masks the text it shows (see WithMask); opts configure the model
// further, e.g. WithOutput and WithMaskEnv. y copies to the clipboard through stdout.
func NewRunner(ctx context.Context, p *plan.Plan, start time.Time, mask func(string) string, opts ...Option) *Runner {
	m := NewModel(p, start, append([]Option{WithMask(mask), WithClipboard(os.Stdout)}, opts...)...)
	m.signals = signalbroker.New(ctx)

	return &Runner{program: tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithoutSignalHandler())}
}

// Report implements progress.Reporter. It waits for the program to take the event, so subscribe
// the runner asynchronously (eventstore.Async); it returns at once after the program has ended.
func (r *Runner) Report(e progress.Event) {
	r.program.Send(eventMsg{event: e})
}

// Close implements progress.Reporter.
func (*Runner) Close() {}

// Run shows the run until the user quits or ctx is cancelled. Close done once the run is over and
// the store has delivered every event (eventstore.Store.Close returns), so the TUI can say how it
// went.
func (r *Runner) Run(ctx context.Context, done <-chan struct{}) error {
	stop := make(chan struct{})
	defer close(stop)

	go func() {
		select {
		case <-done:
			r.program.Send(runDoneMsg{})
		case <-ctx.Done():
			r.program.Quit()

			return
		case <-stop:
			return
		}

		select {
		case <-ctx.Done():
			r.program.Quit()
		case <-stop:
		}
	}()

	if _, err := r.program.Run(); err != nil {
		return fmt.Errorf("running the TUI: %w", err)
	}

	return nil
}

var _ progress.Reporter = (*Runner)(nil)
