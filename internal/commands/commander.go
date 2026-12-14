// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package commands provides a standard interface for creating a command registry.
package commands

import (
	"context"
	"iter"

	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// FactoryContextKey is the context key for the command factory.
type FactoryContextKey struct{}

// Commander compiles a command type into plan nodes, and builds the runnables of those nodes.
// Compiling has no side effects and looks up nothing on the machine, so a plan can be made on one
// machine and run on another; Build does the lookups (such as the shell or pwsh executable).
type Commander interface {
	// CompileYAML compiles the YAML command in payload into a plan node, with its children.
	// scope is what the command inherits from its batch.
	CompileYAML(ctx context.Context, f CommanderFactory, payload []byte, scope plan.Scope) (*plan.Node, error)

	// CompileHCL compiles the HCL command block into a plan node, with its children.
	CompileHCL(ctx context.Context, f CommanderFactory, hclCommand *hcl.CommandBlock, scope plan.Scope) (*plan.Node, error)

	// Build builds the runnable for a node of a finalized plan. children are the runnables of the
	// node's children, already built.
	Build(ctx context.Context, node plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error)
}

// CommanderFactory is an interface for creating a Commander.
type CommanderFactory interface {
	// Get retrieves a Commander by its command type.
	// It must have been registered in the command registry.
	Get(commandType string) (Commander, bool)
	// CompileYAML compiles a YAML command, using the commander for its type.
	CompileYAML(ctx context.Context, payload []byte, scope plan.Scope) (*plan.Node, error)
	// CompileHCL compiles an HCL command block, using the commander for its type.
	CompileHCL(ctx context.Context, hclCommand *hcl.CommandBlock, scope plan.Scope) (*plan.Node, error)
	// Build builds the runnable of a plan node, using the commander for its type.
	Build(ctx context.Context, node plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error)
	// Register registers a Commander for a specific command type.
	Register(cmdtype string, commander Commander) error
	// Iter returns an iterator over all registered command types.
	Iter() iter.Seq2[string, Commander]
	// ResolveCommandGroup resolves a command group by name to a list of command definitions.
	ResolveCommandGroup(groupName string) ([]any, error)
	// AddCommandGroup adds a command group to the factory.
	AddCommandGroup(name string, commands []any)
}
