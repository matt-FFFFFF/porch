// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package signalbroker

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
)

// Watch monitors the signal channel and handles signals.
// It will cancel the context on the second signal of a given type that received.
func Watch(ctx context.Context, sigCh chan os.Signal, cancel context.CancelFunc) {
	ctxlog.Logger(ctx).Debug("Signal watchdog started")

	sigMap := make(map[os.Signal]struct{})

	for sig := range sigCh {
		ctxlog.Logger(ctx).Info(fmt.Sprintf("WATCHDOG: Received signal %s", sig.String()))

		if _, ok := sigMap[sig]; ok {
			ctxlog.Logger(ctx).Warn(
				fmt.Sprintf("Received second signal of type %s, forcefully terminating", sig.String()))
			// Unregister the channel before closing it: the signal package would otherwise
			// panic with "send on closed channel" when a further signal arrives.
			signal.Stop(sigCh)
			close(sigCh)
			notifyForceStop(ctx) // before cancel, so commands see it when their context is done
			cancel()

			return
		}

		ctxlog.Logger(ctx).Warn(
			fmt.Sprintf(
				"Received signal of type %s, attempting to gracefully terminate. "+
					"Send the same signal again to forcefully terminate.",
				sig.String()))

		sigMap[sig] = struct{}{}

		notifyInterrupted(ctx, sig)
	}

	ctxlog.Logger(ctx).Debug("Signal watchdog stopped")
}
