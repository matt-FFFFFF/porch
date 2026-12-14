// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package eventstore_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/copycwdtotemp"
	"github.com/matt-FFFFFF/porch/internal/commands/foreachdirectory"
	"github.com/matt-FFFFFF/porch/internal/commands/graphcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/parallelcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/pwshcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/servicecommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/eventstore"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var registry = commandregistry.New(
	serialcommand.Register,
	parallelcommand.Register,
	graphcommand.Register,
	foreachdirectory.Register,
	copycwdtotemp.Register,
	shellcommand.Register,
	pwshcommand.Register,
	servicecommand.Register,
)

// exampleCase is an example configuration in the repository's examples directory.
type exampleCase struct {
	// path is relative to the examples directory.
	path string
	// skip, if set, says why the example is not run.
	skip string
	// needs lists the programs the example runs; it is skipped when one is missing.
	needs []string
	// exclusive examples do not run alongside others, e.g. because they listen on a fixed port.
	exclusive bool
}

var exampleCases = []exampleCase{
	{path: "complex-nested.yml"},
	{path: "complex_circular.yml", skip: "the configuration is invalid on purpose (circular command groups)"},
	{path: "copycwd-then-parallel-pwsh.yml", needs: []string{"pwsh"}},
	{path: "copycwd-then-parallel.yml"},
	{path: "data-flow.yaml"},
	{path: "error-test.yaml"},
	{path: "foreachdirectory-example.yaml"},
	{path: "foreachdirectory-skip-test.yml"},
	{path: "graph.yaml"},
	{path: "service.yaml", needs: []string{"python3", "curl"}, exclusive: true},
	{path: "simple-tree-test.yaml"},
	{path: "simple-tui-test.yaml"},
	{path: "skip-test.yaml"},
	{path: "terraform-test-unit.yaml", skip: "needs terraform and the network"},
	{path: "top-level-depends-on.yaml"},
	{path: "tui-demo-with-failures.yaml"},
	{path: "tui-demo.yaml"},
	{path: "hcl/data-flow"},
	{path: "hcl/graph"},
	{path: "hcl/nested", skip: "runs go vet over the whole repository, which is slow"},
	{path: "hcl/service", needs: []string{"python3", "curl"}, exclusive: true},
	{path: "hcl/simple"},
	{path: "hcl/variables", skip: "runs go test on two packages of this repository, which is slow"},
}

// TestResults_MatchRunExamples runs every example configuration and checks that the results built
// from the store's events are those Run returns.
func TestResults_MatchRunExamples(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the example configurations")
	}

	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	examples := filepath.Join(repo, "examples")

	entries, err := os.ReadDir(examples)
	require.NoError(t, err)

	hclEntries, err := os.ReadDir(filepath.Join(examples, "hcl"))
	require.NoError(t, err)

	// Every example is listed, so a new one is not left out without a reason.
	listed := make(map[string]bool, len(exampleCases))
	for _, c := range exampleCases {
		listed[c.path] = true
	}

	for _, e := range entries {
		if !e.IsDir() {
			assert.True(t, listed[e.Name()], "example %s is not in exampleCases", e.Name())
		}
	}

	for _, e := range hclEntries {
		assert.True(t, listed["hcl/"+e.Name()], "example hcl/%s is not in exampleCases", e.Name())
	}

	for _, c := range exampleCases {
		t.Run(c.path, func(t *testing.T) {
			if c.skip != "" {
				t.Skip(c.skip)
			}

			for _, prog := range c.needs {
				if _, err := exec.LookPath(prog); err != nil {
					t.Skipf("needs %s", prog)
				}
			}

			if !c.exclusive {
				t.Parallel()
			}

			p := compileExample(t, filepath.Join(examples, c.path))
			assertResultsMatch(t, p, repo)
		})
	}
}

// runCases are configurations that end in the ways the examples do not: cancelled, timed out,
// skipped by an if expression, and items stopped by fail-fast.
var runCases = map[string]string{
	"fail-fast cancels a sibling": `
name: fail fast
commands:
  - type: parallel
    name: P
    fail_fast: true
    commands:
      - { type: shell, name: fails, command_line: "echo oops >&2; exit 3" }
      - { type: shell, name: cancelled, command_line: "sleep 5" }
  - { type: shell, name: after, command_line: "echo after" }
  - { type: shell, name: always, command_line: "echo always", runs_on_condition: always }
`,
	"timeout stops a command": `
name: timeout
commands:
  - type: serial
    name: S
    timeout: 300ms
    commands:
      - { type: shell, name: slow, command_line: "sleep 5" }
      - { type: shell, name: not reached, command_line: "echo no" }
`,
	"if expressions and self skip": `
name: skips
commands:
  - { type: shell, name: off, if: "env.PORCH_TEST_UNSET_VAR == 'x'", command_line: "echo no" }
  - { type: shell, name: self skip, command_line: "exit 78" }
  - { type: shell, name: skip codes, command_line: "exit 4", skip_exit_codes: [4] }
  - { type: shell, name: skipped after, command_line: "echo no" }
`,
	"commands without a name": `
name: unnamed
commands:
  - { type: shell, command_line: "echo one" }
  - type: serial
    commands:
      - { type: shell, command_line: "echo two" }
`,
	"foreach with fail-fast items": `
name: foreach
commands:
  - type: foreachdirectory
    name: each
    working_directory: ./internal/plan
    mode: parallel
    max_parallel: 1
    fail_fast: true
    depth: 1
    commands:
      - { type: shell, name: fails, command_line: "exit 1" }
  - type: foreachdirectory
    name: each serial
    working_directory: ./cmd
    mode: serial
    depth: 1
    working_directory_strategy: item_relative
    commands:
      - type: serial
        name: inner
        commands:
          - { type: shell, name: pwd, command_line: "pwd" }
`,
}

// TestResults_MatchRunCases runs configurations that cover the outcomes the examples do not, and
// checks that the results built from the store's events are those Run returns.
func TestResults_MatchRunCases(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	for name, yaml := range runCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, err := config.CompileYAML(t.Context(), registry, []byte(yaml))
			require.NoError(t, err)

			assertResultsMatch(t, p, repo)
		})
	}
}

// TestResults_MatchRootForeach runs a plan whose root is a foreach, which configurations do not
// make but plans from other tools can: the IDs of the root's children have no prefix.
func TestResults_MatchRootForeach(t *testing.T) {
	t.Parallel()

	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	root := &plan.Node{
		Type: plan.TypeForEachDirectory, Label: "each", Cwd: "./cmd", RunsOn: "success",
		Spec: &plan.ForEachSpec{Mode: "serial", Depth: 1, CwdStrategy: "item_relative"},
	}
	root.AddChild(&plan.Node{
		Type: plan.TypeShell, Label: "item", Cwd: ".", RunsOn: "success", Template: true,
		Spec: &plan.ShellSpec{CommandLine: "echo $ITEM"},
	})

	p, err := plan.Finalize("root foreach", nil, root)
	require.NoError(t, err)

	got, want := runBoth(t.Context(), t, p, filepath.Join(repo, "cmd"))
	require.Len(t, want, 1)
	require.NotEmpty(t, want[0].Children)
	require.NotEmpty(t, want[0].Children[0].Children, "the items ran their command")
	assert.Equal(t, comparable(want), comparable(got))
}

// TestResults_MatchCancelledRun checks the results of a run cancelled while a command runs: the
// command is cancelled and the commands after it never start.
func TestResults_MatchCancelledRun(t *testing.T) {
	const yaml = `
name: cancelled
commands:
  - { type: shell, name: slow, command_line: "sleep 5" }
  - { type: shell, name: never starts, command_line: "echo no" }
`

	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	p, err := config.CompileYAML(t.Context(), registry, []byte(yaml))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	stop := time.AfterFunc(300*time.Millisecond, cancel)
	defer stop.Stop()

	got, want := runBoth(ctx, t, p, repo)
	assert.Equal(t, comparable(want), comparable(got))
	require.Len(t, want[0].Children, 2)
	assert.True(t, want[0].Children[1].StartedAt.IsZero(), "the second command never started")
}

func compileExample(t *testing.T, path string) *plan.Plan {
	t.Helper()

	if strings.HasPrefix(filepath.Base(filepath.Dir(path)), "hcl") {
		p, _, err := config.CompileHCL(t.Context(), registry, path, nil, config.HCLBuildOptions{})
		require.NoError(t, err)

		return p
	}

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	p, err := config.CompileYAML(t.Context(), registry, data)
	require.NoError(t, err)

	return p
}

// assertResultsMatch runs the plan in dir and checks that the results built from the store's
// events are those Run returned, apart from times.
func assertResultsMatch(t *testing.T, p *plan.Plan, dir string) {
	t.Helper()

	got, want := runBoth(t.Context(), t, p, dir)
	require.NotEmpty(t, want)
	assert.Equal(t, comparable(want), comparable(got))
}

// runBoth runs the plan in dir, reporting to a store, and returns the results built from the
// store and those Run returned.
func runBoth(ctx context.Context, t *testing.T, p *plan.Plan, dir string) (got, want runbatch.Results) {
	t.Helper()

	r, err := commands.FromPlan(ctx, p, registry)
	require.NoError(t, err)

	// Run in the repository, as the examples expect, without changing the test's own directory.
	root, ok := r.(interface{ SetCwd(static, rel string) })
	require.True(t, ok)
	root.SetCwd(dir, "")

	store := eventstore.New(nil)
	r.SetProgressReporter(store)

	want = r.Run(ctx)
	runbatch.StopServices(ctx)
	store.Close()

	return store.Results(p), want
}

// result is the part of a runbatch.Result that the comparison looks at: everything but times.
type result struct {
	Label     string
	Type      string
	Status    string
	ExitCode  int
	Error     string
	Cwd       string
	NewCwd    string
	StdOut    string
	StdErr    string
	LogFile   string
	Truncated bool
	Started   bool
	Outputs   map[string]string
	Children  []result
}

func comparable(rs runbatch.Results) []result {
	if len(rs) == 0 {
		return nil
	}

	out := make([]result, len(rs))

	for i, r := range rs {
		c := result{
			Label:     r.Label,
			Type:      r.Type,
			Status:    r.Status.String(),
			ExitCode:  r.ExitCode,
			Cwd:       r.Cwd,
			NewCwd:    r.NewCwd(),
			StdOut:    string(r.StdOut),
			StdErr:    string(r.StdErr),
			LogFile:   r.LogFile,
			Truncated: r.Truncated,
			Started:   !r.StartedAt.IsZero(),
			Children:  comparable(r.Children),
		}

		if r.Error != nil {
			c.Error = r.Error.Error()
		}

		if len(r.Outputs) > 0 {
			c.Outputs = r.Outputs
		}

		out[i] = c
	}

	return out
}
