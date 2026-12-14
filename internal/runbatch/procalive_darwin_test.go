// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build darwin

package runbatch

import (
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupHasLiveMember_ZombieIsNotLive(t *testing.T) {
	cmd := exec.Command("/usr/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, cmd.Start())

	t.Cleanup(func() { _ = cmd.Wait() })

	pid := cmd.Process.Pid

	// Until Wait reaps it, the exited leader is a zombie, the only member of its group.
	require.Eventually(t, func() bool { return processExited(pid) }, 5*time.Second, 10*time.Millisecond)

	assert.False(t, groupHasLiveMember(pid), "a group with only a zombie in it has no live member")
	assert.False(t, processLive(pid))
}

func TestGroupHasLiveMember_RunningMember(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, cmd.Start())

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	assert.True(t, groupHasLiveMember(cmd.Process.Pid))
	assert.True(t, processLive(cmd.Process.Pid))
}
