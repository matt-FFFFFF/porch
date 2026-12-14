// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"time"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// reportProgressFromLogChannel reads from the log channel and reports progress events.
func (c *OSCommand) reportProgressFromLogChannel(ctx context.Context, ch <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case logMsg, ok := <-ch:
			if !ok {
				return
			}

			e := newEvent(c, progress.KindOutput, time.Now())
			e.Chunk = logMsg

			c.GetProgressReporter().Report(e)
		}
	}
}

// setupProgressReporting sets up progress reporting channel for real-time output.
// Returns the log channel which the caller is responsible for closing.
func (c *OSCommand) setupProgressReporting(ctx context.Context) chan<- string {
	ch := make(chan string, defaultProgressiveLogChannelBufferSize)

	// Start goroutine to read from log channel and report progress events
	go c.reportProgressFromLogChannel(ctx, ch)

	return ch
}
