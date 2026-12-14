// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

// waitForDrain stops what is left of the process tree and waits for the output readers to finish.
// When graceful, the tree first gets SIGTERM and up to grace to exit before SIGKILL; otherwise
// (the tree was already sent a stop) it is killed straight away. A descendant that escaped the
// tree (possible when it is tracked by process group) can keep the pipes open, so after grace the
// read ends are closed; output captured so far is kept. A force stop (second interrupt) skips the
// remaining waits.
func waitForDrain(
	ctx context.Context, tree *procTree, drained <-chan struct{}, grace time.Duration, graceful bool,
	readers ...*os.File,
) {
	ps := tree.ps
	logger := ctxlog.Logger(ctx)
	force := signalbroker.ForceStopped(ctx)

	// wait returns true when the output has drained, false on timeout or force stop.
	wait := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()

		select {
		case <-drained:
			return true
		case <-force:
			force = nil // don't skip later waits again

			return false
		case <-timer.C:
			return false
		}
	}

	if graceful {
		_ = tree.terminate()

		// Output reaching EOF doesn't mean the tree has exited: a process can close its output
		// in a SIGTERM handler and keep running. Wait for both, and escalate if either is left.
		if waitStopped(drained, force, tree, grace) {
			return
		}

		logger.Debug("grace period ended while draining output, killing remaining processes", "pid", tree.ps.Pid)
		_ = tree.kill()

		// Give killed processes a moment to release the pipes, unless a force stop came in.
		if !signalbroker.IsForceStopped(ctx) && wait(time.Second) {
			return
		}
	} else {
		_ = tree.kill()

		if wait(grace) {
			return
		}
	}

	logger.Warn("output still open after stopping the command; closing it", "pid", ps.Pid)

	for _, r := range readers {
		_ = r.Close()
	}

	// Closing the read ends unblocks pollable pipes. Don't wait forever if the platform can't.
	select {
	case <-drained:
	case <-time.After(time.Second):
	}
}

// waitStopped waits until the output has drained and the process tree has exited, for at most d.
// It returns false on timeout or force stop.
func waitStopped(drained <-chan struct{}, force <-chan struct{}, tree *procTree, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	poll := time.NewTicker(groupPollInterval)
	defer poll.Stop()

	isDrained := false

	for {
		if isDrained && !tree.alive() {
			return true
		}

		select {
		case <-drained:
			isDrained = true
			drained = nil
		case <-poll.C:
		case <-force:
			return false
		case <-timer.C:
			return false
		}
	}
}

// groupPollInterval is how often waitStopped checks whether the process tree has exited.
const groupPollInterval = 25 * time.Millisecond

// stopPs stops the process and its process tree: it sends SIGTERM, waits for up to the
// grace period for the process to exit (signalled by exited being closed), then sends SIGKILL.
func stopPs(ctx context.Context, tree *procTree, grace time.Duration, exited <-chan struct{}) {
	logger := ctxlog.Logger(ctx)
	ps := tree.ps

	if err := tree.terminate(); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			logger.Debug("process already done", "pid", ps.Pid)
			return
		}

		logger.Debug("failed to send SIGTERM", "pid", ps.Pid, "error", err)
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case <-exited:
		logger.Debug("process exited within grace period", "pid", ps.Pid)
		return
	case <-timer.C:
	}

	logger.Debug("grace period expired, killing process", "pid", ps.Pid, "grace", grace)

	if err := tree.kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		logger.Error("process kill error", "pid", ps.Pid, "error", err)

		return
	}

	logger.Info("process killed", "pid", ps.Pid)
}
