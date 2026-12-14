// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package apply_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/matt-FFFFFF/porch/cmd/porch/apply"
	porchplan "github.com/matt-FFFFFF/porch/cmd/porch/plan"
	"github.com/matt-FFFFFF/porch/cmd/porch/run"
	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/graphcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/parallelcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// porch runs one porch command, as main does, and returns what it wrote.
func porch(t *testing.T, cmd *cli.Command, args ...string) (string, error) {
	t.Helper()

	var factory commands.CommanderFactory = commandregistry.New(
		serialcommand.Register, parallelcommand.Register, graphcommand.Register, shellcommand.Register,
	)

	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	ctx = context.WithValue(ctx, commands.FactoryContextKey{}, factory)

	buf := new(bytes.Buffer)
	cmd.Writer = buf
	cmd.ErrWriter = buf
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	err := cmd.Run(ctx, append([]string{cmd.Name}, args...))

	return buf.String(), err
}

// writeConfig writes a configuration whose commands append to log, and returns its path.
func writeConfig(t *testing.T, dir, log string) string {
	t.Helper()

	cfg := `name: equivalence
mask: [PORCH_TEST_TOKEN]
commands:
  - type: shell
    id: first
    name: first
    command_line: echo "first $GREETING" >> "$LOG"
    env:
      GREETING: hello
      PORCH_TEST_TOKEN: not-in-the-plan
  - type: graph
    name: graph
    commands:
      - {type: shell, id: a, name: a, command_line: echo a >> "$LOG"}
      - type: shell
        id: b
        name: b
        command_line: echo "b $PORCH_TEST_TOKEN" >> "$LOG"
        depends_on: [a]
        env: {PORCH_TEST_TOKEN: x}
  - {type: shell, name: skipped, command_line: echo skipped >> "$LOG", if: "false"}
  - {type: shell, name: last, command_line: echo last >> "$LOG", runs_on_condition: always}
`
	cfg = strings.ReplaceAll(cfg, "$LOG", log)

	path := filepath.Join(dir, "porch.yaml")
	require.NoError(t, os.WriteFile(path, []byte(cfg), 0o600))

	return path
}

var durations = regexp.MustCompile(`\(<?\d[^)]*\)`)

func TestPlanApply_SameAsRun(t *testing.T) {
	dir := t.TempDir()
	runLog := filepath.Join(dir, "run.log")
	applyLog := filepath.Join(dir, "apply.log")
	planFile := filepath.Join(dir, "plan.json")

	t.Setenv("PORCH_TEST_TOKEN", "from-env")

	runOut, err := porch(t, run.NewRunCmd(), "-f", writeConfig(t, dir, runLog))
	require.NoError(t, err, runOut)

	cfg := writeConfig(t, dir, applyLog)

	planOut, err := porch(t, porchplan.NewPlanCmd(), "-f", cfg, "--out", planFile)
	require.NoError(t, err, planOut)
	assert.Contains(t, planOut, "if: false → will skip")

	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "not-in-the-plan")

	applyOut, err := porch(t, apply.NewApplyCmd(), planFile)
	require.NoError(t, err, applyOut)

	runLines, err := os.ReadFile(runLog)
	require.NoError(t, err)
	applyLines, err := os.ReadFile(applyLog)
	require.NoError(t, err)

	// Masked values come from the environment when the plan is applied, and from the
	// configuration when it is run.
	assert.Equal(t, "first hello\na\nb x\nlast\n", string(runLines))
	assert.Equal(t, "first hello\na\nb from-env\nlast\n", string(applyLines))

	assert.Equal(t, durations.ReplaceAllString(runOut, ""), durations.ReplaceAllString(applyOut, ""))
}

func TestApply_UnsetEnvRef(t *testing.T) {
	dir := t.TempDir()
	planFile := filepath.Join(dir, "plan.json")

	out, err := porch(t, porchplan.NewPlanCmd(), "-f", writeConfig(t, dir, filepath.Join(dir, "log")), "--out", planFile)
	require.NoError(t, err, out)

	t.Setenv("PORCH_TEST_TOKEN", "") // restored after the test
	require.NoError(t, os.Unsetenv("PORCH_TEST_TOKEN"))

	_, err = porch(t, apply.NewApplyCmd(), planFile)
	require.Error(t, err)

	_, statErr := os.Stat(filepath.Join(dir, "log"))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "nothing ran")
}

func TestApply_EventsToStdoutKeepsErrorsOffStdout(t *testing.T) {
	// With --events -, stdout carries only JSON Lines, even when the plan cannot be read.
	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)

	cmd := apply.NewApplyCmd()
	cmd.Writer, cmd.ErrWriter = stdout, stderr
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	t.Cleanup(func() { ctxlog.SetOutput(os.Stderr) })

	err := cmd.Run(ctx, []string{"apply", "--events", "-", filepath.Join(t.TempDir(), "missing.json")})
	require.Error(t, err)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "opening plan file")
}

func TestApply_RejectsConfigFlags(t *testing.T) {
	for _, args := range [][]string{
		{"-f", "x.yaml", "plan.json"},
		{"--var", "a=b", "plan.json"},
		{"--var-file", "v.tfvars", "plan.json"},
		{},
		{"one.json", "two.json"},
	} {
		_, err := porch(t, apply.NewApplyCmd(), args...)
		assert.Error(t, err, "%v", args)
	}
}

func TestApply_RejectsChangedPlan(t *testing.T) {
	dir := t.TempDir()
	planFile := filepath.Join(dir, "plan.json")

	t.Setenv("PORCH_TEST_TOKEN", "v")

	out, err := porch(t, porchplan.NewPlanCmd(), "-f", writeConfig(t, dir, filepath.Join(dir, "log")), "--out", planFile)
	require.NoError(t, err, out)

	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, bytes.Replace(data, []byte("echo a"), []byte("echo z"), 1), 0o600))

	_, err = porch(t, apply.NewApplyCmd(), planFile)
	require.Error(t, err)

	_, statErr := os.Stat(filepath.Join(dir, "log"))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "nothing ran")
}

func TestPlan_JSON(t *testing.T) {
	dir := t.TempDir()

	out, err := porch(t, porchplan.NewPlanCmd(), "-f", writeConfig(t, dir, filepath.Join(dir, "log")), "--json")
	require.NoError(t, err, out)

	// Logs go to stderr, so stdout is the plan file alone.
	p, err := plan.Read(strings.NewReader(out))
	require.NoError(t, err)
	assert.Equal(t, "equivalence", p.Name)

	_, statErr := os.Stat(filepath.Join(dir, "log"))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "plan runs nothing")
}

func TestValidate(t *testing.T) {
	dir := t.TempDir()

	out, err := porch(t, porchplan.NewValidateCmd(), "-f", writeConfig(t, dir, filepath.Join(dir, "log")))
	require.NoError(t, err, out)
	assert.Contains(t, out, "The configuration is valid.")

	bad := filepath.Join(dir, "bad.yaml")
	badYAML := "name: x\ncommands:\n  - {type: shell, command_line: echo, comand: typo}\n"
	require.NoError(t, os.WriteFile(bad, []byte(badYAML), 0o600))

	_, err = porch(t, porchplan.NewValidateCmd(), "-f", bad)
	require.Error(t, err)
}
