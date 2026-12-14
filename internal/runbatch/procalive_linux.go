// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// procRoot is where the process tables are read from. Tests point it at a fake tree.
var procRoot = "/proc" //nolint:gochecknoglobals

// groupHasLiveMember reports whether the process group pgid has a member that is not a zombie.
// kill(-pgid, 0) also succeeds for zombies, which an orphan stays until its adopter reaps it;
// a non-reaping PID 1 in a container may never do so. /proc tells the states apart.
func groupHasLiveMember(pgid int) bool {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return syscall.Kill(-pgid, 0) == nil
	}

	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}

		if _, pgrp, ok := procStat(pid); ok && pgrp == pgid && processLive(pid) {
			return true
		}
	}

	return false
}

// processLive reports whether pid exists and has a thread that is not a zombie.
// A zombie main thread does not mean the process is gone: after the main thread exits, the
// other threads keep running and are listed only under /proc/<pid>/task.
func processLive(pid int) bool {
	state, _, ok := procStat(pid)
	if !ok {
		return false
	}

	if isLiveState(state) {
		return true
	}

	tasks, err := os.ReadDir(filepath.Join(procRoot, strconv.Itoa(pid), "task"))
	if err != nil {
		return false
	}

	for _, t := range tasks {
		b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "task", t.Name(), "stat"))
		if err != nil {
			continue
		}

		if s, _, ok := parseStat(b); ok && isLiveState(s) {
			return true
		}
	}

	return false
}

// processExited reports whether pid has exited, even if it has not been reaped yet.
func processExited(pid int) bool {
	return !processLive(pid)
}

func isLiveState(state byte) bool {
	return state != 'Z' && state != 'X' && state != 'x'
}

// procStat reads the state and process group of pid from /proc/<pid>/stat.
func procStat(pid int) (byte, int, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, 0, false
	}

	return parseStat(b)
}

// parseStat returns the state and process group from the contents of a stat file.
func parseStat(b []byte) (byte, int, bool) {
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
