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

// BuildFromHCL creates a runnable from the `*.porch.hcl` files in cfgDir.
// Each workflow block becomes a serial batch. When there is more than one workflow,
// the workflows are wrapped in a further serial batch and run in address order.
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
	var cfgOpts []hcl.ConfigOption
	if opts.IgnoreUnknownVariables {
		cfgOpts = append(cfgOpts, hcl.WithIgnoreUnknownVariables())
	}

	cfg, err := hcl.BuildPorchConfig(ctx, cfgDir, cfgDir, vars, cfgOpts...)
	if err != nil {
		return HCLBuildResult{}, errors.Join(ErrInvalidHcl, err)
	}

	rb, maskEnv, err := buildFromPorchConfig(ctx, factory, cfg)
	if err != nil {
		return HCLBuildResult{}, err
	}

	return HCLBuildResult{Runnable: rb, VariableNames: cfg.VariableNames(), MaskEnv: maskEnv}, nil
}

func buildFromPorchConfig(
	ctx context.Context,
	factory commands.CommanderFactory,
	cfg *hcl.PorchConfig,
) (runbatch.Runnable, []string, error) {
	plan, err := hcl.RunPorchPlan(cfg)
	if err != nil {
		return nil, nil, errors.Join(ErrInvalidHcl, err)
	}

	workflows := slices.Clone(plan.Workflows)
	slices.SortFunc(workflows, func(a, b *hcl.WorkflowBlock) int {
		return strings.Compare(a.Address(), b.Address())
	})

	if len(workflows) == 0 {
		return nil, nil, ErrNoCommands
	}

	var maskEnv []string
	for _, wf := range workflows {
		maskEnv = append(maskEnv, wf.Mask...)
	}

	slices.Sort(maskEnv)
	maskEnv = slices.Compact(maskEnv)

	if len(workflows) == 1 {
		rb, err := buildHclWorkflow(ctx, factory, workflows[0], nil)

		return rb, maskEnv, err
	}

	top := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand(aggregateWorkflowLabel, ".", runbatch.RunOnAlways, nil, nil),
	}

	for _, wf := range workflows {
		rb, err := buildHclWorkflow(ctx, factory, wf, top)
		if err != nil {
			return nil, nil, err
		}

		top.Commands = append(top.Commands, rb)
	}

	return top, maskEnv, nil
}

func buildHclWorkflow(
	ctx context.Context,
	factory commands.CommanderFactory,
	wf *hcl.WorkflowBlock,
	parent runbatch.Runnable,
) (runbatch.Runnable, error) {
	batch := newTopLevelBatch(wf.WorkflowName, hclCommandsUseDependsOn(wf.Commands))
	children := make([]runbatch.Runnable, 0, len(wf.Commands))

	if parent != nil {
		batch.SetParent(parent)
	}

	for i, cmd := range wf.Commands {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: cancelled while processing workflow %q command %d",
				ErrConfigurationTimeout, wf.WorkflowName, i)
		default:
		}

		if !cmd.IsEnabled() {
			continue
		}

		runnable, err := factory.CreateRunnableFromHCL(ctx, cmd, batch)
		if err != nil {
			return nil, fmt.Errorf("failed to create runnable for workflow %q command %d: %w", wf.WorkflowName, i, err)
		}

		runnable.SetParent(batch)
		children = append(children, runnable)
	}

	if len(children) == 0 {
		return nil, fmt.Errorf("%w: workflow %q", ErrNoCommands, wf.WorkflowName)
	}

	if err := setTopLevelCommands(batch, children); err != nil {
		return nil, fmt.Errorf("workflow %q: %w", wf.WorkflowName, err)
	}

	return batch, nil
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
