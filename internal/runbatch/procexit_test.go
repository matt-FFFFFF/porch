// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux || darwin

package runbatch

import (
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessExited_SeesUnreapedExit(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	require.NoError(t, cmd.Start())

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	assert.False(t, processExited(cmd.Process.Pid), "a running process has not exited")

	require.NoError(t, cmd.Process.Kill())

	// Not waited for yet, so the process is a zombie.
	assert.Eventually(t, func() bool { return processExited(cmd.Process.Pid) }, 2*time.Second, 10*time.Millisecond)
}
