// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package commands

// BaseDefinition contains fields common to all command types.
type BaseDefinition struct {
	// Type is the type of command, e.g., "shell", "serial", "parallel", etc.
	Type string `yaml:"type" docdesc:"The type of command (e.g., 'shell', 'serial', 'parallel', 'foreachdirectory')"` //nolint:lll
	// Name is the descriptive name of the command.
	Name string `yaml:"name" docdesc:"Descriptive name for the command"` //nolint:lll
	// WorkingDirectory is the directory in which the command should be run.
	WorkingDirectory string `yaml:"working_directory,omitempty" docdesc:"Directory in which the command should be executed"` //nolint:lll
	// RunsOnCondition can be success, error, always, or exit-codes.
	RunsOnCondition string `yaml:"runs_on_condition,omitempty" docdesc:"Condition that determines when this command runs: 'success', 'error', 'always', or 'exit-codes'"` //nolint:lll
	// RunsOnExitCodes is used when RunsOn is set to exit-codes.
	RunsOnExitCodes []int `yaml:"runs_on_exit_codes,omitempty" docdesc:"Specific exit codes that trigger execution (used with runs_on_condition: exit-codes)"` //nolint:lll
	// Env is a map of environment variables to be set for the command.
	Env map[string]string `yaml:"env,omitempty" docdesc:"Environment variables to set for the command"` //nolint:lll
	// ID optionally identifies the command, so other commands in the same graph can depend on it.
	ID string `yaml:"id,omitempty" docdesc:"Optional identifier for the command. Commands in the same graph (a 'graph' command, or the top level when any top-level command uses depends_on) refer to it in depends_on"` //nolint:lll
	// DependsOn lists the ids of sibling commands that must finish before this one starts.
	DependsOn []string `yaml:"depends_on,omitempty" docdesc:"Ids of sibling commands that must finish before this command starts. Only allowed for commands directly inside a 'graph' command, or at the top level. runs_on_condition is checked against the combined result of the dependencies"` //nolint:lll
	// If is an expression; the command is skipped when it evaluates to false.
	If string `yaml:"if,omitempty" docdesc:"Expression that must be true for the command to run, otherwise it is skipped. It can read env.NAME, commands.ID.outputs.NAME, exists('path') and the run status functions success(), failure(), cancelled() and always(). Calling a status function replaces runs_on_condition"` //nolint:lll
	// Timeout is the maximum time the command or batch may run, as a Go duration (e.g. 45m).
	Timeout string `yaml:"timeout,omitempty" docdesc:"Maximum time the command or batch may run, as a Go duration (e.g. '30s', '45m'). When it expires porch sends SIGTERM, then SIGKILL after the grace period"` //nolint:lll
}
