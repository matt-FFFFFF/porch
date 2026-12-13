// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"context"
	"testing"

	"github.com/prashantv/gostub"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_workflowDecode(t *testing.T) {
	content := `
locals {
  build_env = {
    GO_ENV     = var.environment
    BUILD_TIME = timestamp()
    VERSION    = "1.0.0"
  }

  test_commands = [
    "go test ./...",
    "go test -race ./...",
    "go test -bench=. ./..."
  ]
}

variable "environment" {
	default = "development"
}

workflow "enhanced_build" {
  name        = "Enhanced Build Pipeline"
  description = "Build pipeline with variables and locals"

  # Shell command
  command {
    type = "shell"
    name = "Environment Setup"
    env  = local.build_env
    command_line = <<-EOT
      echo "Building for environment: ${var.environment}"
      echo "Build started at: ${local.build_env.BUILD_TIME}"
    EOT
  }
}
	`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl", "/example/testfile"}, []string{content, "world"})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	assert.Len(t, plan.Workflows, 1)
	assert.Len(t, plan.Workflows[0].Commands, 1)
	assert.Contains(t, plan.Workflows[0].Commands[0].CommandLine, `echo "Building for environment: development"`)
}

func Test_workflowWithDynamicCommand(t *testing.T) {
	content := `
# variables.porch.hcl
variable "environment" {
  description = "Target environment"
  type        = string
  default     = "development"
}

variable "parallel_jobs" {
  description = "Number of parallel jobs"
  type        = number
  default     = 4
}

# workflow.porch.hcl
locals {
  build_env = {
    GO_ENV     = var.environment
    BUILD_TIME = timestamp()
    VERSION    = "1.0.0"
  }

  test_commands = [
    "go test ./...",
    "go test -race ./...",
    "go test -bench=. ./..."
  ]
}

workflow "enhanced_build" {
  name        = "Enhanced Build Pipeline"
  description = "Build pipeline with variables and locals"

  # Dynamic test generation
  dynamic "command" {
    for_each = local.test_commands
    content {
      type         = "shell"
      name         = "Test: ${command.value}"
      command_line = command.value
      env = {
        GOMAXPROCS = var.parallel_jobs
      }
    }
  }
}
	`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl", "/example/testfile"}, []string{content, "world"})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	assert.Len(t, plan.Workflows, 1)
	assert.Len(t, plan.Workflows[0].Commands, 3)

	expectedCommands := []string{
		"go test ./...",
		"go test -race ./...",
		"go test -bench=. ./...",
	}
	for i, expectedCmd := range expectedCommands {
		assert.Equal(t, expectedCmd, plan.Workflows[0].Commands[i].CommandLine)
	}
}

func Test_workflowWithDeepDynamicCommand(t *testing.T) {
	content := `
workflow "enhanced_build" {
  name        = "Enhanced Build Pipeline"
  description = "Build pipeline with variables and locals"

  # Dynamic test generation
  dynamic "command" {
    for_each = [0]
    content {
      type         = "shell"
      name         = command.value
	  dynamic "command" {
  		  for_each = [1]
  		  content {
            type         = "shell"
  		    name         = command.value
			  dynamic "command" {
  			    for_each = [2]
  			    content {
                  type         = "shell"
  			      name         = command.value
 					dynamic "command" {
 					  for_each = [3]
 					  content {
                        type         = "shell"
 					    name         = command.value
                    }
 				  }
  			    }
  			  }
  		  }
  	  }
    }
  }
}
	`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl", "/example/testfile"}, []string{content, "world"})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	assert.Len(t, plan.Workflows, 1)
	workflow := plan.Workflows[0]
	expected := map[string]struct{}{
		"0": {},
		"1": {},
		"2": {},
		"3": {},
	}
	commands := workflow.Commands

	for len(commands) != 0 {
		assert.Len(t, commands, 1)
		name := commands[0].Name
		delete(expected, name)

		commands = commands[0].Commands
	}

	assert.Empty(t, expected)
}

func Test_workflowForEachDirectoryAttributes(t *testing.T) {
	content := `
workflow "fe" {
  name = "fe"
  command {
    type              = "foreachdirectory"
    mode              = "serial"
    include_hidden    = true
    skip_on_not_exist = true
    command {
      type         = "shell"
      command_line = "true"
      enabled      = false
    }
  }
}
`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl"}, []string{content})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	require.Len(t, plan.Workflows, 1)
	require.Len(t, plan.Workflows[0].Commands, 1)

	cmd := plan.Workflows[0].Commands[0]
	assert.True(t, cmd.IncludeHidden)
	assert.True(t, cmd.SkipOnNotExist)
	assert.True(t, cmd.IsEnabled())
	require.Len(t, cmd.Commands, 1)
	assert.False(t, cmd.Commands[0].IsEnabled())
}

func Test_workflowForEachNestedCommands(t *testing.T) {
	content := `
workflow "w" {
  for_each = toset(["a", "b"])
  name     = each.value

  command {
    type         = "shell"
    command_line = "echo ${each.value}"
  }
}
`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl"}, []string{content})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	require.Len(t, plan.Workflows, 2)

	got := map[string]string{}

	for _, wf := range plan.Workflows {
		require.Len(t, wf.Commands, 1)
		got[wf.WorkflowName] = wf.Commands[0].CommandLine
	}

	assert.Equal(t, map[string]string{"a": "echo a", "b": "echo b"}, got)
}

func dummyFsWithFiles(fs afero.Fs, fileNames []string, contents []string) {
	for i := range fileNames {
		_ = afero.WriteFile(fs, fileNames[i], []byte(contents[i]), 0644)
	}
}

func Test_workflowCommandIDAndDependsOn(t *testing.T) {
	content := `
locals {
  jobs = ["one", "two"]
}

workflow "graph" {
  name = "Graph"

  command {
    type         = "shell"
    name         = "Setup"
    id           = "setup"
    command_line = "true"
  }

  command {
    type       = "graph"
    name       = "Jobs"
    depends_on = ["setup"]

    dynamic "command" {
      for_each = local.jobs
      content {
        type         = "shell"
        name         = command.value
        id           = command.value
        depends_on   = command.value == "two" ? ["one"] : []
        command_line = "true"
      }
    }
  }
}
`
	fs := afero.NewMemMapFs()
	dummyFsWithFiles(fs, []string{"test.porch.hcl"}, []string{content})
	gostub.Stub(&FsFactory, func() afero.Fs {
		return fs
	})

	config, err := BuildPorchConfig(context.Background(), "/", "", nil)
	require.NoError(t, err)

	plan, err := RunPorchPlan(config)
	require.NoError(t, err)
	require.Len(t, plan.Workflows, 1)

	cmds := plan.Workflows[0].Commands
	require.Len(t, cmds, 2)
	assert.Equal(t, "setup", cmds[0].ID)
	assert.Empty(t, cmds[0].DependsOn)
	assert.Equal(t, []string{"setup"}, cmds[1].DependsOn)

	require.Len(t, cmds[1].Commands, 2)
	assert.Equal(t, "one", cmds[1].Commands[0].ID)
	assert.Empty(t, cmds[1].Commands[0].DependsOn)
	assert.Equal(t, "two", cmds[1].Commands[1].ID)
	assert.Equal(t, []string{"one"}, cmds[1].Commands[1].DependsOn)
}
