// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package parallelcommand provides a command type for running commands in parallel.
package parallelcommand

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/goccy/go-yaml"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/matt-FFFFFF/porch/internal/schema"
)

var _ commands.Commander = (*Commander)(nil)
var _ schema.Provider = (*Commander)(nil)
var _ schema.Writer = (*Commander)(nil)

// Commander is a struct that implements the commands.Commander interface.
type Commander struct {
	schemaGenerator *schema.BaseSchemaGenerator
}

// NewCommander creates a new parallelcommand Commander.
func NewCommander() *Commander {
	c := &Commander{}
	c.schemaGenerator = schema.NewBaseSchemaGenerator()

	return c
}

// CreateFromYaml creates a new runnable command and implements the commands.Commander interface.
func (c *Commander) CreateFromYaml(
	ctx context.Context,
	factory commands.CommanderFactory,
	payload []byte,
	parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	def := new(Definition)
	if err := yaml.Unmarshal(payload, def); err != nil {
		return nil, errors.Join(commands.ErrYamlUnmarshal, err)
	}

	if err := def.Validate(); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	var runnables []runbatch.Runnable

	base, err := def.ToBaseCommand(ctx, parent)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	parallelBatch := &runbatch.ParallelBatch{
		BaseCommand: base,
		MaxParallel: def.MaxParallel,
		FailFast:    def.FailFast,
	}

	// Determine which commands to use
	var commandsToProcess []any

	if def.CommandGroup != "" {
		commands, err := factory.ResolveCommandGroup(def.CommandGroup)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve command group %q: %w", def.CommandGroup, err)
		}

		commandsToProcess = commands
	} else {
		commandsToProcess = def.Commands
	}

	for i, cmd := range commandsToProcess {
		// Check for context cancellation during command processing
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("parallel command creation cancelled while processing command %d: %w", i, ctx.Err())
		default:
		}

		cmdYAML, err := yaml.Marshal(cmd)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal command %d: %w", i, err)
		}

		runnable, err := factory.CreateRunnableFromYAML(ctx, cmdYAML, parallelBatch)
		if err != nil {
			return nil, errors.Join(
				commands.NewErrCommandCreate(commandType),
				commands.ErrFailedToCreateRunnable,
				err,
			)
		}

		runnables = append(runnables, runnable)
	}

	parallelBatch.Commands = runnables

	return parallelBatch, nil
}

// CreateFromHcl creates a new runnable command from an HCL command block
// and implements the commands.Commander interface.
func (c *Commander) CreateFromHcl(
	ctx context.Context,
	factory commands.CommanderFactory,
	hclCommand *hcl.CommandBlock,
	parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	base, err := commands.HclCommandToBaseCommand(ctx, hclCommand, parent)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	if err := commands.ValidateMaxParallel(hclCommand.MaxParallel); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	parallelBatch := &runbatch.ParallelBatch{
		BaseCommand: base,
		MaxParallel: hclCommand.MaxParallel,
		FailFast:    hclCommand.FailFast,
	}

	for _, cmd := range hclCommand.Commands {
		if !cmd.IsEnabled() {
			continue
		}

		// Check for context cancellation during command processing
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("parallel command creation cancelled while processing command: %w", ctx.Err())
		default:
		}

		runnable, err := factory.CreateRunnableFromHCL(ctx, cmd, parallelBatch)
		if err != nil {
			return nil, errors.Join(
				commands.NewErrCommandCreate(commandType),
				commands.ErrFailedToCreateRunnable,
				err,
			)
		}

		parallelBatch.Commands = append(parallelBatch.Commands, runnable)
	}

	return parallelBatch, nil
}

// GetSchemaFields returns the schema fields for the parallelcommand type.
func (c *Commander) GetSchemaFields() []schema.Field {
	def := &Definition{}
	generator := schema.NewGenerator()

	schemaObj, err := generator.Generate(commandType, def)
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
	return "Executes a list of commands in parallel (simultaneously)"
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-parallel-command",
		},
		Commands: []any{
			map[string]any{
				"type":         "shell",
				"name":         "first-command",
				"command_line": "echo 'First command (parallel)'",
			},
			map[string]any{
				"type":         "shell",
				"name":         "second-command",
				"command_line": "echo 'Second command (parallel)'",
			},
		},
	}
}

// WriteYAMLExample writes the YAML schema documentation to the provided writer.
func (c *Commander) WriteYAMLExample(w io.Writer) error {
	return c.schemaGenerator.WriteYAMLExample(w, c.GetExampleDefinition()) //nolint:wrapcheck
}

// WriteHCLExample writes an HCL command block example to the provided writer.
func (c *Commander) WriteHCLExample(w io.Writer) error {
	return c.schemaGenerator.WriteHCLExample(w, c.GetExampleDefinition()) //nolint:wrapcheck
}

// WriteMarkdownDoc writes the Markdown schema documentation to the provided writer.
func (c *Commander) WriteMarkdownDoc(w io.Writer) error {
	return c.schemaGenerator.WriteMarkdownExample( //nolint:wrapcheck
		w,
		c.GetCommandType(),
		c.GetExampleDefinition(),
		c.GetCommandDescription(),
	)
}

// WriteJSONSchema writes the JSON schema to the provided writer.
func (c *Commander) WriteJSONSchema(w io.Writer, f commands.CommanderFactory) error {
	return c.schemaGenerator.WriteJSONSchema(w, f) //nolint:wrapcheck
}
