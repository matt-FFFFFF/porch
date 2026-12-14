// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"os"
	"sync"
)

// A procTree is the set of processes a command started: the command and everything it starts.
// How the tree is tracked depends on the platform, see the proctree_*.go files:
//   - Linux, with a writable cgroup v2: a cgroup per command; nothing can leave it.
//   - Linux without one, macOS and other Unix: the command's process group.
//   - Windows: a Job Object per command.
//
// Create one with startInTree. Once the command has ended, call release.

// procTreeRegistry holds the trees of a run that still had processes in them when their command
// ended, such as a daemon a command left running, so they can be released when the run ends.
type procTreeRegistry struct {
	mu     sync.Mutex
	trees  []*procTree
	closed bool // releaseAll has run
}

// add records a tree to release when the run ends. A tree added after the run's cleanup has run
// (a command that ended after porch started to exit) is released straight away.
func (r *procTreeRegistry) add(t *procTree) {
	if r == nil {
		return
	}

	r.mu.Lock()

	if r.closed {
		r.mu.Unlock()
		t.finalRelease()

		return
	}

	r.trees = append(r.trees, t)
	r.mu.Unlock()
}

// releaseAll releases every recorded tree. On Windows this stops the processes left in them.
func (r *procTreeRegistry) releaseAll() {
	if r == nil {
		return
	}

	r.mu.Lock()
	trees := r.trees
	r.trees = nil
	r.closed = true
	r.mu.Unlock()

	for _, t := range trees {
		t.finalRelease()
	}

	finishProcTrees()
}

// startInTree starts a process in a new process tree. start starts the process with the given
// tree's attributes (sysProcAttr). If the process could not be started in a tracked tree (for
// example, a cgroup the kernel refuses), it is started again without tracking, as the fallback,
// so a command never fails because porch could not track it.
func startInTree(ctx context.Context, start func(t *procTree) (*os.Process, error)) (*os.Process, *procTree, error) {
	t := newProcTree(ctx)

	ps, err := start(t)
	if err != nil && t.dropTracking() {
		trackErr := err

		// Nothing started, so starting again is safe. If it works, the tracking was the problem.
		if ps, err = start(t); err == nil {
			disableTracking(ctx, trackErr)
		}
	}

	if err != nil {
		t.finalRelease()

		return nil, nil, err
	}

	if err := t.started(ctx, ps); err != nil {
		_ = ps.Kill()
		_, _ = ps.Wait()

		t.finalRelease()

		return nil, nil, err
	}

	return ps, t, nil
}
