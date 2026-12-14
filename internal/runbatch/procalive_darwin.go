// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build darwin

package runbatch

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// groupHasLiveMember reports whether the process group pgid has a member that is not a zombie.
// kill(-pgid, 0) also succeeds for zombies, so the group's processes are listed instead, and
// zombies skipped, as Bazel does.
func groupHasLiveMember(pgid int) bool {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return syscall.Kill(-pgid, 0) == nil
	}

	for i := range kps {
		if kps[i].Eproc.Pgid == int32(pgid) && kps[i].Proc.P_stat != sZomb {
			return true
		}
	}

	return false
}

// processLive reports whether pid exists and is not a zombie.
func processLive(pid int) bool {
	return !processExited(pid)
}
