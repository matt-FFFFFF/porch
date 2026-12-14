// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package servicecommand

import "github.com/matt-FFFFFF/porch/internal/commands"

// Definition is the YAML definition for the service command.
type Definition struct {
	commands.BaseDefinition `yaml:",inline"`
	// CommandLine starts the service. It must run in the foreground.
	CommandLine string `yaml:"command_line" docdesc:"The command that starts the service, run through the shell. It must keep running in the foreground; don't background or daemonize it"` //nolint:lll
	// Ready is the optional readiness check.
	Ready *ReadyDefinition `yaml:"ready,omitempty" docdesc:"Optional readiness check. Porch runs it until it succeeds before the next command starts. Without it, the service is ready as soon as it has started"` //nolint:lll
	// OutputFile is the file to write the full output to.
	OutputFile string `yaml:"output_file,omitempty" docdesc:"File to write the full stdout and stderr to. A relative path is resolved against --log-dir when set, otherwise against the directory porch runs in. Overrides the --log-dir file name"` //nolint:lll
}

// ReadyDefinition is the readiness check of a service.
type ReadyDefinition struct {
	// CommandLine is the check, run through the shell.
	CommandLine string `yaml:"command_line" docdesc:"The check, run through the shell with the service's environment and working directory. The service is ready when it exits with one of success_exit_codes"` //nolint:lll
	// Interval is the time between checks.
	Interval string `yaml:"interval,omitempty" docdesc:"Time between checks, as a Go duration (default '1s')"` //nolint:lll
	// Timeout is how long the service has to become ready.
	Timeout string `yaml:"timeout,omitempty" docdesc:"How long the service has to become ready, as a Go duration (default '60s'). When it expires porch stops the service and the command times out"` //nolint:lll
	// SuccessExitCodes are the exit codes that mean ready.
	SuccessExitCodes []int `yaml:"success_exit_codes,omitempty" docdesc:"Exit codes of the check that mean the service is ready, defaults to 0"` //nolint:lll
}
