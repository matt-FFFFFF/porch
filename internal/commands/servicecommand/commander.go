// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package servicecommand

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/matt-FFFFFF/porch/internal/schema"
)

var _ commands.Commander = (*Commander)(nil)
var _ schema.Writer = (*Commander)(nil)
var _ schema.Provider = (*Commander)(nil)

var (
	// ErrEmptyCommandLine is returned when a service or its readiness check has no command line.
	ErrEmptyCommandLine = errors.New("command_line must not be empty")
	// ErrTimeoutNotAllowed is returned when a service sets timeout.
	ErrTimeoutNotAllowed = errors.New(
		"timeout is not allowed on a service, which runs until its batch ends; use ready.timeout to limit startup")
	// ErrInvalidDuration is returned when ready.interval or ready.timeout is not a positive Go duration.
	ErrInvalidDuration = errors.New("must be a positive Go duration such as '250ms' or '60s'")
)

// Commander is a struct that implements the commands.Commander interface.
type Commander struct {
	schemaGenerator *schema.BaseSchemaGenerator
}

// NewCommander creates a new servicecommand Commander.
func NewCommander() *Commander {
	return &Commander{schemaGenerator: schema.NewBaseSchemaGenerator()}
}

// CreateFromYaml creates a new runnable command and implements the commands.Commander interface.
func (c *Commander) CreateFromYaml(
	ctx context.Context,
	_ commands.CommanderFactory,
	payload []byte,
	parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	def := new(Definition)
	if err := yaml.Unmarshal(payload, def); err != nil {
		return nil, errors.Join(commands.ErrYamlUnmarshal, err)
	}

	if def.Timeout != "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrTimeoutNotAllowed)
	}

	base, err := def.ToBaseCommand(ctx, parent)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	var ready *readySpec
	if def.Ready != nil {
		ready = &readySpec{
			commandLine:      def.Ready.CommandLine,
			interval:         def.Ready.Interval,
			timeout:          def.Ready.Timeout,
			successExitCodes: def.Ready.SuccessExitCodes,
		}
	}

	return newService(ctx, base, def.CommandLine, def.OutputFile, ready)
}

// CreateFromHcl creates a new runnable command from an HCL command block
// and implements the commands.Commander interface.
func (c *Commander) CreateFromHcl(
	ctx context.Context,
	_ commands.CommanderFactory,
	hclCommand *hcl.CommandBlock,
	parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	if hclCommand.Timeout != "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrTimeoutNotAllowed)
	}

	base, err := commands.HclCommandToBaseCommand(ctx, hclCommand, parent)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	var ready *readySpec
	if hclCommand.Ready != nil {
		ready = &readySpec{
			commandLine:      hclCommand.Ready.CommandLine,
			interval:         hclCommand.Ready.Interval,
			timeout:          hclCommand.Ready.Timeout,
			successExitCodes: hclCommand.Ready.SuccessExitCodes,
		}
	}

	return newService(ctx, base, hclCommand.CommandLine, hclCommand.OutputFile, ready)
}

// readySpec is a readiness check as written in YAML or HCL.
type readySpec struct {
	commandLine      string
	interval         string
	timeout          string
	successExitCodes []int
}

// newService builds the ServiceCommand, running the service and its check through the shell.
func newService(
	ctx context.Context, base *runbatch.BaseCommand, commandLine, outputFile string, ready *readySpec,
) (*runbatch.ServiceCommand, error) {
	if commandLine == "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrEmptyCommandLine)
	}

	path, args := shellcommand.ShellArgs(ctx, commandLine)

	svc := &runbatch.ServiceCommand{
		BaseCommand: base,
		Path:        path,
		Args:        args,
		OutputFile:  outputFile,
	}

	if ready == nil {
		return svc, nil
	}

	if ready.commandLine == "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), fmt.Errorf("ready: %w", ErrEmptyCommandLine))
	}

	interval, err := parseDuration("ready.interval", ready.interval)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	timeout, err := parseDuration("ready.timeout", ready.timeout)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	probePath, probeArgs := shellcommand.ShellArgs(ctx, ready.commandLine)

	svc.Ready = &runbatch.ReadinessCheck{
		Path:             probePath,
		Args:             probeArgs,
		Interval:         interval,
		Timeout:          timeout,
		SuccessExitCodes: slices.Clone(ready.successExitCodes),
	}

	return svc, nil
}

// parseDuration parses an optional duration field. An empty string gives zero (the default).
func parseDuration(field, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s %q: %w", field, s, ErrInvalidDuration)
	}

	return d, nil
}

// GetSchemaFields returns the schema fields for the service type.
func (c *Commander) GetSchemaFields() []schema.Field {
	schemaObj, err := schema.NewGenerator().Generate(commandType, &Definition{})
	if err != nil {
		return []schema.Field{}
	}

	return schemaObj.Fields
}

// GetCommandType returns the command type string.
func (c *Commander) GetCommandType() string {
	return commandType
}

// GetCommandDescription returns a description of what this command does.
func (c *Commander) GetCommandDescription() string {
	return "Starts a long-running service, waits until its readiness check passes, " +
		"and stops it when the enclosing batch ends"
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-service",
		},
		CommandLine: "python3 -m http.server 8080",
		Ready: &ReadyDefinition{
			CommandLine: "curl -fsS http://localhost:8080/",
			Interval:    "250ms",
			Timeout:     "30s",
		},
	}
}

// WriteYAMLExample writes the YAML schema documentation to the provided writer.
func (c *Commander) WriteYAMLExample(w io.Writer) error {
	return c.generator().WriteYAMLExample(w, c.GetExampleDefinition()) //nolint:wrapcheck
}

// WriteHCLExample writes an HCL command block example to the provided writer.
func (c *Commander) WriteHCLExample(w io.Writer) error {
	return c.generator().WriteHCLExample(w, c.GetExampleDefinition()) //nolint:wrapcheck
}

// WriteMarkdownDoc writes the Markdown schema documentation to the provided writer.
func (c *Commander) WriteMarkdownDoc(w io.Writer) error {
	return c.generator().WriteMarkdownExample( //nolint:wrapcheck
		w,
		c.GetCommandType(),
		c.GetExampleDefinition(),
		c.GetCommandDescription(),
	)
}

// WriteJSONSchema writes the JSON schema to the provided writer.
func (c *Commander) WriteJSONSchema(w io.Writer, f commands.CommanderFactory) error {
	return c.generator().WriteJSONSchema(w, f) //nolint:wrapcheck
}

// generator returns the schema generator, creating it for a Commander made without NewCommander.
func (c *Commander) generator() *schema.BaseSchemaGenerator {
	if c.schemaGenerator == nil {
		c.schemaGenerator = schema.NewBaseSchemaGenerator()
	}

	return c.schemaGenerator
}
