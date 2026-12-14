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
