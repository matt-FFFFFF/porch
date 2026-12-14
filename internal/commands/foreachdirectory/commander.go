// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package foreachdirectory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/foreachproviders"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/matt-FFFFFF/porch/internal/schema"
)

var (
	_ commands.Commander = (*Commander)(nil)
	_ schema.Writer      = (*Commander)(nil)
	_ schema.Provider    = (*Commander)(nil)
)

// Commander implements the commands.Commander interface for the foreachdirectory command.
type Commander struct {
	schemaGenerator *schema.BaseSchemaGenerator
}

// NewCommander creates a new foreachdirectory Commander.
func NewCommander() *Commander {
	c := &Commander{}
	c.schemaGenerator = schema.NewBaseSchemaGenerator()

	return c
}

// CompileYAML compiles a foreachdirectory command with its children and implements the commands.Commander interface.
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

	spec, err := newSpec(def.Mode, def.WorkingDirectoryStrategy, def.Depth, def.IncludeHidden, def.SkipOnNotExist,
		def.MaxParallel, def.FailFast)
	if err != nil {
		return nil, fmt.Errorf("failed to create foreach command: %w", err)
	}

	node.Spec = spec

	cmds, err := commands.ResolveYAMLCommands(factory, def.Commands, def.CommandGroup)
	if err != nil {
		return nil, err //nolint:wrapcheck // names the group
	}

	if err := commands.CompileYAMLChildren(ctx, factory, node, cmds); err != nil {
		var ce *commands.ChildError
		if errors.As(err, &ce) {
			return nil, fmt.Errorf("failed to create runnable for command %d: %w", ce.Index, ce.Err)
		}

		return nil, err //nolint:wrapcheck // describes the child
	}

	return node, nil
}

// CompileHCL compiles a foreachdirectory command block with its children.
// It implements the commands.Commander interface.
func (c *Commander) CompileHCL(
	ctx context.Context, factory commands.CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope,
) (*plan.Node, error) {
	node, err := commands.HclCommandToNode(ctx, hclCommand, scope)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	if err := commands.ValidateMaxParallel(hclCommand.MaxParallel); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	spec, err := newSpec(hclCommand.Mode, hclCommand.WorkingDirectoryStrategy, hclCommand.Depth,
		hclCommand.IncludeHidden, hclCommand.SkipOnNotExist, hclCommand.MaxParallel, hclCommand.FailFast)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	node.Spec = spec

	if err := commands.CompileHCLChildren(ctx, factory, node, hclCommand.Commands); err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), commands.ErrFailedToCreateRunnable, err)
	}

	return node, nil
}

// newSpec validates the foreach settings and returns its spec.
func newSpec(
	mode, cwdStrategy string, depth int, includeHidden, skipOnNotExist bool, maxParallel int, failFast *bool,
) (*plan.ForEachSpec, error) {
	if _, err := runbatch.ParseForEachMode(mode); err != nil {
		return nil, fmt.Errorf("failed to parse foreach mode: %q %w", mode, err)
	}

	if cwdStrategy == "" {
		cwdStrategy = "none"
	}

	if _, err := runbatch.ParseCwdStrategy(cwdStrategy); err != nil {
		return nil, fmt.Errorf("failed to parse working directory strategy: %q %w", cwdStrategy, err)
	}

	return &plan.ForEachSpec{
		Mode:           mode,
		Depth:          depth,
		IncludeHidden:  includeHidden,
		CwdStrategy:    cwdStrategy,
		SkipOnNotExist: skipOnNotExist,
		MaxParallel:    maxParallel,
		FailFast:       failFast,
	}, nil
}

// Build builds the ForEachCommand of a foreachdirectory node and implements the commands.Commander interface.
// children are the commands run for each item.
func (c *Commander) Build(
	ctx context.Context, node plan.Node, children []runbatch.Runnable,
) (runbatch.Runnable, error) {
	spec, ok := node.Spec.(*plan.ForEachSpec)
	if !ok {
		return nil, fmt.Errorf("%w: node %s has no foreachdirectory spec", commands.ErrFailedToCreateRunnable, node.ID)
	}

	base, err := commands.BaseFromNode(node)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	f, err := New(ctx, base, spec.Depth, spec.IncludeHidden, spec.Mode, spec.CwdStrategy, spec.SkipOnNotExist)
	if err != nil {
		return nil, errors.Join(commands.NewErrCommandCreate(commandType), err)
	}

	f.MaxParallel = spec.MaxParallel
	f.FailFast = spec.FailFast
	f.Commands = children

	return f, nil
}

// New creates a new ForEachCommand for iterating over directories.
func New(
	_ context.Context,
	base *runbatch.BaseCommand,
	depth int,
	includeHidden bool,
	mode, workingDirectoryStrategy string,
	skipOnNotExist bool,
) (*runbatch.ForEachCommand, error) {
	if base == nil {
		return nil, commands.ErrNilParent
	}

	forEachMode, err := runbatch.ParseForEachMode(mode)
	if err != nil {
		return nil, fmt.Errorf("failed to parse foreach mode: %q %w", mode, err)
	}

	itemsSkipOnErrors := []error{}
	if skipOnNotExist {
		itemsSkipOnErrors = append(itemsSkipOnErrors, os.ErrNotExist)
	}

	if workingDirectoryStrategy == "" {
		workingDirectoryStrategy = "none"
	}

	strat, err := runbatch.ParseCwdStrategy(workingDirectoryStrategy)
	if err != nil {
		return nil, fmt.Errorf("failed to parse working directory strategy: %q %w", workingDirectoryStrategy, err)
	}

	return &runbatch.ForEachCommand{
		BaseCommand:       base,
		ItemsProvider:     foreachproviders.ListDirectoriesDepth(depth, foreachproviders.IncludeHidden(includeHidden)),
		Mode:              forEachMode,
		CwdStrategy:       strat,
		ItemsSkipOnErrors: itemsSkipOnErrors,
		Commands:          []runbatch.Runnable{},
	}, nil
}

// GetSchemaFields returns the schema fields for the foreachdirectory type.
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
	return `Executes commands in each directory found by traversing the filesystem.
Directories are found based on the specified depth and whether hidden directories are included.
Commands are executed in parallel or serially based on the specified mode,
and the working directory for each command can be set relative to the item being processed.

Set "working_directory_strategy: \"item_relative\"" to run commands in the directory of each item.

Additionally, an environment variable named "ITEM" is set to the current item being processed.`
}

// GetExampleDefinition returns an example definition for YAML generation.
func (c *Commander) GetExampleDefinition() interface{} {
	return &Definition{
		BaseDefinition: commands.BaseDefinition{
			Type: commandType,
			Name: "example-foreach-directory",
		},
		Mode:                     "parallel",
		Depth:                    2, //nolint:mnd
		IncludeHidden:            false,
		WorkingDirectoryStrategy: "item_relative",
		SkipOnNotExist:           false,
		Commands: []any{
			map[string]any{
				"type":         "shell",
				"name":         "directory-command",
				"command_line": "pwd && ls -la",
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
