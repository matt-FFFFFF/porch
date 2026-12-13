// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package config_test

import (
	"context"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dataFlowYAML = `
name: data flow
commands:
  - type: shell
    name: produce
    id: produce
    command_line: echo "version=1.2.3" >> "$PORCH_OUTPUT"
  - type: shell
    name: consume
    if: commands.produce.outputs.version == '1.2.3'
    env:
      VERSION: "${{ commands.produce.outputs.version }}"
    command_line: printf %s "$VERSION"
  - type: shell
    name: never
    if: env.PORCH_TEST_NOT_SET == 'yes'
    command_line: echo never
`

func checkDataFlowResults(t *testing.T, res runbatch.Results) {
	t.Helper()

	require.Equal(t, runbatch.ResultStatusSuccess, res[0].Status)

	children := res[0].Children
	require.Len(t, children, 3)
	assert.Equal(t, "1.2.3", string(children[1].StdOut))
	assert.Equal(t, runbatch.ResultStatusSkipped, children[2].Status)
	require.ErrorIs(t, children[2].Error, runbatch.ErrConditionFalse)
}

func TestDataFlow_YAML(t *testing.T) {
	rb, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(dataFlowYAML))
	require.NoError(t, err)

	checkDataFlowResults(t, rb.Run(context.Background()))
}

func TestDataFlow_HCL(t *testing.T) {
	// HCL expands ${ itself, so the placeholder is written $${{ ... }}.
	content := `workflow "data" {
  name = "data flow"

  command {
    type         = "shell"
    name         = "produce"
    id           = "produce"
    command_line = "echo version=1.2.3 >> \"$PORCH_OUTPUT\""
  }

  command {
    type         = "shell"
    name         = "consume"
    if           = "commands.produce.outputs.version == '1.2.3'"
    env          = { VERSION = "$${{ commands.produce.outputs.version }}" }
    command_line = "printf %s \"$VERSION\""
  }

  command {
    type         = "shell"
    name         = "never"
    if           = "env.PORCH_TEST_NOT_SET == 'yes'"
    command_line = "echo never"
  }
}
`
	dir := writeHclFiles(t, map[string]string{mainHclFile: content})

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
	require.NoError(t, err)

	checkDataFlowResults(t, rb.Run(context.Background()))
}

func TestDataFlow_InvalidExpressionsRejectedAtLoad(t *testing.T) {
	for name, y := range map[string]string{
		"if": "name: x\ncommands:\n  - type: shell\n    name: bad\n    if: env.X ==\n    command_line: 'true'\n",
		"env": "name: x\ncommands:\n  - type: shell\n    name: bad\n" +
			"    env: {A: '${{ env.X == }}'}\n    command_line: 'true'\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(y))
			// The config builder does not wrap the commander's error, so match the message.
			require.ErrorContains(t, err, commands.ErrInvalidExpression.Error()+": command \"bad\"")
		})
	}
}
