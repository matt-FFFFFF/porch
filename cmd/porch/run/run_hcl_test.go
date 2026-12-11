// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package run

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func Test_isHCL(t *testing.T) {
	t.Parallel()

	testCases := map[string]bool{
		"./testdata/hcl":                                           true,
		"./testdata/hcl/main.porch.hcl":                            true,
		"git::https://example.com/repo//x/main.porch.hcl?ref=main": true,
		"./testdata/test.txt":                                      false,
		"workflow.yaml":                                            false,
		"git::https://example.com/repo//workflow.yaml?ref=main":    false,
		"./does-not-exist":                                         false,
	}

	for in, want := range testCases {
		assert.Equal(t, want, isHCL(in), in)
	}
}

func Test_resolveHCLDir(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dir, cleanup, err := resolveHCLDir(ctx, "./testdata/hcl")
	require.NoError(t, err)
	cleanup()
	assert.Equal(t, "./testdata/hcl", dir)

	dir, cleanup, err = resolveHCLDir(ctx, "./testdata/hcl/main.porch.hcl")
	require.NoError(t, err)
	cleanup()
	assert.Equal(t, "testdata/hcl", dir)
}

func Test_fetchCleanup(t *testing.T) {
	t.Parallel()

	dir, fileName, cleanup, err := fetch(context.Background(), "./testdata/hcl/main.porch.hcl")
	require.NoError(t, err)
	assert.Equal(t, "main.porch.hcl", fileName)
	assert.FileExists(t, filepath.Join(dir, fileName))

	cleanup()

	_, err = os.Stat(dir)
	assert.True(t, os.IsNotExist(err))
}

// runCommand runs a fresh copy of the run command with the given arguments.
func runCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var factory commands.CommanderFactory = commandregistry.New(serialcommand.Register, shellcommand.Register)

	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	ctx = context.WithValue(ctx, commands.FactoryContextKey{}, factory)

	buf := new(bytes.Buffer)
	cmd := NewRunCmd()
	cmd.Writer = buf
	cmd.ErrWriter = buf
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	err := cmd.Run(ctx, append([]string{"run"}, args...))

	return buf.String(), err
}

func TestRun_HCL(t *testing.T) {
	out, err := runCommand(t, "-f", "./testdata/hcl", "--stdout", "--success")
	require.NoError(t, err)
	assert.Contains(t, out, "hello from hcl")
	assert.NotContains(t, out, "Disabled")

	out, err = runCommand(t, "-f", "./testdata/hcl/main.porch.hcl", "--var", "message=overridden", "--stdout", "--success")
	require.NoError(t, err)
	assert.Contains(t, out, "overridden")

	varFile := filepath.Join(t.TempDir(), "vars.tfvars")
	require.NoError(t, os.WriteFile(varFile, []byte(`message = "from var file"`), 0o600))

	out, err = runCommand(t, "-f", "./testdata/hcl", "--var-file", varFile, "--stdout", "--success")
	require.NoError(t, err)
	assert.Contains(t, out, "from var file")

	_, err = runCommand(t, "-f", "./testdata/hcl", "--var", "unknown=1")
	require.Error(t, err)

	_, err = runCommand(t, "-f", "./testdata/hcl", "--var", "novalue")
	require.Error(t, err)
}

func writeHCLConfig(t *testing.T, content string) string {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.porch.hcl"), []byte(content), 0o600))

	return dir
}

func TestRun_HCLMultipleConfigsVars(t *testing.T) {
	build := writeHCLConfig(t, `
workflow "build" {
  name = "Build"
  command {
    type         = "shell"
    command_line = "echo building"
  }
}
`)
	deploy := writeHCLConfig(t, `
variable "env" {
  type    = string
  default = "dev"
}

workflow "deploy" {
  name = "Deploy"
  command {
    type         = "shell"
    command_line = "echo deploying to ${var.env}"
  }
}
`)

	out, err := runCommand(t, "-f", build, "-f", deploy, "--var", "env=prod", "--stdout", "--success")
	require.NoError(t, err)
	assert.Contains(t, out, "building")
	assert.Contains(t, out, "deploying to prod")

	_, err = runCommand(t, "-f", build, "-f", deploy, "--var", "unknown=1")
	require.Error(t, err)
}

func TestRun_HCLMissingVarFile(t *testing.T) {
	for _, dir := range []string{".", "./testdata/hcl", "testdata/hcl"} {
		_, err := runCommand(t, "-f", dir, "--var-file", "does-not-exist.tfvars")
		require.Error(t, err, dir)
	}
}
