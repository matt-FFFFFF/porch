// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package serialcommand provides a command type for running commands in serial.
package serialcommand

import (
	"context"
	"errors"
	"io"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/matt-FFFFFF/porch/internal/schema"
)

var _ commands.Commander = (*Commander)(nil)
var _ schema.Writer = (*Commander)(nil)
var _ schema.Provider = (*Commander)(nil)

// Commander is a struct that implements the commands.Commander interface.
type Commander struct {
	schemaGenerator *schema.BaseSchemaGenerator
}

// NewCommander creates a new serialcommand Commander.
func NewCommander() *Commander {
	c := &Commander{}
	c.schemaGenerator = schema.NewBaseSchemaGenerator()

	return c
}

// CompileYAML compiles a serial command with its children and implements the commands.Commander interface.
func (c *Commander) CompileYAML(
	ctx context.Context, factory commands.CommanderFactory, payload []byte, scope plan.Scope,
) (*plan.Node, error) {
	def := new(Definition)
	if err := commands.DecodeYAML(payload, def); err != nil {
		return nil, err //nolint:wrapcheck // DecodeYAML describes the error
	}

	if err := def.Validate(); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	node, err := def.ToNode(ctx, commandType, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	node.Spec = &plan.BatchSpec{}

	cmds, err := commands.ResolveYAMLCommands(factory, def.Commands, def.CommandGroup)
	if err != nil {
		return nil, err //nolint:wrapcheck // names the group
	}

	if err := commands.CompileYAMLChildren(ctx, factory, node, cmds); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	return node, nil
}

// CompileHCL compiles a serial command block with its children and implements the commands.Commander interface.
func (c *Commander) CompileHCL(
	ctx context.Context, factory commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	node, err := commands.HclCommandToNode(ctx, hclCommand, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	node.Spec = &plan.BatchSpec{}

	if err := commands.CompileHCLChildren(ctx, factory, node, hclCommand.Commands); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	return node, nil
}

// Build builds the batch of a serial node and implements the commands.Commander interface.
func (c *Commander) Build(_ context.Context, node plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error) {
	base, err := commands.BaseFromNode(node)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return &runbatch.SerialBatch{BaseCommand: base, Commands: children}, nil
}

// GetSchemaFields returns the schema fields for the serialcommand type.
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
	return "Executes a list of commands sequentially (one after another)"
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-serial-command",
		},
		Commands: []any{
			map[string]any{
				"type":         "shell",
				"name":         "first-command",
				"command_line": "echo 'First command'",
			},
			map[string]any{
				"type":         "shell",
				"name":         "second-command",
				"command_line": "echo 'Second command'",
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
