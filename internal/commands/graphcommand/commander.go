// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package graphcommand provides a command type for running commands as a dependency graph.
package graphcommand

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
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

// NewCommander creates a new graphcommand Commander.
func NewCommander() *Commander {
	c := &Commander{}
	c.schemaGenerator = schema.NewBaseSchemaGenerator()

	return c
}

// CompileYAML compiles a graph command with its children and implements the commands.Commander interface.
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

	node.Spec = &plan.BatchSpec{MaxParallel: def.MaxParallel, FailFast: def.FailFast}

	cmds, err := commands.ResolveYAMLCommands(factory, def.Commands, def.CommandGroup)
	if err != nil {
		return nil, err //nolint:wrapcheck // names the group
	}

	if err := commands.CompileYAMLChildren(ctx, factory, node, cmds); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	if err := commands.CheckGraph(node); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return node, nil
}

// CompileHCL compiles a graph command block with its children and implements the commands.Commander interface.
func (c *Commander) CompileHCL(
	ctx context.Context, factory commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	node, err := commands.HclCommandToNode(ctx, hclCommand, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	if err := commands.ValidateMaxParallel(hclCommand.MaxParallel); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	node.Spec = &plan.BatchSpec{MaxParallel: hclCommand.MaxParallel, FailFast: hclCommand.FailFast}

	if err := commands.CompileHCLChildren(ctx, factory, node, hclCommand.Commands); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	if err := commands.CheckGraph(node); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return node, nil
}

// Build builds the batch of a graph node and implements the commands.Commander interface.
func (c *Commander) Build(_ context.Context, node plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error) {
	spec, ok := node.Spec.(*plan.BatchSpec)
	if !ok {
		return nil, fmt.Errorf("%w: node %s has no batch spec", commands.ErrFailedToCreateRunnable, node.ID)
	}

	base, err := commands.BaseFromNode(node)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	g := &runbatch.GraphBatch{
		BaseCommand: base,
		Commands:    children,
		MaxParallel: spec.MaxParallel,
		FailFast:    spec.FailFast,
	}

	if err := g.Validate(); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return g, nil
}

// GetSchemaFields returns the schema fields for the graphcommand type.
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
	return "Executes a list of commands as a dependency graph: " +
		"each command starts as soon as the commands named in its depends_on have finished"
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-graph-command",
		},
		Commands: []any{
			map[string]any{
				"type":         "shell",
				"name":         "Build",
				"id":           "build",
				"command_line": "echo 'Building'",
			},
			map[string]any{
				"type":         "shell",
				"name":         "Lint",
				"id":           "lint",
				"command_line": "echo 'Linting'",
			},
			map[string]any{
				"type":         "shell",
				"name":         "Unit tests",
				"depends_on":   []string{"build"},
				"command_line": "echo 'Testing'",
			},
			map[string]any{
				"type":         "shell",
				"name":         "Package",
				"depends_on":   []string{"build", "lint"},
				"command_line": "echo 'Packaging'",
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
