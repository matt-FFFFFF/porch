// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package shellcommand

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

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

// NewCommander creates a new shellcommand Commander.
func NewCommander() *Commander {
	c := &Commander{}
	c.schemaGenerator = schema.NewBaseSchemaGenerator()

	return c
}

// CompileYAML compiles a shell command and implements the commands.Commander interface.
func (c *Commander) CompileYAML(
	ctx context.Context, _ commands.CommanderFactory, payload []byte, scope plan.Scope,
) (*plan.Node, error) {
	def := new(Definition)
	if err := commands.DecodeYAML(payload, def); err != nil {
		return nil, err //nolint:wrapcheck // DecodeYAML describes the error
	}

	node, err := def.ToNode(ctx, commandType, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return withSpec(node, def.CommandLine, def.SuccessExitCodes, def.SkipExitCodes, def.OutputFile)
}

// CompileHCL compiles a shell command block and implements the commands.Commander interface.
func (c *Commander) CompileHCL(
	ctx context.Context, _ commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	node, err := commands.HclCommandToNode(ctx, hclCommand, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	return withSpec(node, hclCommand.CommandLine, hclCommand.SuccessExitCodes, hclCommand.SkipExitCodes,
		hclCommand.OutputFile)
}

func withSpec(node *plan.Node, commandLine string, success, skip []int, outputFile string) (*plan.Node, error) {
	if commandLine == "" {
		return nil, ErrCommandNotFound
	}

	node.Spec = &plan.ShellSpec{
		CommandLine:      commandLine,
		SuccessExitCodes: slices.Clone(success),
		SkipExitCodes:    slices.Clone(skip),
		OutputFile:       outputFile,
	}

	return node, nil
}

// Build builds the OSCommand of a shell node and implements the commands.Commander interface.
// The shell is looked up now, on the machine that runs the plan.
func (c *Commander) Build(ctx context.Context, node plan.Node, _ []runbatch.Runnable) (runbatch.Runnable, error) {
	spec, ok := node.Spec.(*plan.ShellSpec)
	if !ok {
		return nil, fmt.Errorf("%w: node %s has no shell spec", commands.ErrFailedToCreateRunnable, node.ID)
	}

	base, err := commands.BaseFromNode(node)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	cmd, err := New(ctx, base, spec.CommandLine, slices.Clone(spec.SuccessExitCodes), slices.Clone(spec.SkipExitCodes))
	if err != nil {
		return nil, err
	}

	cmd.OutputFile = spec.OutputFile

	return cmd, nil
}

// GetSchemaFields returns the schema fields for the shellcommand type.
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
	return "Executes a shell command with configurable success and skip exit codes"
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-shell-command",
		},
		CommandLine:      "echo 'Hello, World!'",
		SuccessExitCodes: []int{0},
		SkipExitCodes:    []int{2},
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
