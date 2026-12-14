// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/foreachdirectory"
	"github.com/matt-FFFFFF/porch/internal/commands/graphcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/pwshcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func compileYAML(t *testing.T, yamlData string) *plan.Plan {
	t.Helper()

	p, err := config.CompileYAML(t.Context(), testRegistry, []byte(yamlData))
	require.NoError(t, err)

	return p
}

func node(t *testing.T, p *plan.Plan, id string) plan.Node {
	t.Helper()

	n, ok := p.Node(id)
	require.True(t, ok, "plan has no node %s", id)

	return n
}

func TestCompileYAML_StableIDs(t *testing.T) {
	const yamlData = `
name: ids
commands:
  - type: shell
    name: first
    command_line: echo 1
  - type: graph
    id: build
    name: Build
    commands:
      - type: shell
        id: compile
        name: Compile
        command_line: echo compile
      - type: shell
        name: Package
        command_line: echo package
        depends_on: [compile]
`

	p := compileYAML(t, yamlData)

	var got []string
	for _, n := range p.Nodes {
		got = append(got, n.ID)
	}

	assert.Equal(t, []string{".", "0", "build", "build/compile", "build/1"}, got)
	assert.Equal(t, []string{"build/compile"}, node(t, p, "build/1").Needs)
	assert.Equal(t, []string{"0"}, node(t, p, "build").Needs)
	assert.Equal(t, []string{"ids", "Build", "Package"}, node(t, p, "build/1").LabelPath)
}

func TestCompileYAML_ErrorClasses(t *testing.T) {
	tests := map[string]struct {
		yaml string
		err  error
		msg  string
	}{
		"unknown field": {
			yaml: "name: x\ncommands:\n  - type: shell\n    name: a\n    command_line: echo\n    comand: typo\n",
			err:  commands.ErrUnknownField,
			msg:  "comand",
		},
		"unknown top-level field": {
			yaml: "name: x\ncomands: []\ncommands:\n  - type: shell\n    command_line: echo\n",
			err:  commands.ErrUnknownField,
		},
		"missing command group": {
			yaml: "name: x\ncommands:\n  - type: serial\n    name: a\n    command_group: missing\n",
			err:  commands.ErrUnknownCommandGroup,
		},
		"cycle": {
			yaml: "name: x\ncommands:\n" +
				"  - {type: shell, id: a, command_line: echo, depends_on: [b]}\n" +
				"  - {type: shell, id: b, command_line: echo, depends_on: [a]}\n",
			err: plan.ErrDependencyCycle,
		},
		"unknown id": {
			yaml: "name: x\ncommands:\n  - {type: shell, id: a, command_line: echo, depends_on: [nope]}\n",
			err:  plan.ErrUnknownDependency,
		},
		"duplicate id": {
			yaml: "name: x\ncommands:\n" +
				"  - {type: shell, id: a, command_line: echo}\n" +
				"  - {type: shell, id: a, command_line: echo}\n",
			err: plan.ErrDuplicateID,
		},
		"invalid id": {
			yaml: "name: x\ncommands:\n  - {type: shell, id: a/b, command_line: echo}\n",
			err:  plan.ErrInvalidID,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := config.CompileYAML(t.Context(), commandregistry.New(
				serialcommand.Register, graphcommand.Register, shellcommand.Register,
			), []byte(tc.yaml))
			require.ErrorIs(t, err, tc.err)

			if tc.msg != "" {
				assert.Contains(t, err.Error(), tc.msg)
			}
		})
	}
}

func TestCompileYAML_NoSideEffects(t *testing.T) {
	// Compiling looks nothing up and touches nothing: no pwsh on PATH, a missing working
	// directory and a missing script file are all fine until the plan is built and run.
	t.Setenv("PATH", "")

	dir := t.TempDir()
	missing := filepath.Join(dir, "does-not-exist")

	factory := commandregistry.New(serialcommand.Register, shellcommand.Register, pwshcommand.Register)

	p, err := config.CompileYAML(t.Context(), factory, []byte(`
name: side effects
commands:
  - type: pwsh
    name: inline
    script: Write-Output "hi"
  - type: pwsh
    name: from file
    script_file: `+missing+`/script.ps1
  - type: shell
    name: missing cwd
    working_directory: `+missing+`
    command_line: touch created
`))
	require.NoError(t, err)
	assert.Len(t, p.Nodes, 4)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "compiling created no files")
}

func TestCompileYAML_SecretIDInNestedGraph(t *testing.T) {
	// Duplicate ids in a nested graph that hold a masked value are refused without quoting them.
	_, err := config.CompileYAML(t.Context(), testRegistry, []byte(`
name: x
mask: [TOKEN]
commands:
  - type: graph
    name: g
    commands:
      - {type: shell, id: s3cr3t-value, command_line: echo, env: {TOKEN: s3cr3t-value}}
      - {type: shell, id: s3cr3t-value, command_line: echo}
`))
	require.ErrorIs(t, err, plan.ErrSecretInPlan)
	assert.NotContains(t, err.Error(), "s3cr3t-value")
}

func TestCompileYAML_StaticIf(t *testing.T) {
	p := compileYAML(t, `
name: if
commands:
  - {type: shell, name: yes, command_line: echo, if: "1 == 1"}
  - {type: shell, name: no, command_line: echo, if: "false"}
  - {type: shell, name: later, command_line: echo, if: "success()"}
  - {type: shell, name: env, command_line: echo, if: "env.X == 'a'"}
  - {type: shell, name: outputs, command_line: echo, if: "commands.yes.outputs.v != ''"}
  - {type: shell, name: clock, command_line: echo, if: "now() < date('2027-01-01')"}
  - {type: shell, name: dollar env, command_line: echo, if: "'DEPLOY' in $env['env']"}
`)

	isTrue, isFalse := true, false

	assert.Equal(t, &isTrue, node(t, p, "0").IfStatic)
	assert.Equal(t, &isFalse, node(t, p, "1").IfStatic)
	assert.Nil(t, node(t, p, "2").IfStatic, "status functions are known after apply")
	assert.Nil(t, node(t, p, "3").IfStatic, "env is known after apply")
	assert.Nil(t, node(t, p, "4").IfStatic, "outputs are known after apply")
	assert.Nil(t, node(t, p, "5").IfStatic, "the clock is read when the plan runs")
	assert.Nil(t, node(t, p, "6").IfStatic, "$env is the run-time environment")
}

func TestCompileYAML_InvalidIfIsACompileError(t *testing.T) {
	_, err := config.CompileYAML(t.Context(), testRegistry, []byte(`
name: if
commands:
  - {type: shell, name: bad, command_line: echo, if: "1 +"}
`))
	require.Error(t, err)
}

func TestCompileYAML_KnownAfterApply(t *testing.T) {
	p := compileYAML(t, `
name: kaa
commands:
  - type: shell
    id: v
    name: version
    command_line: echo version=1 >> "$PORCH_OUTPUT"
  - type: shell
    name: uses output
    command_line: echo "$V"
    env:
      V: "${{ commands.v.outputs.version }}"
  - type: copycwdtotemp
    name: copy
  - type: parallel
    name: after copy
    commands:
      - {type: shell, name: inside, command_line: pwd}
      - type: foreachdirectory
        name: each
        mode: serial
        depth: 1
        working_directory_strategy: item_relative
        commands:
          - {type: shell, name: per item, command_line: echo "$ITEM"}
`)

	assert.False(t, node(t, p, "v").CwdKnownAfterApply, "before copycwdtotemp the cwd is known")
	assert.False(t, node(t, p, "2").CwdKnownAfterApply, "copycwdtotemp itself runs in the known cwd")
	assert.True(t, node(t, p, "3").CwdKnownAfterApply, "after copycwdtotemp the cwd is the temp dir")
	assert.True(t, node(t, p, "3/0").CwdKnownAfterApply, "children inherit it")
	assert.True(t, node(t, p, "3/1/0").Template, "commands under a foreach run once per item")
	assert.True(t, node(t, p, "3/1/0").CwdKnownAfterApply)

	var text strings.Builder
	require.NoError(t, p.WriteText(&text))
	assert.Contains(t, text.String(), "env: V="+plan.KnownAfterApply)
	assert.Contains(t, text.String(), "runs once per item "+plan.KnownAfterApply)
}

func TestCompileYAML_CopyCwdOnlyAffectsLaterSiblings(t *testing.T) {
	p := compileYAML(t, `
name: copy
commands:
  - type: serial
    name: inner
    commands:
      - {type: copycwdtotemp, name: copy}
      - {type: shell, name: in temp, command_line: pwd}
  - {type: shell, name: outer after, command_line: pwd}
  - {type: copycwdtotemp, name: copy again}
  - {type: shell, name: absolute, working_directory: /tmp, command_line: pwd}
`)

	assert.True(t, node(t, p, "0/1").CwdKnownAfterApply)
	assert.False(t, node(t, p, "1").CwdKnownAfterApply, "a copy inside a batch does not move the batch's siblings")
	assert.False(t, node(t, p, "3").CwdKnownAfterApply, "an absolute working directory is known")
	assert.Equal(t, "/tmp", node(t, p, "3").Cwd)
}

func TestFromPlan_ItemPrecedence(t *testing.T) {
	// ITEM is set for each item, but a command's own ITEM wins.
	dir := t.TempDir()
	for _, d := range []string{"one", "two"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, d), 0o755))
	}

	factory := commandregistry.New(serialcommand.Register, foreachdirectory.Register, shellcommand.Register)

	p, err := config.CompileYAML(t.Context(), factory, []byte(`
name: items
commands:
  - type: foreachdirectory
    name: each
    working_directory: `+dir+`
    mode: serial
    depth: 1
    working_directory_strategy: item_relative
    env:
      ITEM: from-the-foreach
    commands:
      - {type: shell, name: item, command_line: echo "$ITEM" > item.txt}
      - type: shell
        name: own
        command_line: echo "$ITEM" > own.txt
        env:
          ITEM: mine
`))
	require.NoError(t, err)

	r, err := commands.FromPlan(t.Context(), p, factory)
	require.NoError(t, err)

	res := r.Run(t.Context())
	require.False(t, res.HasError(), "%v", res)

	for _, d := range []string{"one", "two"} {
		item, err := os.ReadFile(filepath.Join(dir, d, "item.txt"))
		require.NoError(t, err)
		assert.Equal(t, d+"\n", string(item), "ITEM is the item, not the foreach's env")

		own, err := os.ReadFile(filepath.Join(dir, d, "own.txt"))
		require.NoError(t, err)
		assert.Equal(t, "mine\n", string(own))
	}
}

func TestCompileHCL_MatchesYAMLShape(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.porch.hcl"), []byte(`
workflow "w" {
  name = "W"
  command {
    type         = "shell"
    name         = "A"
    command_line = "echo a"
  }
  command {
    type         = "shell"
    name         = "B"
    command_line = "echo b"
  }
}
`), 0o600))

	p, info, err := config.CompileHCL(t.Context(), testRegistry, dir, nil, config.HCLBuildOptions{})
	require.NoError(t, err)
	assert.Empty(t, info.VariableNames)
	assert.Equal(t, []string{"0"}, node(t, p, "1").Needs)
	assert.Equal(t, []string{"W", "B"}, node(t, p, "1").LabelPath)
}
