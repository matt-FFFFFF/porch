// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build windows

package runbatch

import (
	"os"
	"syscall"
)

// sysProcAttr returns nil on Windows; process groups are not used.
func sysProcAttr() *syscall.SysProcAttr {
	return nil
}

// signalGroup sends the signal to the process. Windows only supports os.Kill and os.Interrupt.
func signalGroup(ps *os.Process, sig os.Signal) error {
	return ps.Signal(sig) //nolint:wrapcheck
}

// childStdin returns the stdin to give a command.
func childStdin() (*os.File, func()) {
	return os.Stdin, func() {}
}

// groupAlive reports whether the process is still running. Windows has no process groups here,
// and the process has been waited for when this is called, so it reports false.
func groupAlive(_ *os.Process) bool {
	return false
}

// terminateGroup stops the process. Windows has no SIGTERM, so this kills it.
func terminateGroup(ps *os.Process) error {
	return ps.Kill() //nolint:wrapcheck
}

// killGroup forcefully stops the process.
func killGroup(ps *os.Process) error {
	return ps.Kill() //nolint:wrapcheck
}
