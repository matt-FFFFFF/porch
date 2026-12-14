// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package parallelcommand

import (
	"context"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func lifecycleParent(t *testing.T) runbatch.Runnable {
	t.Helper()

	return &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent", t.TempDir(), runbatch.RunOnAlways, nil, nil),
	}
}

func TestCommander_LifecycleFields_YAML(t *testing.T) {
	payload := []byte(`
type: parallel
name: limited
timeout: 45m
max_parallel: 2
fail_fast: true
commands:
  - type: shell
    name: child
    command_line: echo hi
    timeout: 30s
`)

	r, err := commands.CreateYAML(context.Background(), NewCommander(), testRegistry, payload, lifecycleParent(t))
	require.NoError(t, err)

	pb, ok := r.(*runbatch.ParallelBatch)
	require.True(t, ok)
	assert.Equal(t, 45*time.Minute, pb.Timeout)
	assert.Equal(t, 2, pb.MaxParallel)
	require.NotNil(t, pb.FailFast)
	assert.True(t, *pb.FailFast)

	child, ok := pb.Commands[0].(*runbatch.OSCommand)
	require.True(t, ok)
	assert.Equal(t, 30*time.Second, child.Timeout)
}

func TestCommander_LifecycleFields_YAMLDefaults(t *testing.T) {
	payload := []byte(`
type: parallel
name: defaults
commands:
  - type: shell
    name: child
    command_line: echo hi
`)

	r, err := commands.CreateYAML(context.Background(), NewCommander(), testRegistry, payload, lifecycleParent(t))
	require.NoError(t, err)

	pb := r.(*runbatch.ParallelBatch) //nolint:forcetypeassert
	assert.Zero(t, pb.Timeout)
	assert.Zero(t, pb.MaxParallel)
	assert.Nil(t, pb.FailFast, "unset fail_fast falls back to the --fail-fast flag")
}

func TestCommander_LifecycleFields_YAMLInvalid(t *testing.T) {
	tests := map[string]struct {
		yaml    string
		wantErr error
	}{
		"bad timeout": {
			yaml:    "type: parallel\nname: x\ntimeout: soon\n",
			wantErr: commands.ErrInvalidTimeout,
		},
		"negative timeout": {
			yaml:    "type: parallel\nname: x\ntimeout: -5s\n",
			wantErr: commands.ErrInvalidTimeout,
		},
		"negative max_parallel": {
			yaml:    "type: parallel\nname: x\nmax_parallel: -1\n",
			wantErr: commands.ErrInvalidMaxParallel,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := commands.CreateYAML(
				context.Background(), NewCommander(), testRegistry, []byte(tc.yaml), lifecycleParent(t),
			)
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestCommander_LifecycleFields_HCL(t *testing.T) {
	failFast := false
	block := &hcl.CommandBlock{
		Type:        commandType,
		Name:        "limited",
		Timeout:     "10m",
		MaxParallel: 3,
		FailFast:    &failFast,
	}

	r, err := commands.CreateHCL(context.Background(), NewCommander(), &mockCommanderFactory{}, block, lifecycleParent(t))
	require.NoError(t, err)

	pb := r.(*runbatch.ParallelBatch) //nolint:forcetypeassert
	assert.Equal(t, 10*time.Minute, pb.Timeout)
	assert.Equal(t, 3, pb.MaxParallel)
	require.NotNil(t, pb.FailFast)
	assert.False(t, *pb.FailFast)
}

func TestCommander_LifecycleFields_HCLInvalid(t *testing.T) {
	_, err := commands.CreateHCL(context.Background(), NewCommander(), &mockCommanderFactory{},
		&hcl.CommandBlock{Type: commandType, Name: "x", Timeout: "nope"}, lifecycleParent(t))
	require.ErrorIs(t, err, commands.ErrInvalidTimeout)

	_, err = commands.CreateHCL(context.Background(), NewCommander(), &mockCommanderFactory{},
		&hcl.CommandBlock{Type: commandType, Name: "x", MaxParallel: -2}, lifecycleParent(t))
	require.ErrorIs(t, err, commands.ErrInvalidMaxParallel)
}
