// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_splitNames(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"A", "B", "C"}, splitNames([]string{"A, B", " ", "C,"}))
	assert.Empty(t, splitNames(nil))
}

func TestRun_LogDirAndMasking(t *testing.T) {
	t.Setenv("PORCH_RUN_FLAG_SECRET", "flag-secret-111")
	t.Setenv("PORCH_RUN_CONFIG_SECRET", "config-secret-222")

	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	out := filepath.Join(dir, "results")

	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(`name: Masking
mask: [PORCH_RUN_CONFIG_SECRET]
commands:
  - type: shell
    name: print secrets
    command_line: |
      echo "$PORCH_RUN_FLAG_SECRET $PORCH_RUN_CONFIG_SECRET"
      echo "::add-mask::made-up-333"
      echo made-up-333
  - type: shell
    name: later command
    command_line: 'echo made-up-333 >&2'
  - type: shell
    name: custom file
    output_file: custom.txt
    command_line: 'echo custom'
`), 0o600))

	output, err := runCommand(t, "-f", cfg, "--log-dir", logDir, "--mask-env", "PORCH_RUN_FLAG_SECRET",
		"--stdout", "--success", "--out", out)
	require.NoError(t, err, output)

	logFile := filepath.Join(logDir, "Masking", "print_secrets.log")
	data, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.Equal(t, "*** ***\n***\n", string(data))

	later, err := os.ReadFile(filepath.Join(logDir, "Masking", "later_command.log"))
	require.NoError(t, err)
	assert.Equal(t, "***\n", string(later))

	custom, err := os.ReadFile(filepath.Join(logDir, "custom.txt"))
	require.NoError(t, err)
	assert.Equal(t, "custom\n", string(custom))

	saved, err := os.ReadFile(out)
	require.NoError(t, err)

	for _, s := range []string{"flag-secret-111", "config-secret-222", "made-up-333"} {
		assert.NotContains(t, output, s)
		assert.NotContains(t, string(saved), s)
	}

	assert.Contains(t, output, "Log file: "+logFile)
}

func TestRun_NegativeLogTailSize(t *testing.T) {
	_, err := runCommand(t, "-f", "./testdata/hcl", "--log-tail-size", "-1")
	require.Error(t, err)
}
