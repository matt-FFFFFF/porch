// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Azure/golden"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// ErrInvalidHcl is returned when the HCL configuration cannot be loaded or evaluated.
var ErrInvalidHcl = errors.New("invalid HCL configuration")

const aggregateWorkflowLabel = "Aggregate"

// HCLBuildOptions customises BuildFromHCLWithOptions.
type HCLBuildOptions struct {
	// IgnoreUnknownVariables ignores variable assignments for variables the configuration does not declare.
	IgnoreUnknownVariables bool
}

// HCLBuildResult is the result of BuildFromHCLWithOptions.
type HCLBuildResult struct {
	Runnable runbatch.Runnable
	// VariableNames are the names of the variables declared by the configuration.
	VariableNames []string
	// MaskEnv names the environment variables whose values are masked in all output,
	// from the mask attributes of all workflows.
	MaskEnv []string
}

// HCLInfo is what CompileHCL reports about an HCL configuration besides its plan.
type HCLInfo struct {
	// VariableNames are the names of the variables declared by the configuration.
	VariableNames []string
}

// CompileHCL evaluates the `*.porch.hcl` files in cfgDir and compiles them into a plan.
// Each workflow block becomes a serial batch (or a graph, when one of its commands uses depends_on).
// When there is more than one workflow, the workflows are wrapped in a further serial batch and run
// in address order.
func CompileHCL(
	ctx context.Context,
	factory commands.CommanderFactory,
	cfgDir string,
	vars []golden.CliFlagAssignedVariables,
	opts HCLBuildOptions,
) (*plan.Plan, HCLInfo, error) {
	var cfgOpts []hcl.ConfigOption
	if opts.IgnoreUnknownVariables {
		cfgOpts = append(cfgOpts, hcl.WithIgnoreUnknownVariables())
	}

	cfg, err := hcl.BuildPorchConfig(ctx, cfgDir, cfgDir, vars, cfgOpts...)
	if err != nil {
		return nil, HCLInfo{}, errors.Join(ErrInvalidHcl, err)
	}

	p, err := compilePorchConfig(ctx, factory, cfg)
	if err != nil {
		return nil, HCLInfo{}, err
	}

	return p, HCLInfo{VariableNames: cfg.VariableNames()}, nil
}

// BuildFromHCL creates a runnable from the `*.porch.hcl` files in cfgDir: it compiles the plan
// (see CompileHCL) and builds it.
func BuildFromHCL(
	ctx context.Context,
	factory commands.CommanderFactory,
	cfgDir string,
	vars []golden.CliFlagAssignedVariables,
) (runbatch.Runnable, error) {
	res, err := BuildFromHCLWithOptions(ctx, factory, cfgDir, vars, HCLBuildOptions{})
	if err != nil {
		return nil, err
	}

	return res.Runnable, nil
}

// BuildFromHCLWithOptions is BuildFromHCL with options. It also returns the names of the
// variables the configuration declares.
func BuildFromHCLWithOptions(
	ctx context.Context,
	factory commands.CommanderFactory,
	cfgDir string,
	vars []golden.CliFlagAssignedVariables,
	opts HCLBuildOptions,
) (HCLBuildResult, error) {
	p, info, err := CompileHCL(ctx, factory, cfgDir, vars, opts)
	if err != nil {
		return HCLBuildResult{}, err
	}

	rb, err := commands.FromPlan(ctx, p, factory)
	if err != nil {
		return HCLBuildResult{}, fmt.Errorf("%w: %w", ErrConfigBuild, err)
	}

	return HCLBuildResult{Runnable: rb, VariableNames: info.VariableNames, MaskEnv: p.MaskEnv}, nil
}

func compilePorchConfig(
	ctx context.Context,
	factory commands.CommanderFactory,
	cfg *hcl.PorchConfig,
) (*plan.Plan, error) {
	evaluated, err := hcl.Evaluate(cfg)
	if err != nil {
		return nil, errors.Join(ErrInvalidHcl, err)
	}

	workflows := slices.Clone(evaluated.Workflows)
	slices.SortFunc(workflows, func(a, b *hcl.WorkflowBlock) int {
		return strings.Compare(a.Address(), b.Address())
	})

	if len(workflows) == 0 {
		return nil, ErrNoCommands
	}

	var maskEnv []string
	for _, wf := range workflows {
		maskEnv = append(maskEnv, wf.Mask...)
	}

	var (
		root *plan.Node
		name string
	)

	if len(workflows) == 1 {
		root, err = compileHclWorkflow(ctx, factory, workflows[0], plan.RootScope())
		if err != nil {
			return nil, err
		}

		name = workflows[0].WorkflowName
	} else {
		root = newRootNode(aggregateWorkflowLabel, false)
		name = aggregateWorkflowLabel

		for _, wf := range workflows {
			n, err := compileHclWorkflow(ctx, factory, wf, root.ChildScope())
			if err != nil {
				return nil, err
			}

			root.AddChild(n)
		}
	}

	p, err := plan.Finalize(name, maskEnv, root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfigBuild, err)
	}

	return p, nil
}

func compileHclWorkflow(
	ctx context.Context,
	factory commands.CommanderFactory,
	wf *hcl.WorkflowBlock,
	_ plan.Scope,
) (*plan.Node, error) {
	node := newRootNode(wf.WorkflowName, hclCommandsUseDependsOn(wf.Commands))

	if err := commands.CompileHCLChildren(ctx, factory, node, wf.Commands); err != nil {
		var ce *commands.ChildError
		if errors.As(err, &ce) {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("%w: cancelled while processing workflow %q command %d",
					ErrConfigurationTimeout, wf.WorkflowName, ce.Index)
			}

			return nil, fmt.Errorf("failed to create runnable for workflow %q command %d: %w",
				wf.WorkflowName, ce.Index, ce.Err)
		}

		return nil, err //nolint:wrapcheck // describes the command
	}

	if len(node.Kids()) == 0 {
		return nil, fmt.Errorf("%w: workflow %q", ErrNoCommands, wf.WorkflowName)
	}

	return node, nil
}

// hclCommandsUseDependsOn reports whether any enabled command sets depends_on.
func hclCommandsUseDependsOn(cmds []*hcl.CommandBlock) bool {
	for _, cmd := range cmds {
		if cmd.IsEnabled() && len(cmd.DependsOn) > 0 {
			return true
		}
	}

	return false
}
