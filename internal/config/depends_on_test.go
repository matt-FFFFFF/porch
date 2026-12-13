// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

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

const yamlTopLevelDependsOn = `
name: Jobs
commands:
  - type: serial
    name: Serial1
    id: one
    depends_on: [three]
    commands:
      - type: shell
        name: s1
        command_line: "true"
  - type: serial
    name: Serial2
    depends_on: [one, four]
    commands:
      - type: shell
        name: s2
        command_line: "true"
  - type: serial
    name: Serial3
    id: three
    commands:
      - type: shell
        name: s3
        command_line: "true"
  - type: serial
    name: Serial4
    id: four
    commands:
      - type: shell
        name: s4
        command_line: "true"
`

func TestBuildFromYAML_TopLevelWithoutDependsOnIsSerial(t *testing.T) {
	rb, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(`
name: Plain
commands:
  - type: shell
    name: a
    id: a
    command_line: "true"
  - type: shell
    name: b
    command_line: "true"
`))
	require.NoError(t, err)
	assert.IsType(t, (*runbatch.SerialBatch)(nil), rb)
}

func TestBuildFromYAML_TopLevelDependsOnIsGraph(t *testing.T) {
	rb, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(yamlTopLevelDependsOn))
	require.NoError(t, err)

	g, ok := rb.(*runbatch.GraphBatch)
	require.True(t, ok, "expected GraphBatch, got %T", rb)
	assert.Equal(t, "Jobs", g.Label)
	require.Len(t, g.Commands, 4)

	for _, c := range g.Commands {
		assert.Same(t, g, c.GetParent())
	}

	res := g.Run(context.Background())
	assert.Equal(t, runbatch.ResultStatusSuccess, res[0].Status)
}

func TestBuildFromYAML_GraphCommand(t *testing.T) {
	rb, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(`
name: Graph
commands:
  - type: graph
    name: g
    max_parallel: 2
    commands:
      - type: shell
        name: A
        id: a
        command_line: "true"
      - type: shell
        name: X
        id: x
        command_line: "true"
      - type: shell
        name: B
        depends_on: [a]
        command_line: "true"
      - type: foreachdirectory
        name: C
        depends_on: [a, x]
        mode: parallel
        working_directory_strategy: item_relative
        commands:
          - type: shell
            name: each
            command_line: "true"
`))
	require.NoError(t, err)

	top, ok := rb.(*runbatch.SerialBatch)
	require.True(t, ok)

	g, ok := top.Commands[0].(*runbatch.GraphBatch)
	require.True(t, ok, "expected GraphBatch, got %T", top.Commands[0])
	assert.Equal(t, 2, g.MaxParallel)
	require.Len(t, g.Commands, 4)
}

// Ids are local to their graph, so separate graphs, and a command group used twice, can reuse them.
func TestBuildFromYAML_IDsAreLocalToTheirGraph(t *testing.T) {
	rb, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(`
name: t
command_groups:
  - name: jobs
    commands:
      - {type: shell, name: Build, id: build, command_line: "true"}
      - {type: shell, name: Test, depends_on: [build], command_line: "true"}
commands:
  - {type: graph, name: First, id: first, command_group: jobs}
  - {type: graph, name: Second, id: second, command_group: jobs}
  - {type: graph, name: Third, depends_on: [first, second], commands: [
      {type: shell, name: Build, id: build, command_line: "true"}
    ]}
`))
	require.NoError(t, err)

	res := rb.Run(context.Background())
	assert.Equal(t, runbatch.ResultStatusSuccess, res[0].Status)
}

func TestBuildFromYAML_DependencyErrors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr error
		msg     string
	}{
		{
			name: "top-level cycle",
			yaml: `
name: t
commands:
  - {type: shell, name: A, id: a, depends_on: [b], command_line: "true"}
  - {type: shell, name: B, id: b, depends_on: [a], command_line: "true"}
`,
			wantErr: runbatch.ErrDependencyCycle,
			msg:     "a → b → a",
		},
		{
			name: "top-level unknown id",
			yaml: `
name: t
commands:
  - {type: shell, name: A, depends_on: [missing], command_line: "true"}
`,
			wantErr: runbatch.ErrUnknownDependency,
			msg:     `"A" depends on "missing"`,
		},
		{
			name: "top-level duplicate id",
			yaml: `
name: t
commands:
  - {type: shell, name: A, id: a, command_line: "true"}
  - {type: shell, name: B, id: a, depends_on: [a], command_line: "true"}
`,
			wantErr: runbatch.ErrDuplicateID,
			msg:     `"a" is used by both "A" and "B"`,
		},
		{
			name: "graph command cycle",
			yaml: `
name: t
commands:
  - type: graph
    name: g
    commands:
      - {type: shell, name: A, id: a, depends_on: [a], command_line: "true"}
`,
			wantErr: runbatch.ErrDependencyCycle,
			msg:     "a → a",
		},
		{
			name: "depends_on in a parallel batch",
			yaml: `
name: t
commands:
  - type: parallel
    name: p
    commands:
      - {type: shell, name: A, id: a, command_line: "true"}
      - {type: shell, name: B, depends_on: [a], command_line: "true"}
`,
			wantErr: commands.ErrDependsOnOutsideGraph,
			msg:     `command "B" is inside "p"`,
		},
		{
			name: "depends_on in a serial batch under a top-level graph",
			yaml: `
name: t
commands:
  - {type: shell, name: A, id: a, command_line: "true"}
  - type: serial
    name: s
    depends_on: [a]
    commands:
      - {type: shell, name: B, depends_on: [a], command_line: "true"}
`,
			wantErr: commands.ErrDependsOnOutsideGraph,
			msg:     `command "B" is inside "s"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.BuildFromYAML(context.Background(), testRegistry, []byte(tc.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.msg)

			// Some errors pass through the registry, which formats rather than wraps them.
			if tc.wantErr != nil {
				assert.Contains(t, err.Error(), tc.wantErr.Error())
			}
		})
	}
}

const hclDependsOn = `
workflow "jobs" {
  name = "Jobs"

  command {
    type         = "shell"
    name         = "A"
    id           = "a"
    command_line = "true"
  }

  command {
    type         = "graph"
    name         = "G"
    depends_on   = ["a"]

    command {
      type         = "shell"
      name         = "X"
      id           = "x"
      command_line = "true"
    }

    command {
      type         = "shell"
      name         = "Y"
      depends_on   = ["x"]
      command_line = "true"
    }
  }
}
`

func TestBuildFromHCL_DependsOn(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{mainHclFile: hclDependsOn})

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
	require.NoError(t, err)

	top, ok := rb.(*runbatch.GraphBatch)
	require.True(t, ok, "expected GraphBatch, got %T", rb)
	require.Len(t, top.Commands, 2)

	inner, ok := top.Commands[1].(*runbatch.GraphBatch)
	require.True(t, ok)
	assert.Equal(t, []string{"a"}, inner.DependsOn)
	assert.Equal(t, []string{"x"}, inner.Commands[1].(*runbatch.OSCommand).DependsOn)

	res := top.Run(context.Background())
	assert.Equal(t, runbatch.ResultStatusSuccess, res[0].Status)
}

func TestBuildFromHCL_WithoutDependsOnIsSerial(t *testing.T) {
	dir := writeHclFiles(t, map[string]string{mainHclFile: hclSingleWorkflow})

	rb, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
	require.NoError(t, err)
	assert.IsType(t, (*runbatch.SerialBatch)(nil), rb)
}

func TestBuildFromHCL_DependencyErrors(t *testing.T) {
	tests := []struct {
		name string
		hcl  string
		msg  string
	}{
		{
			name: "cycle",
			hcl: `
workflow "w" {
  name = "W"
  command {
    type = "shell"
    name = "A"
    id = "a"
    depends_on = ["b"]
    command_line = "true"
  }
  command {
    type = "shell"
    name = "B"
    id = "b"
    depends_on = ["a"]
    command_line = "true"
  }
}
`,
			msg: "a → b → a",
		},
		{
			name: "depends_on in a serial batch",
			hcl: `
workflow "w" {
  name = "W"
  command {
    type = "serial"
    name = "S"
    command {
      type = "shell"
      name = "A"
      id = "a"
      command_line = "true"
    }
    command {
      type = "shell"
      name = "B"
      depends_on = ["a"]
      command_line = "true"
    }
  }
}
`,
			msg: commands.ErrDependsOnOutsideGraph.Error(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeHclFiles(t, map[string]string{mainHclFile: tc.hcl})

			_, err := config.BuildFromHCL(context.Background(), testRegistry, dir, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.msg)
		})
	}
}
