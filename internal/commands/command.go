// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/matt-FFFFFF/porch/internal/expression"
	"github.com/matt-FFFFFF/porch/internal/plan"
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
	if e.details != "" {
		return fmt.Sprintf("failed to create command %q: %s", e.cmdName, e.details)
	}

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

// ErrUnknownField is returned when a YAML command sets a field its type does not have.
var ErrUnknownField = errors.New("unknown field")

// DecodeYAML decodes a YAML command strictly: a field the definition does not have is an error
// (ErrUnknownField), rather than being ignored.
func DecodeYAML(payload []byte, def any) error {
	if err := yaml.UnmarshalWithOptions(payload, def, yaml.Strict()); err != nil {
		var ufe *yaml.UnknownFieldError
		if errors.As(err, &ufe) {
			return errors.Join(ErrYamlUnmarshal, ErrUnknownField, err)
		}

		return errors.Join(ErrYamlUnmarshal, err)
	}

	return nil
}

// nodeFields are the fields every command type has, as YAML or HCL gives them.
type nodeFields struct {
	typ, name, workingDirectory, runsOn, timeout, id, ifExpr string
	runsOnExitCodes                                          []int
	env                                                      map[string]string
	dependsOn                                                []string
}

// ToNode compiles the fields every command has into a plan node of the given type: it validates
// them, resolves the working directory against the batch's and merges the environment with it.
func (d *BaseDefinition) ToNode(_ context.Context, typ string, scope plan.Scope) (*plan.Node, error) {
	if d.RunsOnCondition == "" {
		d.RunsOnCondition = runbatch.RunOnSuccess.String()
	}

	n, err := newNode(nodeFields{
		typ: typ, name: d.Name, workingDirectory: d.WorkingDirectory, runsOn: d.RunsOnCondition,
		timeout: d.Timeout, id: d.ID, ifExpr: d.If, runsOnExitCodes: d.RunsOnExitCodes, env: d.Env,
		dependsOn: d.DependsOn,
	}, scope)
	if err != nil && !errors.Is(err, ErrDependsOnOutsideGraph) {
		return nil, errors.Join(ErrYamlUnmarshal, err)
	}

	return n, err
}

// HclCommandToNode compiles the fields every command has from an HCL command block, see BaseDefinition.ToNode.
func HclCommandToNode(_ context.Context, hclCommand *hcl.CommandBlock, scope plan.Scope) (*plan.Node, error) {
	if hclCommand.RunsOnCondition == "" {
		hclCommand.RunsOnCondition = runbatch.RunOnSuccess.String()
	}

	n, err := newNode(nodeFields{
		typ: hclCommand.Type, name: hclCommand.Name, workingDirectory: hclCommand.WorkingDirectory,
		runsOn: hclCommand.RunsOnCondition, timeout: hclCommand.Timeout, id: hclCommand.ID, ifExpr: hclCommand.If,
		runsOnExitCodes: hclCommand.RunsOnExitCodes, env: hclCommand.Env, dependsOn: hclCommand.DependsOn,
	}, scope)
	if err != nil && !errors.Is(err, ErrDependsOnOutsideGraph) {
		return nil, errors.Join(ErrHclConfig, err)
	}

	return n, err
}

func newNode(f nodeFields, scope plan.Scope) (*plan.Node, error) {
	if f.runsOn == "" {
		f.runsOn = runbatch.RunOnSuccess.String()
	}

	if _, err := runbatch.NewRunCondition(f.runsOn); err != nil {
		return nil, err //nolint:wrapcheck // wrapped by the caller
	}

	if len(f.dependsOn) > 0 && scope.ParentType != plan.TypeGraph {
		return nil, fmt.Errorf("%w: command %q is inside %q", ErrDependsOnOutsideGraph, f.name, scope.ParentLabel)
	}

	if _, err := ParseTimeout(f.timeout); err != nil {
		return nil, err
	}

	n := &plan.Node{
		Type:      f.typ,
		Label:     f.name,
		LocalID:   f.id,
		DependsOn: slices.Clone(f.dependsOn),
		CwdRel:    f.workingDirectory,
		Cwd:       resolveCwd(scope.Cwd, f.workingDirectory),
		// An absolute working directory is known whatever the batch's is.
		CwdKnownAfterApply: scope.CwdKnownAfterApply && !filepath.IsAbs(f.workingDirectory),
		Env:                mergeEnv(scope.Env, f.env),
		If:                 f.ifExpr,
		RunsOn:             f.runsOn,
		RunsOnExitCodes:    slices.Clone(f.runsOnExitCodes),
		Timeout:            f.timeout,
		Template:           scope.Template,
	}

	if err := checkConditions(n, f.name, f.env); err != nil {
		return nil, err
	}

	return n, nil
}

// resolveCwd resolves a command's working directory against its batch's.
func resolveCwd(parent, rel string) string {
	if parent == "" {
		parent = "."
	}

	switch {
	case rel == "":
		return parent
	case filepath.IsAbs(rel):
		return rel
	}

	return filepath.Join(parent, rel)
}

// mergeEnv returns the batch's environment with the command's own on top.
func mergeEnv(inherited, own map[string]string) map[string]string {
	if len(inherited) == 0 && len(own) == 0 {
		return nil
	}

	out := maps.Clone(inherited)
	if out == nil {
		out = make(map[string]string, len(own))
	}

	maps.Copy(out, own)

	return out
}

// checkConditions compiles the if expression and checks the placeholders in the command's own env
// values, so a mistake is reported when the configuration is loaded. A static if expression is
// evaluated now.
func checkConditions(n *plan.Node, name string, env map[string]string) error {
	if n.If != "" {
		p, err := expression.Compile(n.If)
		if err != nil {
			return fmt.Errorf("%w: command %q: if: %w", ErrInvalidExpression, name, err)
		}

		if p.IsStatic() {
			if v, err := p.Eval(expression.Env{}); err == nil {
				n.IfStatic = &v
			}
		}
	}

	for _, k := range slices.Sorted(maps.Keys(env)) {
		if err := expression.CheckPlaceholders(env[k]); err != nil {
			return fmt.Errorf("%w: command %q: env %s: %w", ErrInvalidExpression, name, k, err)
		}
	}

	return nil
}

// BaseFromNode builds the BaseCommand of a plan node.
func BaseFromNode(node plan.Node) (*runbatch.BaseCommand, error) {
	ro, err := runbatch.NewRunCondition(node.RunsOn)
	if err != nil {
		return nil, fmt.Errorf("node %s: %w", node.ID, err)
	}

	timeout, err := ParseTimeout(node.Timeout)
	if err != nil {
		return nil, fmt.Errorf("node %s: %w", node.ID, err)
	}

	base := runbatch.NewBaseCommand(node.Label, node.Cwd, ro, slices.Clone(node.RunsOnExitCodes), maps.Clone(node.Env))
	base.SetCwd(node.Cwd, node.CwdRel)
	base.ID = node.LocalID
	base.DependsOn = slices.Clone(node.DependsOn)
	base.NodeID = node.ID
	base.LabelPath = slices.Clone(node.LabelPath)
	base.Timeout = timeout

	if err := base.SetIf(node.If); err != nil {
		return nil, fmt.Errorf("%w: node %s: if: %w", ErrInvalidExpression, node.ID, err)
	}

	return base, nil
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
