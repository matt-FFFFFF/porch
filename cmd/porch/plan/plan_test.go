// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	porchplan "github.com/matt-FFFFFF/porch/cmd/porch/plan"
	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// planCmd runs porch plan with args and returns what it wrote.
func planCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var factory commands.CommanderFactory = commandregistry.New(serialcommand.Register, shellcommand.Register)

	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	ctx = context.WithValue(ctx, commands.FactoryContextKey{}, factory)

	cmd := porchplan.NewPlanCmd()
	buf := new(bytes.Buffer)
	cmd.Writer = buf
	cmd.ErrWriter = buf
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	err := cmd.Run(ctx, append([]string{cmd.Name}, args...))

	return buf.String(), err
}

func writeConfig(t *testing.T) string {
	t.Helper()

	cfg := `name: plan tui
mask: [PORCH_PLAN_TUI_TOKEN]
commands:
  - {type: shell, name: build, command_line: make build}
  - {type: shell, name: deploy, command_line: deploy --token hunter2222}
`

	path := filepath.Join(t.TempDir(), "porch.yaml")
	require.NoError(t, os.WriteFile(path, []byte(cfg), 0o600))

	return path
}

// Without a terminal, porch plan --tui prints the tree the TUI shows, masked.
func TestPlan_TUIWithoutTerminal(t *testing.T) {
	t.Setenv("PORCH_PLAN_TUI_TOKEN", "hunter2222")

	out, err := planCmd(t, "-f", writeConfig(t), "--tui")
	require.NoError(t, err, out)

	assert.Contains(t, out, "Plan preview · 2 commands · nothing runs")
	assert.Contains(t, out, "make build")
	assert.Contains(t, out, "deploy --token ***")
	assert.NotContains(t, out, "hunter2222")
}

func TestPlan_TUIWithJSON(t *testing.T) {
	t.Parallel()

	out, err := planCmd(t, "-f", writeConfig(t), "--tui", "--json")
	require.Error(t, err)
	assert.Contains(t, out, "--json cannot be used with --tui")
}
