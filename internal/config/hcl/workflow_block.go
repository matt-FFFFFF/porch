// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"errors"

	"github.com/Azure/golden"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

const (
	workflowBlockAddressLength = 2
	workflowBlockName          = "workflow"
)

// commandDependsOnAttr is the command attribute that shares its name with golden's depends_on meta attribute.
const commandDependsOnAttr = "depends_on"

// ErrDecodeWorkflow is returned when a workflow block cannot be decoded.
var ErrDecodeWorkflow = errors.New("failed to decode workflow block")

var (
	_ golden.ApplyBlock   = (*WorkflowBlock)(nil)
	_ golden.CustomDecode = (*WorkflowBlock)(nil)
)

// WorkflowBlock represents a workflow block in the Porch configuration.
type WorkflowBlock struct {
	*golden.BaseBlock
	WorkflowName string `hcl:"name"`
	Description  string `hcl:"description,optional"`
	Source       string `hcl:"source,optional"`
	// Mask names environment variables whose values are masked in all output.
	Mask []string `hcl:"mask,optional"`
	// Commands is populated by Decode. It deliberately has no hcl tag: golden converts every
	// tagged field into a cty value for the evaluation context, and that conversion panics on
	// lists of commands with differing shapes (e.g. a shell command next to a serial command
	// with nested commands).
	Commands []*CommandBlock
}

// workflowBody is the decode target for a workflow block body.
type workflowBody struct {
	WorkflowName string          `hcl:"name"`
	Description  string          `hcl:"description,optional"`
	Source       string          `hcl:"source,optional"`
	Mask         []string        `hcl:"mask,optional"`
	Commands     []*CommandBlock `hcl:"command,block"`
}

// Decode implements golden.CustomDecode. It expands dynamic blocks and decodes the
// workflow body, including nested command blocks.
//
// ExpandDynamicBlocks replaces the attribute expressions of nested blocks with their evaluated
// values in place. Every for_each instance of a workflow shares the same underlying syntax block,
// so the block is cloned first; otherwise later instances would reuse the nested command values
// of the first instance that was decoded.
func (b *WorkflowBlock) Decode(hb *golden.HclBlock, evalContext *hcl.EvalContext) error {
	expanded, err := golden.CloneHclBlock(hb).ExpandDynamicBlocks(evalContext)
	if err != nil {
		return err //nolint:wrapcheck
	}

	var body workflowBody
	if diag := gohcl.DecodeBody(cleanBodyForDecode(expanded.Body, true), evalContext, &body); diag.HasErrors() {
		return errors.Join(ErrDecodeWorkflow, diag)
	}

	b.WorkflowName = body.WorkflowName
	b.Description = body.Description
	b.Source = body.Source
	b.Mask = body.Mask
	b.Commands = body.Commands

	return nil
}

// cleanBodyForDecode removes golden meta attributes and blocks (for_each, depends_on,
// dynamic, precondition) so that they do not fail strict gohcl decoding.
//
// The meta attributes belong to the workflow block itself (top is true). In nested command blocks
// depends_on is a command attribute and is kept; for_each is still removed there.
func cleanBodyForDecode(body *hclsyntax.Body, top bool) *hclsyntax.Body {
	newBody := &hclsyntax.Body{
		Attributes: make(hclsyntax.Attributes, len(body.Attributes)),
		SrcRange:   body.SrcRange,
		EndRange:   body.EndRange,
	}

	for name, attr := range body.Attributes {
		if golden.MetaAttributeNames.Contains(name) && (top || name != commandDependsOnAttr) {
			continue
		}

		newBody.Attributes[name] = attr
	}

	for _, nb := range body.Blocks {
		if golden.MetaNestedBlockNames.Contains(nb.Type) {
			continue
		}

		clone := *nb
		clone.Body = cleanBodyForDecode(nb.Body, false)
		newBody.Blocks = append(newBody.Blocks, &clone)
	}

	return newBody
}

// Type returns the type of the block.
func (b *WorkflowBlock) Type() string {
	return ""
}

// BlockType returns the type of the block, which is "workflow" for WorkflowBlock.
func (b *WorkflowBlock) BlockType() string {
	return workflowBlockName
}

// AddressLength returns the length of the address for the block.
func (b *WorkflowBlock) AddressLength() int {
	return workflowBlockAddressLength
}

// CanExecutePrePlan checks if the block can be executed before the plan is applied.
func (b *WorkflowBlock) CanExecutePrePlan() bool {
	return false
}

// Apply is a no-op. Porch does not execute workflows during golden's apply phase: the evaluated
// workflow blocks are compiled into a porch plan by config.CompileHCL, and "porch apply" runs that plan.
func (b *WorkflowBlock) Apply() error {
	return nil
}

// CommandBlock represents a command block within a workflow.
type CommandBlock struct {
	Type             string            `hcl:"type"`
	Name             string            `hcl:"name,optional"`
	WorkingDirectory string            `hcl:"working_directory,optional"`
	RunsOnCondition  string            `hcl:"runs_on_condition,optional"`
	RunsOnExitCodes  []int             `hcl:"runs_on_exit_codes,optional"`
	Enabled          *bool             `hcl:"enabled,optional"`
	Env              map[string]string `hcl:"env,optional"`
	Timeout          string            `hcl:"timeout,optional"`
	ID               string            `hcl:"id,optional"`
	DependsOn        []string          `hcl:"depends_on,optional"`
	If               string            `hcl:"if,optional"`

	// Parallel and foreachdirectory (parallel mode) attributes
	MaxParallel int   `hcl:"max_parallel,optional"`
	FailFast    *bool `hcl:"fail_fast,optional"`

	// Shell/PowerShell specific attributes
	CommandLine      string `hcl:"command_line,optional"`
	Script           string `hcl:"script,optional"`
	ScriptFile       string `hcl:"script_file,optional"`
	SuccessExitCodes []int  `hcl:"success_exit_codes,optional"`
	SkipExitCodes    []int  `hcl:"skip_exit_codes,optional"`
	OutputFile       string `hcl:"output_file,optional"`

	// Service specific
	Ready *ReadyBlock `hcl:"ready,block"`

	// Foreachdirectory specific attributes
	Mode                     string `hcl:"mode,optional"`
	WorkingDirectoryStrategy string `hcl:"working_directory_strategy,optional"`
	Depth                    int    `hcl:"depth,optional"`
	IncludeHidden            bool   `hcl:"include_hidden,optional"`
	SkipOnNotExist           bool   `hcl:"skip_on_not_exist,optional"`

	// Copy command specific
	CWD string `hcl:"cwd,optional"`

	// Nested commands (for serial, parallel, foreachdirectory)
	Commands []*CommandBlock `hcl:"command,block"`
}

// ReadyBlock is the readiness check of a service command.
type ReadyBlock struct {
	CommandLine      string `hcl:"command_line"`
	Interval         string `hcl:"interval,optional"`
	Timeout          string `hcl:"timeout,optional"`
	SuccessExitCodes []int  `hcl:"success_exit_codes,optional"`
}

// IsEnabled reports whether the command is enabled. Commands are enabled unless
// the enabled attribute is explicitly set to false.
func (c *CommandBlock) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}
