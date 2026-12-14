// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package foreachdirectory

import (
	"path/filepath"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/parallelcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForEachDirectory_FailFastWithMaxParallel(t *testing.T) {
	yamlPayload := `type: foreachdirectory
name: each
working_directory: ./testdata/foreachdir
mode: parallel
depth: 1
max_parallel: 1
fail_fast: true
commands:
  - type: shell
    name: fail
    command_line: exit 1
`
	f := commandregistry.New(serialcommand.Register, parallelcommand.Register, shellcommand.Register, Register)

	absCwd, err := filepath.Abs(".")
	require.NoError(t, err)

	parent := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent", absCwd, runbatch.RunOnAlways, nil, nil),
	}

	r, err := commands.CreateYAML(t.Context(), (&Commander{}), f, []byte(yamlPayload), parent)
	require.NoError(t, err)

	fe := r.(*runbatch.ForEachCommand) //nolint:forcetypeassert
	assert.Equal(t, 1, fe.MaxParallel)
	require.NotNil(t, fe.FailFast)

	res := r.Run(t.Context())
	require.Len(t, res, 1)
	assert.Equal(t, runbatch.ResultStatusError, res[0].Status)

	var failed, cancelled int

	for _, item := range res[0].Children {
		switch item.Status {
		case runbatch.ResultStatusError:
			failed++
		case runbatch.ResultStatusCancelled:
			cancelled++
		default:
			t.Errorf("unexpected status %s for %s", item.Status, item.Label)
		}
	}

	assert.Equal(t, 1, failed, "only the first directory runs before fail_fast cancels the rest")
	assert.Positive(t, cancelled)
}

func TestForEachDirectory_InvalidMaxParallel(t *testing.T) {
	yamlPayload := "type: foreachdirectory\nname: each\nmode: parallel\nmax_parallel: -1\n"
	f := commandregistry.New(Register)
	parent := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent", t.TempDir(), runbatch.RunOnAlways, nil, nil),
	}

	_, err := commands.CreateYAML(t.Context(), (&Commander{}), f, []byte(yamlPayload), parent)
	require.ErrorIs(t, err, commands.ErrInvalidMaxParallel)
}
