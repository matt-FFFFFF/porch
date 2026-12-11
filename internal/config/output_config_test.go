// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config_test

import (
	"context"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildFromYAMLWithResult_MaskAndOutputFile(t *testing.T) {
	yamlData := `
name: "Output"
mask: [SECRET_ONE, SECRET_TWO]
commands:
  - type: "shell"
    name: "Logged"
    command_line: "echo hi"
    output_file: "logs/hi.log"
`

	res, err := config.BuildFromYAMLWithResult(context.Background(), testRegistry, []byte(yamlData))
	require.NoError(t, err)
	assert.Equal(t, []string{"SECRET_ONE", "SECRET_TWO"}, res.MaskEnv)

	cmd, ok := res.Runnable.(*runbatch.SerialBatch).Commands[0].(*runbatch.OSCommand) //nolint:forcetypeassert
	require.True(t, ok)
	assert.Equal(t, "logs/hi.log", cmd.OutputFile)
}

func TestBuildFromHCL_MaskAndOutputFile(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{mainHclFile: `
workflow "a" {
  name = "A"
  mask = ["SECRET_B", "SECRET_A"]

  command {
    type         = "shell"
    name         = "Logged"
    command_line = "echo hi"
    output_file  = "hi.log"
  }
}

workflow "b" {
  name = "B"
  mask = ["SECRET_A"]

  command {
    type         = "shell"
    name         = "Plain"
    command_line = "true"
  }
}
`})

	res, err := config.BuildFromHCLWithOptions(context.Background(), testRegistry, dir, nil, config.HCLBuildOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"SECRET_A", "SECRET_B"}, res.MaskEnv, "names from all workflows, without duplicates")

	top := res.Runnable.(*runbatch.SerialBatch)                                         //nolint:forcetypeassert
	logged := top.Commands[0].(*runbatch.SerialBatch).Commands[0].(*runbatch.OSCommand) //nolint:forcetypeassert
	assert.Equal(t, "hi.log", logged.OutputFile)
}
