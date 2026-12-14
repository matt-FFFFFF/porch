// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"context"
	"errors"
	"os"
	"syscall"

	"golang.org/x/term"
)

// procTree tracks a command's processes on Unix. Each command runs in its own process group,
// and on Linux also in its own cgroup when porch can create one (see cgroup_linux.go).
// The process group is the fallback when there is no cgroup.
type procTree struct {
	ps *os.Process
	cg *cgroup // nil when the tree is tracked by its process group only
}

// newProcTree prepares a tree for a process that is about to start.
func newProcTree(ctx context.Context) *procTree {
	return &procTree{cg: newCgroup(ctx)}
}

// sysProcAttr returns the attributes to start the process with: a new process group and,
// when there is one, the tree's cgroup.
func (t *procTree) sysProcAttr() *syscall.SysProcAttr {
	a := &syscall.SysProcAttr{Setpgid: true}
	t.cg.configure(a)

	return a
}

// dropTracking stops tracking the tree with a cgroup, after the process could not be started
// in it. It reports whether there was a cgroup to drop.
func (t *procTree) dropTracking() bool {
	if t.cg == nil {
		return false
	}

	t.cg.remove()
	t.cg = nil

	return true
}

// started records the process that was started in the tree.
func (t *procTree) started(_ context.Context, ps *os.Process) error {
	t.ps = ps
	t.cg.closeFD()

	return nil
}

// signal sends the signal to every process in the tree. Without a cgroup that is the process group,
// and the command itself if it has left its group.
// It returns os.ErrProcessDone when nothing is left to signal.
func (t *procTree) signal(sig os.Signal) error {
	if s, ok := sig.(syscall.Signal); ok && t.cg != nil {
		err := t.cg.signal(s)
		if err == nil || errors.Is(err, os.ErrProcessDone) {
			return err
		}
		// The cgroup could not be read; the process group is the next best thing.
	}

	return signalGroup(t.ps, sig)
}

// terminate asks every process in the tree to stop (SIGTERM).
func (t *procTree) terminate() error {
	return t.signal(syscall.SIGTERM)
}

// kill forcefully stops every process in the tree (SIGKILL).
func (t *procTree) kill() error {
	if t.cg != nil {
		if err := t.cg.kill(); err == nil {
			return nil
		}
	}

	return signalGroup(t.ps, syscall.SIGKILL)
}

// alive reports whether a running (not zombie) process is left in the tree.
func (t *procTree) alive() bool {
	if t.cg != nil {
		if populated, err := t.cg.populated(); err == nil {
			return populated
		}
	}

	return groupHasLiveMember(t.ps.Pid)
}

// release is called when the command has ended. A tree with processes left in it is recorded
// in r, to be released when the run ends; the processes are left running.
func (t *procTree) release(r *procTreeRegistry) {
	if t.cg != nil && !t.cg.remove() {
		r.add(t)
	}
}

// finalRelease releases what the tree holds. Processes left in it keep running.
func (t *procTree) finalRelease() {
	t.cg.remove()
}

// signalGroup sends the signal to the process group led by ps.
// It falls back to signalling the process alone if the group cannot be signalled.
func signalGroup(ps *os.Process, sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return ps.Signal(sig) //nolint:wrapcheck
	}

	if err := syscall.Kill(-ps.Pid, s); err != nil {
		// ESRCH only means the group is gone; the command may have moved to another group
		// (setpgid) and still be running, so signal the process itself. ps.Signal reports
		// os.ErrProcessDone if it has really exited.
		return ps.Signal(sig) //nolint:wrapcheck
	}

	// The group was signalled, but the command itself may have moved to another group and
	// left only its children in this one. Signal it directly in that case.
	if pgid, err := syscall.Getpgid(ps.Pid); err == nil && pgid != ps.Pid {
		if err := ps.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err //nolint:wrapcheck
		}
	}

	return nil
}

// childStdin returns the stdin to give a command. Each command runs in its own process group,
// which is a background group of the terminal, so reading a terminal stdin would stop the command
// with SIGTTIN. When stdin is a terminal the command gets the null device instead.
// The returned close function must be called after the process has started.
func childStdin() (*os.File, func()) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return os.Stdin, func() {}
	}

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return os.Stdin, func() {}
	}

	return devNull, func() { _ = devNull.Close() }
}
