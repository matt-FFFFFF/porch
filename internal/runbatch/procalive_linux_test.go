// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"os"
	"os/exec"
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
