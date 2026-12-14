// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"errors"
	"sync"

	"github.com/Azure/golden"
)

var (
	// ErrEvaluate is returned when the HCL configuration cannot be evaluated.
	ErrEvaluate = errors.New("failed to evaluate the HCL configuration")
)

// Evaluate evaluates the configuration with golden and collects its workflow blocks.
// It runs nothing: the workflows are compiled into a porch plan by config.CompileHCL.
func Evaluate(c *PorchConfig) (*EvaluatedConfig, error) {
	err := c.RunPlan()
	if err != nil {
		return nil, errors.Join(ErrEvaluate, err)
	}

	ec := &EvaluatedConfig{c: c}
	for _, rb := range golden.Blocks[*WorkflowBlock](c) {
		ec.addWorkflow(rb)
	}

	return ec, nil
}

// EvaluatedConfig is an HCL configuration after evaluation: its workflow blocks, with every
// expression evaluated.
type EvaluatedConfig struct {
	Workflows []*WorkflowBlock
	c         *PorchConfig
	mu        sync.Mutex
}

func (p *EvaluatedConfig) addWorkflow(c *WorkflowBlock) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.Workflows = append(p.Workflows, c)
}
