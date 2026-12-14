// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package foreachdirectory

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockCommanderFactory for testing foreachdirectory command creation.
type mockCommanderFactory struct{}

func (m *mockCommanderFactory) Get(commandType string) (commands.Commander, bool) {
	switch commandType {
	case "shell":
		return &mockShellCommander{}, true
	case "foreachdirectory":
		return NewCommander(), true
	default:
		return nil, false
	}
}

func (m *mockCommanderFactory) CompileHCL(
	ctx context.Context, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	// Simple mock implementation that compiles to a mock node
	return &plan.Node{Type: "mock", Label: hclCommand.Name}, nil
}

func (m *mockCommanderFactory) CompileYAML(
	ctx context.Context, payload []byte, scope plan.Scope,
) (*plan.Node, error) {
	return nil, errors.New("not implemented in mock")
}

func (m *mockCommanderFactory) Build(
	ctx context.Context, node plan.Node, children []runbatch.Runnable,
) (runbatch.Runnable, error) {
	if node.Type == "mock" {
		return &mockRunnable{label: node.Label}, nil
	}

	c, ok := m.Get(node.Type)
	if !ok {
		return nil, errors.New("unknown type in mock")
	}

	return c.Build(ctx, node, children)
}

func (m *mockCommanderFactory) Register(cmdtype string, commander commands.Commander) error {
	return nil
}

func (m *mockCommanderFactory) Iter() iter.Seq2[string, commands.Commander] {
	return func(yield func(string, commands.Commander) bool) {
		// Empty iterator for testing
	}
}

func (m *mockCommanderFactory) ResolveCommandGroup(groupName string) ([]any, error) {
	return nil, errors.New("not implemented in mock")
}

func (m *mockCommanderFactory) AddCommandGroup(name string, commands []any) {
	// No-op for testing
}

type mockShellCommander struct{}

func (m *mockShellCommander) CompileYAML(
	ctx context.Context, factory commands.CommanderFactory, payload []byte, scope plan.Scope,
) (*plan.Node, error) {
	return &plan.Node{Type: "mock", Label: "mock-shell"}, nil
}

func (m *mockShellCommander) CompileHCL(
	ctx context.Context, factory commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	return &plan.Node{Type: "mock", Label: hclCommand.Name}, nil
}

func (m *mockShellCommander) Build(
	ctx context.Context, node plan.Node, children []runbatch.Runnable,
) (runbatch.Runnable, error) {
	return &mockRunnable{label: node.Label}, nil
}

type mockRunnable struct {
	label string
}

func (m *mockRunnable) Run(ctx context.Context) runbatch.Results {
	return runbatch.Results{}
}
func (m *mockRunnable) GetLabel() string                               { return m.label }
func (m *mockRunnable) GetCwd() string                                 { return "/" }
func (m *mockRunnable) PrependCwd(cwd string) error                    { return nil }
func (m *mockRunnable) SetCwdAbsolute(cwd string) error                { return nil }
func (m *mockRunnable) GetCwdRel() string                              { return "" }
func (m *mockRunnable) SetProgressReporter(reporter progress.Reporter) {}
func (m *mockRunnable) GetProgressReporter() progress.Reporter         { return nil }
func (m *mockRunnable) GetType() string                                { return "mockRunnable" }

func (m *mockRunnable) ShouldRun(state runbatch.CommandStatus) runbatch.ShouldRunAction {
	return runbatch.ShouldRunActionRun
}

func TestCommander_CreateFromHcl(t *testing.T) {
	ctx := context.Background()
	ctx = ctxlog.New(ctx, ctxlog.DefaultLogger)

	commander := NewCommander()
	factory := &mockCommanderFactory{}

	testCases := []struct {
		name           string
		hclCommand     *hcl.CommandBlock
		expectError    bool
		errorType      error
		validateResult func(t *testing.T, runnable runbatch.Runnable)
	}{
		{
			name: "valid HCL with default values",
			hclCommand: &hcl.CommandBlock{
				Type: "foreachdirectory",
				Name: "test-foreach",
				Mode: "serial",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'test'",
					},
				},
			},
			expectError: false,
			validateResult: func(t *testing.T, runnable runbatch.Runnable) {
				forEachCmd, ok := runnable.(*runbatch.ForEachCommand)
				require.True(t, ok, "expected ForEachCommand")
				assert.Contains(t, forEachCmd.GetLabel(), "test-foreach")
			},
		},
		{
			name: "valid HCL with custom depth",
			hclCommand: &hcl.CommandBlock{
				Type:  "foreachdirectory",
				Name:  "test-foreach-depth",
				Mode:  "serial",
				Depth: 2,
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'depth test'",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with include hidden",
			hclCommand: &hcl.CommandBlock{
				Type:          "foreachdirectory",
				Name:          "test-foreach-hidden",
				Mode:          "serial",
				IncludeHidden: true,
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "ls -la",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with custom mode",
			hclCommand: &hcl.CommandBlock{
				Type: "foreachdirectory",
				Name: "test-foreach-mode",
				Mode: "parallel",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'parallel mode'",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with working directory strategy",
			hclCommand: &hcl.CommandBlock{
				Type:                     "foreachdirectory",
				Name:                     "test-foreach-strategy",
				Mode:                     "serial",
				WorkingDirectoryStrategy: "item_relative",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "pwd",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with skip on not exist",
			hclCommand: &hcl.CommandBlock{
				Type:           "foreachdirectory",
				Name:           "test-foreach-skip",
				Mode:           "serial",
				SkipOnNotExist: true,
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'skip test'",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with multiple commands",
			hclCommand: &hcl.CommandBlock{
				Type: "foreachdirectory",
				Name: "test-foreach-multi",
				Mode: "serial",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd-1",
						CommandLine: "echo 'test1'",
					},
					{
						Type:        "shell",
						Name:        "shell-cmd-2",
						CommandLine: "echo 'test2'",
					},
				},
			},
			expectError: false,
			validateResult: func(t *testing.T, runnable runbatch.Runnable) {
				forEachCmd, ok := runnable.(*runbatch.ForEachCommand)
				require.True(t, ok, "expected ForEachCommand")
				assert.Len(t, forEachCmd.Commands, 2)
			},
		},
		{
			name: "valid HCL with working directory",
			hclCommand: &hcl.CommandBlock{
				Type:             "foreachdirectory",
				Name:             "test-foreach-wd",
				Mode:             "serial",
				WorkingDirectory: "/tmp",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "pwd",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with environment variables",
			hclCommand: &hcl.CommandBlock{
				Type: "foreachdirectory",
				Name: "test-foreach-env",
				Mode: "serial",
				Env: map[string]string{
					"TEST_VAR": "test_value",
				},
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "env | grep TEST",
					},
				},
			},
			expectError: false,
		},
		{
			name: "valid HCL with runs on condition",
			hclCommand: &hcl.CommandBlock{
				Type:            "foreachdirectory",
				Name:            "test-foreach-condition",
				Mode:            "serial",
				RunsOnCondition: "success",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'conditional'",
					},
				},
			},
			expectError: false,
		},
		{
			name: "empty commands list",
			hclCommand: &hcl.CommandBlock{
				Type:     "foreachdirectory",
				Name:     "test-foreach-empty",
				Mode:     "serial",
				Commands: []*hcl.CommandBlock{},
			},
			expectError: false,
			validateResult: func(t *testing.T, runnable runbatch.Runnable) {
				forEachCmd, ok := runnable.(*runbatch.ForEachCommand)
				require.True(t, ok, "expected ForEachCommand")
				assert.Empty(t, forEachCmd.Commands)
			},
		},
		{
			name: "invalid runs on condition",
			hclCommand: &hcl.CommandBlock{
				Type:            "foreachdirectory",
				Name:            "test-foreach-invalid",
				Mode:            "serial",
				RunsOnCondition: "invalid-condition",
				Commands: []*hcl.CommandBlock{
					{
						Type:        "shell",
						Name:        "shell-cmd",
						CommandLine: "echo 'test'",
					},
				},
			},
			expectError: true,
			errorType:   commands.ErrHclConfig,
		},
	}

	parent := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent-batch", "/", runbatch.RunOnAlways, nil, nil),
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			runnable, err := commands.CreateHCL(ctx, commander, factory, tc.hclCommand, parent)

			if tc.expectError {
				require.Error(t, err)

				if tc.errorType != nil {
					require.ErrorIs(t, err, tc.errorType)
				}

				assert.Nil(t, runnable)
			} else {
				require.NoError(t, err)
				assert.NotNil(t, runnable)

				if tc.validateResult != nil {
					tc.validateResult(t, runnable)
				}
			}
		})
	}
}

func TestCommander_CreateFromHcl_ContextCancellation(t *testing.T) {
	commander := NewCommander()
	factory := &mockCommanderFactory{}

	// Create a cancelled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Immediately cancel the context

	hclCommand := &hcl.CommandBlock{
		Type: "foreachdirectory",
		Name: "test-cancelled",
		Mode: "serial",
		Commands: []*hcl.CommandBlock{
			{
				Type:        "shell",
				Name:        "shell-cmd",
				CommandLine: "echo 'test'",
			},
		},
	}

	parent := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("parent-batch", "/", runbatch.RunOnAlways, nil, nil),
	}

	runnable, err := commands.CreateHCL(ctx, commander, factory, hclCommand, parent)
	// Should handle context cancellation gracefully
	if err != nil {
		assert.Contains(t, err.Error(), "cancelled")
	}
	// The result depends on timing - it might succeed or fail
	_ = runnable
}

func TestCommander_CreateFromHcl_SkipsDisabled(t *testing.T) {
	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	disabled := false
	enabled := true

	runnable, err := commands.CreateHCL(ctx, NewCommander(), &mockCommanderFactory{}, &hcl.CommandBlock{
		Type: "foreachdirectory",
		Name: "parent",
		Mode: "serial",
		Commands: []*hcl.CommandBlock{
			{Type: "shell", Name: "on", CommandLine: "true"},
			{Type: "shell", Name: "off", CommandLine: "false", Enabled: &disabled},
			{Type: "shell", Name: "explicit", CommandLine: "true", Enabled: &enabled},
		},
	}, &runbatch.SerialBatch{BaseCommand: &runbatch.BaseCommand{}})
	require.NoError(t, err)

	batch, ok := runnable.(*runbatch.ForEachCommand)
	require.True(t, ok)
	require.Len(t, batch.Commands, 2)
	assert.Equal(t, "on", batch.Commands[0].GetLabel())
	assert.Equal(t, "explicit", batch.Commands[1].GetLabel())
}
