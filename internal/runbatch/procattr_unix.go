// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/term"
)

// sysProcAttr starts each command in its own process group, so that porch can stop
// the command together with any processes it has started.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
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

// groupAlive reports whether a running (not zombie) process is left in the process group led by ps.
func groupAlive(ps *os.Process) bool {
	return groupHasLiveMember(ps.Pid)
}

// terminateGroup asks the process group to stop (SIGTERM).
func terminateGroup(ps *os.Process) error {
	return signalGroup(ps, syscall.SIGTERM)
}

// killGroup forcefully stops the process group (SIGKILL).
func killGroup(ps *os.Process) error {
	return signalGroup(ps, syscall.SIGKILL)
}
