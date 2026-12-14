// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package servicecommand

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/graphcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testRegistry = commandregistry.New(serialcommand.Register, graphcommand.Register, Register)

func parent() *runbatch.SerialBatch {
	return &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent", "/parent", runbatch.RunOnAlways, nil, nil),
	}
}

func TestCreateFromYaml(t *testing.T) {
	ctx := context.Background()

	t.Run("block style ready", func(t *testing.T) {
		r, err := commands.CreateYAML(ctx, NewCommander(), testRegistry, []byte(`
type: service
name: docker daemon
command_line: dockerd
output_file: dockerd.log
env:
  FOO: bar
ready:
  command_line: docker info
  interval: 250ms
  timeout: 60s
  success_exit_codes: [0, 3]
`), parent())
		require.NoError(t, err)

		svc, ok := r.(*runbatch.ServiceCommand)
		require.True(t, ok)
		assert.Equal(t, "docker daemon", svc.Label)
		assert.Equal(t, runbatch.ServiceCommandType, svc.GetType())
		assert.Contains(t, svc.Args, "dockerd")
		assert.Equal(t, "dockerd.log", svc.OutputFile)
		assert.Equal(t, "bar", svc.Env["FOO"])
		require.NotNil(t, svc.Ready)
		assert.Contains(t, svc.Ready.Args, "docker info")
		assert.Equal(t, 250*time.Millisecond, svc.Ready.Interval)
		assert.Equal(t, 60*time.Second, svc.Ready.Timeout)
		assert.Equal(t, []int{0, 3}, svc.Ready.SuccessExitCodes)
	})

	t.Run("flow style ready", func(t *testing.T) {
		r, err := commands.CreateYAML(ctx, NewCommander(), testRegistry, []byte(`
type: service
name: docker daemon
command_line: dockerd
ready: { command_line: "docker info", interval: 250ms, timeout: 60s }
`), parent())
		require.NoError(t, err)

		svc := r.(*runbatch.ServiceCommand) //nolint:forcetypeassert
		require.NotNil(t, svc.Ready)
		assert.Equal(t, 250*time.Millisecond, svc.Ready.Interval)
	})

	t.Run("no ready uses defaults", func(t *testing.T) {
		r, err := commands.CreateYAML(ctx, NewCommander(), testRegistry, []byte(`
type: service
command_line: sleep 100
`), parent())
		require.NoError(t, err)
		assert.Nil(t, r.(*runbatch.ServiceCommand).Ready) //nolint:forcetypeassert
	})

	errCases := map[string]struct {
		yaml string
		err  error
	}{
		"empty command line": {"type: service\nname: x\n", ErrEmptyCommandLine},
		"empty ready command line": {
			"type: service\ncommand_line: a\nready:\n  interval: 1s\n", ErrEmptyCommandLine,
		},
		"timeout not allowed": {"type: service\ncommand_line: a\ntimeout: 5s\n", ErrTimeoutNotAllowed},
		"bad interval": {
			"type: service\ncommand_line: a\nready:\n  command_line: b\n  interval: soon\n", ErrInvalidDuration,
		},
		"negative timeout": {
			"type: service\ncommand_line: a\nready:\n  command_line: b\n  timeout: -1s\n", ErrInvalidDuration,
		},
	}

	for name, tc := range errCases {
		t.Run(name, func(t *testing.T) {
			_, err := commands.CreateYAML(ctx, NewCommander(), testRegistry, []byte(tc.yaml), parent())
			require.ErrorIs(t, err, tc.err)
		})
	}
}

func TestCreateFromYaml_ViaRegistry(t *testing.T) {
	r, err := commands.CreateRunnableYAML(context.Background(), testRegistry, []byte(`
type: service
name: svc
command_line: sleep 100
`), parent())
	require.NoError(t, err)
	assert.IsType(t, &runbatch.ServiceCommand{}, r)
}

func TestCreateFromHcl(t *testing.T) {
	ctx := context.Background()

	r, err := commands.CreateHCL(ctx, NewCommander(), testRegistry, &hcl.CommandBlock{
		Type:        "service",
		Name:        "svc",
		CommandLine: "sleep 100",
		Ready:       &hcl.ReadyBlock{CommandLine: "true", Interval: "100ms", Timeout: "5s"},
	}, parent())
	require.NoError(t, err)

	svc := r.(*runbatch.ServiceCommand) //nolint:forcetypeassert
	require.NotNil(t, svc.Ready)
	assert.Equal(t, 100*time.Millisecond, svc.Ready.Interval)
	assert.Equal(t, 5*time.Second, svc.Ready.Timeout)

	_, err = commands.CreateHCL(ctx, NewCommander(), testRegistry, &hcl.CommandBlock{
		Type: "service", CommandLine: "a", Timeout: "1s",
	}, parent())
	require.ErrorIs(t, err, ErrTimeoutNotAllowed)

	_, err = commands.CreateHCL(ctx, NewCommander(), testRegistry, &hcl.CommandBlock{
		Type: "service", CommandLine: "a", Ready: &hcl.ReadyBlock{CommandLine: "b", Interval: "0s"},
	}, parent())
	require.ErrorIs(t, err, ErrInvalidDuration)
}

func TestSchemaDocumentsReadyFields(t *testing.T) {
	fields := NewCommander().GetSchemaFields()

	var ready *struct{ props []string }

	for _, f := range fields {
		if f.Name == "ready" {
			ready = &struct{ props []string }{}
			for name := range f.Properties {
				ready.props = append(ready.props, name)
			}
		}
	}

	require.NotNil(t, ready)
	assert.ElementsMatch(t, []string{"command_line", "interval", "timeout", "success_exit_codes"}, ready.props)

	var buf bytes.Buffer
	require.NoError(t, NewCommander().WriteYAMLExample(&buf))
	assert.Contains(t, buf.String(), "ready")
}

var _ commands.Commander = (*Commander)(nil)
