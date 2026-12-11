// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcStat_Self(t *testing.T) {
	state, pgrp, ok := procStat(os.Getpid())
	require.True(t, ok)
	assert.True(t, isLiveState(state))
	assert.Equal(t, syscall.Getpgrp(), pgrp)
	assert.True(t, groupHasLiveMember(pgrp))
}

func TestProcessLive_ZombieIsNotLive(t *testing.T) {
	cmd := exec.Command("true")
	require.NoError(t, cmd.Start())

	pid := cmd.Process.Pid

	// Until Wait reaps it, the exited child is a zombie: it exists but is not live.
	require.Eventually(t, func() bool {
		state, _, ok := procStat(pid)
		return ok && state == 'Z'
	}, 5*time.Second, 10*time.Millisecond)
	assert.False(t, processLive(pid))

	require.NoError(t, cmd.Wait())
}

// fakeProc builds a /proc tree: each process has a stat file and per-thread task stat files.
func fakeProc(t *testing.T, procs map[int][2]string, tasks map[int][]string) {
	t.Helper()

	root := t.TempDir()

	for pid, p := range procs {
		dir := filepath.Join(root, fmt.Sprint(pid))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "task"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"),
			[]byte(fmt.Sprintf("%d (my cmd) %s 1 %s 0 0", pid, p[0], p[1])), 0o600))

		for i, s := range tasks[pid] {
			td := filepath.Join(dir, "task", fmt.Sprint(pid+i))
			require.NoError(t, os.MkdirAll(td, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(td, "stat"),
				[]byte(fmt.Sprintf("%d (my cmd) %s 1 0 0 0", pid+i, s)), 0o600))
		}
	}

	old := procRoot
	procRoot = root

	t.Cleanup(func() { procRoot = old })
}

func TestGroupHasLiveMember_ZombieLeaderWithLiveThread(t *testing.T) {
	// The main thread has exited (Z) but a worker thread is still running: the process is alive.
	fakeProc(t, map[int][2]string{100: {"Z", "100"}}, map[int][]string{100: {"Z", "S"}})

	assert.True(t, processLive(100))
	assert.True(t, groupHasLiveMember(100))
}

func TestGroupHasLiveMember_OnlyZombies(t *testing.T) {
	fakeProc(t, map[int][2]string{100: {"Z", "100"}, 101: {"Z", "100"}},
		map[int][]string{100: {"Z"}, 101: {"Z"}})

	assert.False(t, groupHasLiveMember(100))
}

func TestGroupHasLiveMember_OtherGroupIgnored(t *testing.T) {
	fakeProc(t, map[int][2]string{100: {"Z", "100"}, 200: {"S", "200"}}, nil)

	assert.False(t, groupHasLiveMember(100))
	assert.True(t, groupHasLiveMember(200))
}
