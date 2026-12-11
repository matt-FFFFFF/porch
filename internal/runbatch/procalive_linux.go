// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
)

// groupHasLiveMember reports whether the process group pgid has a member that is not a zombie.
// kill(-pgid, 0) also succeeds for zombies, which an orphan stays until its adopter reaps it;
// a non-reaping PID 1 in a container may never do so. /proc tells the states apart.
func groupHasLiveMember(pgid int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return syscall.Kill(-pgid, 0) == nil
	}

	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}

		state, pgrp, ok := procStat(pid)
		if ok && pgrp == pgid && isLiveState(state) {
			return true
		}
	}

	return false
}

// processLive reports whether pid exists and is not a zombie.
func processLive(pid int) bool {
	state, _, ok := procStat(pid)
	if !ok {
		return false
	}

	return isLiveState(state)
}

func isLiveState(state byte) bool {
	return state != 'Z' && state != 'X' && state != 'x'
}

// procStat reads the state and process group of pid from /proc/<pid>/stat.
func procStat(pid int) (byte, int, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}

	// The command name is in parentheses and may contain spaces or ')', so parse after the last ')'.
	// The fields that follow are: state ppid pgrp ...
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return 0, 0, false
	}

	fields := bytes.Fields(b[i+1:])
	if len(fields) < 3 || len(fields[0]) == 0 {
		return 0, 0, false
	}

	pgrp, err := strconv.Atoi(string(fields[2]))
	if err != nil {
		return 0, 0, false
	}

	return fields[0][0], pgrp, true
}
