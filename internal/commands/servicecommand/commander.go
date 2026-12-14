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

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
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

// CompileYAML compiles a service command and implements the commands.Commander interface.
func (c *Commander) CompileYAML(
	ctx context.Context, _ commands.CommanderFactory, payload []byte, scope plan.Scope,
) (*plan.Node, error) {
	def := new(Definition)
	if err := commands.DecodeYAML(payload, def); err != nil {
		return nil, err //nolint:wrapcheck // DecodeYAML describes the error
	}

	if def.Timeout != "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrTimeoutNotAllowed)
	}

	node, err := def.ToNode(ctx, commandType, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	spec := &plan.ServiceSpec{CommandLine: def.CommandLine, OutputFile: def.OutputFile}
	if def.Ready != nil {
		spec.Ready = &plan.ReadySpec{
			CommandLine:      def.Ready.CommandLine,
			Interval:         def.Ready.Interval,
			Timeout:          def.Ready.Timeout,
			SuccessExitCodes: slices.Clone(def.Ready.SuccessExitCodes),
		}
	}

	return withSpec(node, spec)
}

// CompileHCL compiles a service command block and implements the commands.Commander interface.
func (c *Commander) CompileHCL(
	ctx context.Context, _ commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	if hclCommand.Timeout != "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrTimeoutNotAllowed)
	}

	node, err := commands.HclCommandToNode(ctx, hclCommand, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	spec := &plan.ServiceSpec{CommandLine: hclCommand.CommandLine, OutputFile: hclCommand.OutputFile}
	if hclCommand.Ready != nil {
		spec.Ready = &plan.ReadySpec{
			CommandLine:      hclCommand.Ready.CommandLine,
			Interval:         hclCommand.Ready.Interval,
			Timeout:          hclCommand.Ready.Timeout,
			SuccessExitCodes: slices.Clone(hclCommand.Ready.SuccessExitCodes),
		}
	}

	return withSpec(node, spec)
}

// withSpec validates the service spec and sets it on the node.
func withSpec(node *plan.Node, spec *plan.ServiceSpec) (*plan.Node, error) {
	if spec.CommandLine == "" {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), ErrEmptyCommandLine)
	}

	if spec.Ready != nil {
		if spec.Ready.CommandLine == "" {
			return nil, errors.Join(commands.NewErrCommandCreate(commandType), fmt.Errorf("ready: %w", ErrEmptyCommandLine))
		}

		if _, err := parseDuration("ready.interval", spec.Ready.Interval); err != nil {
			return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
		}

		if _, err := parseDuration("ready.timeout", spec.Ready.Timeout); err != nil {
			return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
		}
	}

	node.Spec = spec

	return node, nil
}

// Build builds the ServiceCommand of a service node, running the service and its check through
// the shell, and implements the commands.Commander interface.
func (c *Commander) Build(ctx context.Context, node plan.Node, _ []runbatch.Runnable) (runbatch.Runnable, error) {
	spec, ok := node.Spec.(*plan.ServiceSpec)
	if !ok {
		return nil, fmt.Errorf("%w: node %s has no service spec", commands.ErrFailedToCreateRunnable, node.ID)
	}

	base, err := commands.BaseFromNode(node)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	path, args := shellcommand.ShellArgs(ctx, spec.CommandLine)

	svc := &runbatch.ServiceCommand{
		BaseCommand: base,
		Path:        path,
		Args:        args,
		OutputFile:  spec.OutputFile,
	}

	if spec.Ready == nil {
		return svc, nil
	}

	interval, err := parseDuration("ready.interval", spec.Ready.Interval)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	timeout, err := parseDuration("ready.timeout", spec.Ready.Timeout)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	probePath, probeArgs := shellcommand.ShellArgs(ctx, spec.Ready.CommandLine)

	svc.Ready = &runbatch.ReadinessCheck{
		Path:             probePath,
		Args:             probeArgs,
		Interval:         interval,
		Timeout:          timeout,
		SuccessExitCodes: slices.Clone(spec.Ready.SuccessExitCodes),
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
