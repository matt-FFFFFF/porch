// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package run

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/servicecommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func runServiceCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var factory commands.CommanderFactory = commandregistry.New(
		serialcommand.Register, shellcommand.Register, servicecommand.Register)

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

func pidAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestRun_ServiceStoppedAfterRun(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "porch.yaml")

	require.NoError(t, os.WriteFile(cfg, []byte(`name: service
commands:
  - type: serial
    name: with service
    working_directory: "`+dir+`"
    commands:
      - type: service
        name: daemon
        command_line: 'echo $$ > pid; touch ready; exec sleep 30'
        ready:
          command_line: test -f ready
          interval: 20ms
          timeout: 10s
      - type: shell
        name: uses it
        command_line: 'kill -0 "$(cat pid)"'
`), 0o600))

	start := time.Now()
	out, err := runServiceCommand(t, "-f", cfg, "--stdout", "--success")
	require.NoError(t, err, out)
	assert.Less(t, time.Since(start), 10*time.Second)

	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	require.NoError(t, err)

	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)
	assert.False(t, pidAlive(pid), "the service must not outlive porch")
}
