// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config

import (
	"context"
	"errors"
	"fmt"

	"github.com/goccy/go-yaml"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

var (
	// ErrInvalidYaml is returned when the YAML configuration is invalid.
	ErrInvalidYaml = errors.New("invalid YAML")
	// ErrNoCommands is returned when no commands are specified in the configuration.
	ErrNoCommands = errors.New("no commands specified")
	// ErrConfigurationTimeout is returned when configuration building times out.
	ErrConfigurationTimeout = errors.New("configuration building timed out")
	// ErrConfigBuild is returned when there is an error building the configuration.
	ErrConfigBuild = errors.New("error building configuration")
)

// Definition represents the root configuration structure.
type Definition struct {
	Name          string         `yaml:"name" json:"name" docdesc:"Name of the configuration"`                                                                           //nolint:lll
	Description   string         `yaml:"description" json:"description" docdesc:"Description of what this configuration does"`                                           //nolint:lll
	Commands      []any          `yaml:"commands" json:"commands" docdesc:"List of commands to execute"`                                                                 //nolint:lll
	CommandGroups []CommandGroup `yaml:"command_groups" json:"command_groups" docdesc:"List of command groups"`                                                          //nolint:lll
	Mask          []string       `yaml:"mask,omitempty" json:"mask,omitempty" docdesc:"Names of environment variables whose values are replaced with *** in all output"` //nolint:lll
}

// YAMLBuildResult is the result of BuildFromYAMLWithResult.
type YAMLBuildResult struct {
	Runnable runbatch.Runnable
	// MaskEnv names the environment variables whose values are masked in all output.
	MaskEnv []string
}

// CommandGroup represents a named collection of commands that can be referenced by container commands.
type CommandGroup struct {
	Name        string `yaml:"name" json:"name" docdesc:"Name of the command group"`
	Description string `yaml:"description" json:"description" docdesc:"Description of the command group"`
	Commands    []any  `yaml:"commands" json:"commands" docdesc:"List of commands in this group"`
}

// CompileYAML compiles a YAML configuration into a plan. The configuration is decoded strictly:
// a field porch does not know is an error.
func CompileYAML(ctx context.Context, factory commands.CommanderFactory, yamlData []byte) (*plan.Plan, error) {
	var def Definition
	if err := yaml.UnmarshalWithOptions(yamlData, &def, yaml.Strict()); err != nil {
		var ufe *yaml.UnknownFieldError
		if errors.As(err, &ufe) {
			return nil, fmt.Errorf("%w: %w: %v", ErrInvalidYaml, commands.ErrUnknownField, err)
		}

		return nil, fmt.Errorf("%w: %v", ErrInvalidYaml, err)
	}

	if len(def.Commands) == 0 {
		return nil, ErrNoCommands
	}

	// Add command groups to the factory
	for _, group := range def.CommandGroups {
		factory.AddCommandGroup(group.Name, group.Commands)
	}

	// Validate command groups for circular dependencies
	if err := validateCommandGroups(ctx, factory, def.CommandGroups); err != nil {
		return nil, err
	}

	// The top-level commands are in a batch with the definition's metadata: a graph when any of
	// them uses depends_on, otherwise a serial batch.
	root := newRootNode(def.Name, yamlCommandsUseDependsOn(def.Commands))

	if err := commands.CompileYAMLChildren(ctx, factory, root, def.Commands); err != nil {
		var ce *commands.ChildError
		if errors.As(err, &ce) {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("%w: cancelled while processing command %d", ErrConfigurationTimeout, ce.Index)
			}

			return nil, fmt.Errorf("failed to create runnable for command %d: %w", ce.Index, ce.Err)
		}

		return nil, err //nolint:wrapcheck // describes the command
	}

	p, err := plan.Finalize(def.Name, def.Mask, root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfigBuild, err)
	}

	return p, nil
}

// BuildFromYAML creates a runnable from YAML configuration: it compiles the plan and builds it.
func BuildFromYAML(ctx context.Context, factory commands.CommanderFactory, yamlData []byte) (runbatch.Runnable, error) {
	res, err := BuildFromYAMLWithResult(ctx, factory, yamlData)
	if err != nil {
		return nil, err
	}

	return res.Runnable, nil
}

// BuildFromYAMLWithResult is BuildFromYAML, also returning the run-wide settings of the configuration.
func BuildFromYAMLWithResult(
	ctx context.Context, factory commands.CommanderFactory, yamlData []byte,
) (YAMLBuildResult, error) {
	p, err := CompileYAML(ctx, factory, yamlData)
	if err != nil {
		return YAMLBuildResult{}, err
	}

	rb, err := commands.FromPlan(ctx, p, factory)
	if err != nil {
		return YAMLBuildResult{}, fmt.Errorf("%w: %w", ErrConfigBuild, err)
	}

	return YAMLBuildResult{Runnable: rb, MaskEnv: p.MaskEnv}, nil
}

// newRootNode returns the batch that holds the top-level commands of a configuration or workflow:
// a graph when graph is true, otherwise a serial batch.
func newRootNode(label string, graph bool) *plan.Node {
	typ := plan.TypeSerial
	if graph {
		typ = plan.TypeGraph
	}

	return &plan.Node{
		Type:   typ,
		Label:  label,
		Cwd:    ".",
		CwdRel: ".",
		RunsOn: runbatch.RunOnAlways.String(),
		Spec:   &plan.BatchSpec{},
	}
}

// Combine returns the plan that runs several plans one after another, as several -f flags do:
// one plan is returned as it is.
func Combine(plans ...*plan.Plan) (*plan.Plan, error) {
	p, err := plan.Combine(aggregateWorkflowLabel, plans...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfigBuild, err)
	}

	return p, nil
}

// yamlCommandsUseDependsOn reports whether any of the YAML commands sets depends_on.
func yamlCommandsUseDependsOn(cmds []any) bool {
	for _, cmd := range cmds {
		m, ok := cmd.(map[string]any)
		if !ok {
			continue
		}

		switch v := m["depends_on"].(type) {
		case nil:
		case []any:
			if len(v) > 0 {
				return true
			}
		default:
			return true
		}
	}

	return false
}

// validateCommandGroups validates all command groups for circular dependencies.
func validateCommandGroups(ctx context.Context, factory commands.CommanderFactory, groups []CommandGroup) error {
	// Validate each command group for circular dependencies
	for _, group := range groups {
		// Check for context cancellation early
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", ErrConfigurationTimeout, ctx.Err())
		default:
		}

		_, err := factory.ResolveCommandGroup(group.Name)
		if err != nil {
			return fmt.Errorf("invalid command group '%s': %w", group.Name, err)
		}
	}

	return nil
}
