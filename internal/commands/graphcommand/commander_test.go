// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package graphcommand

import (
	"context"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func newRegistry() *commandregistry.Registry {
	return commandregistry.New(Register, shellcommand.Register)
}

func newParent(t *testing.T) runbatch.Runnable {
	t.Helper()

	return &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent", t.TempDir(), runbatch.RunOnAlways, nil, nil),
	}
}

func TestCommander_CreateFromYaml(t *testing.T) {
	rb, err := commands.CreateYAML(context.Background(), NewCommander(), newRegistry(), []byte(`
type: graph
name: g
id: graph
max_parallel: 3
commands:
  - {type: shell, name: A, id: a, command_line: "true"}
  - {type: shell, name: B, depends_on: [a], command_line: "true"}
`), newParent(t))
	require.NoError(t, err)

	g, ok := rb.(*runbatch.GraphBatch)
	require.True(t, ok)
	assert.Equal(t, "graph", g.ID)
	assert.Equal(t, 3, g.MaxParallel)
	require.Len(t, g.Commands, 2)
	assert.Equal(t, "a", runbatch.NodeIDOf(g.Commands[0]))
	assert.Equal(t, "1", runbatch.NodeIDOf(g.Commands[1]))
}

func TestCommander_CreateFromYaml_CommandGroup(t *testing.T) {
	reg := newRegistry()
	reg.AddCommandGroup("jobs", []any{
		map[string]any{"type": "shell", "name": "A", "id": "a", "command_line": "true"},
		map[string]any{"type": "shell", "name": "B", "depends_on": []any{"a"}, "command_line": "true"},
	})

	rb, err := commands.CreateYAML(context.Background(), NewCommander(), reg, []byte(`
type: graph
name: g
command_group: jobs
`), newParent(t))
	require.NoError(t, err)
	assert.Len(t, rb.(*runbatch.GraphBatch).Commands, 2)
}

func TestCommander_CreateFromYaml_Errors(t *testing.T) {
	_, err := commands.CreateYAML(context.Background(), NewCommander(), newRegistry(), []byte(`
type: graph
name: g
commands:
  - {type: shell, name: A, id: a, depends_on: [b], command_line: "true"}
  - {type: shell, name: B, id: b, depends_on: [a], command_line: "true"}
`), newParent(t))
	require.ErrorIs(t, err, runbatch.ErrDependencyCycle)

	var cmdErr *commands.ErrCommandCreate

	require.ErrorAs(t, err, &cmdErr)

	_, err = commands.CreateYAML(context.Background(), NewCommander(), newRegistry(), []byte(`
type: graph
name: g
max_parallel: -1
`), newParent(t))
	require.ErrorIs(t, err, commands.ErrInvalidMaxParallel)
}

func TestCommander_CreateFromHcl(t *testing.T) {
	disabled := false

	rb, err := commands.CreateHCL(context.Background(), NewCommander(), newRegistry(), &hcl.CommandBlock{
		Type: "graph",
		Name: "g",
		Commands: []*hcl.CommandBlock{
			{Type: "shell", Name: "A", ID: "a", CommandLine: "true"},
			{Type: "shell", Name: "off", CommandLine: "false", Enabled: &disabled},
			{Type: "shell", Name: "B", DependsOn: []string{"a"}, CommandLine: "true"},
		},
	}, newParent(t))
	require.NoError(t, err)

	g, ok := rb.(*runbatch.GraphBatch)
	require.True(t, ok)
	require.Len(t, g.Commands, 2)

	_, err = commands.CreateHCL(context.Background(), NewCommander(), newRegistry(), &hcl.CommandBlock{
		Type: "graph",
		Name: "g",
		Commands: []*hcl.CommandBlock{
			{Type: "shell", Name: "B", DependsOn: []string{"missing"}, CommandLine: "true"},
		},
	}, newParent(t))
	require.ErrorIs(t, err, runbatch.ErrUnknownDependency)
}
