// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package run

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRun_MasksLabelsAndCwd checks that a masked value in a label or working directory is masked in
// the events, the results file and the results tree (#74), while the command still runs there.
func TestRun_MasksLabelsAndCwd(t *testing.T) {
	const secret = "zebra42secret"

	t.Setenv("PORCH_E2E_SECRET", secret)

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, secret), 0o750))

	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(`name: Mask
commands:
  - type: shell
    name: deploy `+secret+`
    working_directory: `+filepath.Join(dir, secret)+`
    command_line: 'pwd > `+filepath.Join(dir, "where")+`; exit 1'
`), 0o600))

	eventsPath := filepath.Join(dir, "events.jsonl")
	outPath := filepath.Join(dir, "results.json")

	output, err := runCommand(t, "-f", cfg, "--mask-env", "PORCH_E2E_SECRET", "--show-details",
		"--events", eventsPath, "--out", outPath)
	require.Error(t, err, output)

	where, err := os.ReadFile(filepath.Join(dir, "where"))
	require.NoError(t, err)
	assert.Contains(t, string(where), secret, "the command ran in the real directory")

	events, err := os.ReadFile(eventsPath)
	require.NoError(t, err)
	assert.Contains(t, string(events), "deploy ***")
	assert.NotContains(t, string(events), secret)

	results, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(results), "deploy ***")
	assert.NotContains(t, string(results), secret)

	assert.Contains(t, output, "deploy ***")
	assert.NotContains(t, output, secret)
}

// TestRun_MasksNodeEnvAndAddMask checks that a value set in a command's env for a masked variable is
// masked even in events about commands that never run, and that a value registered with
// ::add-mask:: is masked in labels and log lines from then on.
func TestRun_MasksNodeEnvAndAddMask(t *testing.T) {
	const (
		nodeSecret = "otter77secret"
		addMasked  = "kiwi99secret"
	)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(`name: Mask
commands:
  - type: shell
    name: register
    command_line: 'echo "::add-mask::`+addMasked+`"'
  - type: shell
    name: after `+addMasked+`
    command_line: 'exit 1'
  - type: shell
    name: never `+nodeSecret+`
    env:
      NODE_SECRET: `+nodeSecret+`
    command_line: 'echo never'
`), 0o600))

	eventsPath := filepath.Join(dir, "events.jsonl")

	logs := &bytes.Buffer{}
	prev := ctxlog.SetOutput(logs)

	t.Cleanup(func() { ctxlog.SetOutput(prev) })

	output, err := runCommand(t, "-f", cfg, "--mask-env", "NODE_SECRET", "--events", eventsPath)
	require.Error(t, err, output)

	events, err := os.ReadFile(eventsPath)
	require.NoError(t, err)
	assert.Contains(t, string(events), "never ***", "the skipped command's label is masked")
	assert.Contains(t, string(events), "after ***")
	assert.NotContains(t, string(events), nodeSecret)
	assert.NotContains(t, string(events), addMasked)

	assert.Contains(t, logs.String(), "Starting Mask > after ***", "log lines are masked as they are written")
	assert.NotContains(t, logs.String()+output, nodeSecret)
	assert.NotContains(t, logs.String()+output, addMasked)
}
