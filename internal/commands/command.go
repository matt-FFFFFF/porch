// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/expression"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

var (
	// ErrYamlUnmarshal is returned when a YAML command definition cannot be unmarshaled.
	ErrYamlUnmarshal = errors.New(
		"failed to decode YAML command definition, please check the syntax and structure of your YAML file",
	)
	// ErrHclConfig is returned when a HCL command definition cannot be decoded.
	ErrHclConfig = errors.New(
		"failed to decode HCL command definition, please check the syntax and structure of your HCL file",
	)
	// ErrNilParent is returned when a command is created without a parent runnable context.
	ErrNilParent = errors.New(
		"command cannot be created without a parent runnable, please provide a valid parent runnable",
	)
	// ErrPath is returned when there is an error resolving the working directory path.
	ErrPath = errors.New(
		"error resolving path",
	)
	// ErrInvalidTimeout is returned when a timeout is not a valid positive Go duration.
	ErrInvalidTimeout = errors.New("invalid timeout, must be a positive Go duration such as '30s' or '45m'")
	// ErrDependsOnOutsideGraph is returned when depends_on is set on a command whose parent is not a graph.
	ErrDependsOnOutsideGraph = errors.New(
		"depends_on is only allowed on commands directly inside a 'graph' command, or at the top level",
	)
	// ErrInvalidExpression is returned when an if expression or an env placeholder is invalid.
	ErrInvalidExpression = errors.New("invalid expression")
	// ErrInvalidMaxParallel is returned when max_parallel is negative.
	ErrInvalidMaxParallel = errors.New("max_parallel must be zero (no limit) or a positive number")
	// ErrFailedToCreateRunnable is returned when a runnable command cannot be created.
	ErrFailedToCreateRunnable = errors.New(
		"failed to create runnable command, please check the command definition and ensure all required fields are set",
	)
)

// ErrCommandCreate is returned when a command cannot be created.
// It includes the command name for easier debugging.
type ErrCommandCreate struct {
	cmdName string
	details string
}

// Error implements the error interface for ErrCommandCreate.
func (e *ErrCommandCreate) Error() string {
	return fmt.Sprintf("failed to create command %q", e.cmdName)
}

// NewErrCommandCreate creates a new ErrCommandCreate error.
func NewErrCommandCreate(cmdName string) error {
	return &ErrCommandCreate{cmdName: cmdName}
}

// NewErrCommandCreateWithDetails creates a new ErrCommandCreate error with additional details.
func NewErrCommandCreateWithDetails(cmdName string, details string) error {
	return &ErrCommandCreate{cmdName: cmdName, details: details}
}

// ToBaseCommand converts the BaseDefinition to a runbatch.BaseCommand.
// It resolves the working directory against the parent's cwd if available in context.
func (d *BaseDefinition) ToBaseCommand(
	_ context.Context, parent runbatch.Runnable,
) (*runbatch.BaseCommand, error) {
	if d.RunsOnCondition == "" {
		d.RunsOnCondition = runbatch.RunOnSuccess.String()
	}

	if parent == nil {
		return nil, ErrNilParent
	}

	ro, err := runbatch.NewRunCondition(d.RunsOnCondition)
	if err != nil {
		return nil, errors.Join(ErrYamlUnmarshal, err)
	}

	if err := checkDependsOnParent(d.Name, d.DependsOn, parent); err != nil {
		return nil, err
	}

	base := runbatch.NewBaseCommand(
		d.Name,
		d.WorkingDirectory,
		ro,
		slices.Clone(d.RunsOnExitCodes),
		maps.Clone(d.Env))
	base.SetParent(parent)
	base.ID = d.ID
	base.DependsOn = slices.Clone(d.DependsOn)

	timeout, err := ParseTimeout(d.Timeout)
	if err != nil {
		return nil, errors.Join(ErrYamlUnmarshal, err)
	}

	base.Timeout = timeout

	if err := setConditions(base, d.Name, d.If, d.Env); err != nil {
		return nil, errors.Join(ErrYamlUnmarshal, err)
	}

	return base, nil
}

// setConditions compiles the if expression onto base and checks the placeholders in env values,
// so a mistake is reported when the configuration is loaded.
func setConditions(base *runbatch.BaseCommand, name, ifExpr string, env map[string]string) error {
	if err := base.SetIf(ifExpr); err != nil {
		return fmt.Errorf("%w: command %q: if: %w", ErrInvalidExpression, name, err)
	}

	for _, k := range slices.Sorted(maps.Keys(env)) {
		if err := expression.CheckPlaceholders(env[k]); err != nil {
			return fmt.Errorf("%w: command %q: env %s: %w", ErrInvalidExpression, name, k, err)
		}
	}

	return nil
}

// checkDependsOnParent returns ErrDependsOnOutsideGraph if dependsOn is set and the parent is not a graph batch.
func checkDependsOnParent(name string, dependsOn []string, parent runbatch.Runnable) error {
	if len(dependsOn) == 0 {
		return nil
	}

	if _, ok := parent.(*runbatch.GraphBatch); ok {
		return nil
	}

	return fmt.Errorf("%w: command %q is inside %q", ErrDependsOnOutsideGraph, name, parent.GetLabel())
}

// ParseTimeout parses a timeout field. An empty string means no timeout.
func ParseTimeout(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidTimeout, s)
	}

	return d, nil
}

// ValidateMaxParallel checks the max_parallel field.
func ValidateMaxParallel(n int) error {
	if n < 0 {
		return fmt.Errorf("%w: %d", ErrInvalidMaxParallel, n)
	}

	return nil
}

// HclCommandToBaseCommand converts an HCL command block to a runbatch.BaseCommand.
func HclCommandToBaseCommand(
	_ context.Context,
	hclCommand *hcl.CommandBlock,
	parent runbatch.Runnable,
) (*runbatch.BaseCommand, error) {
	if parent == nil {
		return nil, ErrNilParent
	}

	if hclCommand.RunsOnCondition == "" {
		hclCommand.RunsOnCondition = runbatch.RunOnSuccess.String()
	}

	runsOn, err := runbatch.NewRunCondition(hclCommand.RunsOnCondition)
	if err != nil {
		return nil, errors.Join(ErrHclConfig, err)
	}

	if err := checkDependsOnParent(hclCommand.Name, hclCommand.DependsOn, parent); err != nil {
		return nil, err
	}

	base := runbatch.NewBaseCommand(
		hclCommand.Name,
		hclCommand.WorkingDirectory,
		runsOn,
		slices.Clone(hclCommand.RunsOnExitCodes),
		maps.Clone(hclCommand.Env),
	)

	base.SetParent(parent)
	base.ID = hclCommand.ID
	base.DependsOn = slices.Clone(hclCommand.DependsOn)

	timeout, err := ParseTimeout(hclCommand.Timeout)
	if err != nil {
		return nil, errors.Join(ErrHclConfig, err)
	}

	base.Timeout = timeout

	if err := setConditions(base, hclCommand.Name, hclCommand.If, hclCommand.Env); err != nil {
		return nil, errors.Join(ErrHclConfig, err)
	}

	return base, nil
}
