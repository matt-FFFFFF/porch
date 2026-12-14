// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/goccy/go-yaml"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// ErrUnknownCommandGroup is returned when a command refers to a command group that does not exist.
var ErrUnknownCommandGroup = errors.New("unknown command group")

// ResolveYAMLCommands returns the commands of a batch: its own, or those of the command group it names.
func ResolveYAMLCommands(f CommanderFactory, cmds []any, group string) ([]any, error) {
	if group == "" {
		return cmds, nil
	}

	resolved, err := f.ResolveCommandGroup(group)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve command group %q: %w", group, err)
	}

	return resolved, nil
}

// ChildError is returned by CompileYAMLChildren and CompileHCLChildren: the error of one child.
type ChildError struct {
	// Index is the index of the child in the batch.
	Index int
	Err   error
}

// Error implements the error interface.
func (e *ChildError) Error() string {
	return fmt.Sprintf("command %d: %v", e.Index, e.Err)
}

// Unwrap returns the child's error.
func (e *ChildError) Unwrap() error {
	return e.Err
}

// CompileYAMLChildren compiles the YAML commands cmds as the children of node. A failure is a *ChildError.
func CompileYAMLChildren(ctx context.Context, f CommanderFactory, node *plan.Node, cmds []any) error {
	scope := node.ChildScope()

	for i, cmd := range cmds {
		if err := ctx.Err(); err != nil {
			return &ChildError{Index: i, Err: fmt.Errorf("cancelled while compiling: %w", err)}
		}

		payload, err := yaml.Marshal(cmd)
		if err != nil {
			return &ChildError{Index: i, Err: fmt.Errorf("failed to marshal command %d: %w", i, err)}
		}

		child, err := f.CompileYAML(ctx, payload, scope)
		if err != nil {
			return &ChildError{Index: i, Err: err}
		}

		node.AddChild(child)
		scope = afterChild(node, child, scope)
	}

	return nil
}

// CompileHCLChildren compiles the enabled HCL command blocks as the children of node. A failure is a *ChildError.
func CompileHCLChildren(ctx context.Context, f CommanderFactory, node *plan.Node, cmds []*hcl.CommandBlock) error {
	scope := node.ChildScope()

	for i, cmd := range cmds {
		if !cmd.IsEnabled() {
			continue
		}

		if err := ctx.Err(); err != nil {
			return &ChildError{Index: i, Err: fmt.Errorf("cancelled while compiling: %w", err)}
		}

		child, err := f.CompileHCL(ctx, cmd, scope)
		if err != nil {
			return &ChildError{Index: i, Err: err}
		}

		node.AddChild(child)
		scope = afterChild(node, child, scope)
	}

	return nil
}

// afterChild returns the scope of the children after child: in a batch that runs its children in
// order, the working directory is only known at run time after a copycwdtotemp.
func afterChild(node, child *plan.Node, scope plan.Scope) plan.Scope {
	if child.Type == plan.TypeCopyCwdToTemp && plan.RunsChildrenInOrder(node.Type) {
		scope.CwdKnownAfterApply = true
	}

	return scope
}

// CheckGraph checks the ids and dependencies of the children of a graph node, see plan.CheckGraph.
func CheckGraph(node *plan.Node) error {
	kids := node.Kids()
	ids := make([]string, len(kids))
	deps := make([][]string, len(kids))
	labels := make([]string, len(kids))

	for i, k := range kids {
		ids[i], deps[i], labels[i] = k.LocalID, k.DependsOn, k.EffectiveLabel()
	}

	_, err := plan.CheckGraph(node.EffectiveLabel(), ids, deps, labels)

	return err //nolint:wrapcheck // names the graph
}

// buildFunc builds the runnable of one node, see CommanderFactory.Build.
type buildFunc func(ctx context.Context, node plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error)

// FromPlan builds the runnables of a plan, children first, with the factory's commanders.
func FromPlan(ctx context.Context, p *plan.Plan, f CommanderFactory) (runbatch.Runnable, error) {
	return buildNode(ctx, p, p.Root, f.Build)
}

func buildNode(ctx context.Context, p *plan.Plan, id string, f buildFunc) (runbatch.Runnable, error) {
	node, ok := p.Node(id)
	if !ok {
		return nil, fmt.Errorf("%w: unknown node %s", plan.ErrPlanInvalid, id)
	}

	children := make([]runbatch.Runnable, 0, len(node.Children))

	for _, c := range node.Children {
		r, err := buildNode(ctx, p, c, f)
		if err != nil {
			return nil, err
		}

		children = append(children, r)
	}

	r, err := f(ctx, node, children)
	if err != nil {
		return nil, fmt.Errorf("building node %s (%s): %w", node.ID, node.EffectiveLabel(), err)
	}

	return r, nil
}

// ScopeFor returns the scope of a command compiled into the given runnable, for building single
// commands outside a configuration (as tests do).
func ScopeFor(parent runbatch.Runnable) plan.Scope {
	s := plan.Scope{
		ParentType:  parentType(parent.GetType()),
		ParentLabel: parent.GetLabel(),
		Cwd:         parent.GetCwd(),
	}

	if e, ok := parent.(interface{ GetEnv() map[string]string }); ok {
		s.Env = e.GetEnv()
	}

	if l, ok := parent.(interface{ GetLabelPath() []string }); ok {
		s.LabelPath = slices.Clone(l.GetLabelPath())
	}

	return s
}

func parentType(runnableType string) string {
	switch runnableType {
	case runbatch.SerialBatchType:
		return plan.TypeSerial
	case runbatch.ParallelBatchType:
		return plan.TypeParallel
	case runbatch.GraphBatchType:
		return plan.TypeGraph
	case runbatch.ForEachCommandType:
		return plan.TypeForEachDirectory
	}

	return ""
}

// CreateYAML compiles a single YAML command with the commander c, as if it were inside parent,
// and builds its runnable. It is for using a commander outside a configuration, as tests do.
func CreateYAML(
	ctx context.Context, c Commander, f CommanderFactory, payload []byte, parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	if parent == nil {
		return nil, errors.Join(NewErrCommandCreate("command"), ErrNilParent)
	}

	scope := ScopeFor(parent)

	node, err := c.CompileYAML(ctx, f, payload, scope)
	if err != nil {
		return nil, err //nolint:wrapcheck // the commander's error describes the command
	}

	return buildSingle(ctx, c, f, node, scope)
}

// CreateHCL is CreateYAML for an HCL command block.
func CreateHCL(
	ctx context.Context, c Commander, f CommanderFactory, cmd *hcl.CommandBlock, parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	if parent == nil {
		return nil, errors.Join(NewErrCommandCreate("command"), ErrNilParent)
	}

	scope := ScopeFor(parent)

	node, err := c.CompileHCL(ctx, f, cmd, scope)
	if err != nil {
		return nil, err //nolint:wrapcheck // the commander's error describes the command
	}

	return buildSingle(ctx, c, f, node, scope)
}

// CreateRunnableYAML is CreateYAML with the commander for the command's type.
func CreateRunnableYAML(
	ctx context.Context, f CommanderFactory, payload []byte, parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	if parent == nil {
		return nil, ErrNilParent
	}

	scope := ScopeFor(parent)

	node, err := f.CompileYAML(ctx, payload, scope)
	if err != nil {
		return nil, err //nolint:wrapcheck // the commander's error describes the command
	}

	return buildSingle(ctx, nil, f, node, scope)
}

// CreateRunnableHCL is CreateHCL with the commander for the command's type.
func CreateRunnableHCL(
	ctx context.Context, f CommanderFactory, cmd *hcl.CommandBlock, parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	if parent == nil {
		return nil, ErrNilParent
	}

	scope := ScopeFor(parent)

	node, err := f.CompileHCL(ctx, cmd, scope)
	if err != nil {
		return nil, err //nolint:wrapcheck // the commander's error describes the command
	}

	return buildSingle(ctx, nil, f, node, scope)
}

// buildSingle finalizes the tree under node on its own and builds it. The label paths are put
// under the scope's.
func buildSingle(
	ctx context.Context, c Commander, f CommanderFactory, node *plan.Node, scope plan.Scope,
) (runbatch.Runnable, error) {
	p, err := plan.Finalize("", nil, node)
	if err != nil {
		return nil, err //nolint:wrapcheck // already describes the batch
	}

	if len(scope.LabelPath) > 0 {
		for i := range p.Nodes {
			p.Nodes[i].LabelPath = slices.Concat(scope.LabelPath, p.Nodes[i].LabelPath)
		}
	}

	// The commander builds the node it compiled; the factory, if any, builds the children.
	build := func(ctx context.Context, n plan.Node, children []runbatch.Runnable) (runbatch.Runnable, error) {
		switch {
		case c != nil && n.ID == p.Root:
			return c.Build(ctx, n, children)
		case f != nil:
			return f.Build(ctx, n, children)
		}

		return nil, fmt.Errorf("%w: no factory to build node %s of type %s", ErrFailedToCreateRunnable, n.ID, n.Type)
	}

	return buildNode(ctx, p, p.Root, build)
}
