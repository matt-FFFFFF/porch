// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package graphcommand

import (
	"errors"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/commands"
)

var (
	// ErrBothCommandsAndGroup is returned when both commands and command_group are specified.
	ErrBothCommandsAndGroup = errors.New("cannot specify both 'commands' and 'command_group'")
	// ErrEmptyCommandGroup is returned when command_group is specified but is empty or whitespace.
	ErrEmptyCommandGroup = errors.New("command_group cannot be empty or whitespace")
)

// Definition represents the YAML configuration for the graph command.
type Definition struct {
	commands.BaseDefinition `yaml:",inline"`
	Commands                []any  `yaml:"commands,omitempty" docdesc:"List of commands to execute. Each starts as soon as the commands named in its depends_on have finished"` //nolint:lll
	CommandGroup            string `yaml:"command_group,omitempty" docdesc:"Reference to a named command group"`
	MaxParallel             int    `yaml:"max_parallel,omitempty" docdesc:"Maximum number of commands to run at once (0 for no limit). Commands waiting for their dependencies do not count"` //nolint:lll
	FailFast                *bool  `yaml:"fail_fast,omitempty" docdesc:"When a command fails, cancel the commands still running or waiting (defaults to the --fail-fast flag)"`               //nolint:lll
}

// Validate ensures that commands and command_group are not both specified,
// and that command_group is not empty or whitespace if specified.
func (d *Definition) Validate() error {
	hasCommands := len(d.Commands) > 0
	hasCommandGroup := d.CommandGroup != ""

	if hasCommands && hasCommandGroup {
		return ErrBothCommandsAndGroup
	}

	if hasCommandGroup && strings.TrimSpace(d.CommandGroup) == "" {
		return ErrEmptyCommandGroup
	}

	return commands.ValidateMaxParallel(d.MaxParallel) //nolint:wrapcheck
}
