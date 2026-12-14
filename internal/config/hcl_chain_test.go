// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mainHclFile = "main.porch.hcl"

func writeHclFiles(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}

	return dir
}

const hclSingleWorkflow = `
variable "environment" {
  type    = string
  default = "development"
}

workflow "build" {
  name = "Build"

  command {
    type         = "shell"
    name         = "Env"
    command_line = "echo ${var.environment}"
  }

  command {
    type         = "shell"
    name         = "Disabled"
    command_line = "false"
    enabled      = false
  }

  command {
    type = "serial"
    name = "Nested"

    command {
      type         = "shell"
      name         = "Inner"
      command_line = "true"
    }

    command {
      type         = "shell"
      name         = "Inner disabled"
      command_line = "false"
      enabled      = false
    }
  }
}
`

func TestBuildFromHCL_SingleWorkflow(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{mainHclFile: hclSingleWorkflow})

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
	require.NoError(t, err)

	batch, ok := rb.(*runbatch.SerialBatch)
	require.True(t, ok)
	assert.Equal(t, "Build", batch.Label)
	require.Len(t, batch.Commands, 2, "disabled command must be omitted")

	shell, ok := batch.Commands[0].(*runbatch.OSCommand)
	require.True(t, ok)
	assert.Equal(t, "Env", shell.Label)
	assert.Contains(t, shell.Args, "echo development")
	assert.Equal(t, []string{"Build", "Env"}, shell.GetLabelPath())

	nested, ok := batch.Commands[1].(*runbatch.SerialBatch)
	require.True(t, ok)
	assert.Len(t, nested.Commands, 1, "nested disabled command must be omitted")
}

func TestBuildFromHCL_VariableOverride(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{mainHclFile: hclSingleWorkflow})

	vars, err := hcl.ParseVarFlags([]string{"environment=production"}, nil)
	require.NoError(t, err)

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, vars)
	require.NoError(t, err)

	shell := rb.(*runbatch.SerialBatch).Commands[0].(*runbatch.OSCommand) //nolint:forcetypeassert
	assert.Contains(t, shell.Args, "echo production")
}

func TestBuildFromHCL_MultipleWorkflows(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{
		"b.porch.hcl": `
workflow "zeta" {
  name = "Zeta"
  command {
    type         = "shell"
    command_line = "true"
  }
}`,
		"a.porch.hcl": `
workflow "alpha" {
  name = "Alpha"
  command {
    type         = "shell"
    command_line = "true"
  }
}`,
	})

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
	require.NoError(t, err)

	top, ok := rb.(*runbatch.SerialBatch)
	require.True(t, ok)
	require.Len(t, top.Commands, 2)
	assert.Equal(t, "Alpha", top.Commands[0].GetLabel())
	assert.Equal(t, "Zeta", top.Commands[1].GetLabel())
	assert.Equal(t, "0", runbatch.NodeIDOf(top.Commands[0]))
}

func TestBuildFromHCL_Errors(t *testing.T) {
	t.Run("no hcl files", func(t *testing.T) {
		_, err := config.BuildFromHCL(context.Background(), testRegistry, t.TempDir(), nil)
		require.ErrorIs(t, err, hcl.ErrNoPorchConfigFile)
	})

	t.Run("no workflows", func(t *testing.T) {
		dir := writeHclFiles(t, map[string]string{mainHclFile: `locals { a = 1 }`})
		_, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
		require.ErrorIs(t, err, config.ErrNoCommands)
	})

	t.Run("unknown command type", func(t *testing.T) {
		dir := writeHclFiles(t, map[string]string{mainHclFile: `
workflow "x" {
  name = "x"
  command {
    type = "nope"
  }
}`})
		_, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
		require.Error(t, err)
	})

	t.Run("unknown variable", func(t *testing.T) {
		dir := writeHclFiles(t, map[string]string{mainHclFile: hclSingleWorkflow})
		vars, err := hcl.ParseVarFlags([]string{"missing=1"}, nil)
		require.NoError(t, err)
		_, err = config.BuildFromHCL(context.Background(), testRegistry, dir, vars)
		require.ErrorIs(t, err, config.ErrInvalidHcl)
	})
}
