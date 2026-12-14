// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !linux && !windows && !darwin

package runbatch

import "syscall"

// groupHasLiveMember reports whether any process is left in the process group pgid.
// Without /proc a zombie member counts as alive, so a group whose orphans have not been
// reaped yet is waited on until the grace period ends.
func groupHasLiveMember(pgid int) bool {
	return syscall.Kill(-pgid, 0) == nil
}

// processLive reports whether pid exists. A zombie counts as alive.
func processLive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
