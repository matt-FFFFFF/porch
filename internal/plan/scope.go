// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"maps"
	"slices"
)

// ItemEnvVar is the environment variable a foreachdirectory sets to the item each of its commands runs for.
const ItemEnvVar = "ITEM"

// CwdStrategyItemRelative is the foreachdirectory working_directory_strategy that runs the commands in each item.
const CwdStrategyItemRelative = "item_relative"

// Scope is what a command being compiled inherits from the batch it is in.
type Scope struct {
	// ParentType is the command type of the batch, e.g. "serial"; empty for the root.
	ParentType string
	// ParentLabel is the label of the batch.
	ParentLabel string
	// LabelPath is the label path of the batch.
	LabelPath []string
	// Cwd is the working directory of the batch, resolved when the plan is made.
	Cwd string
	// Env is the merged environment of the batch.
	Env map[string]string
	// CwdKnownAfterApply is true when the batch's working directory is only known when the plan runs.
	CwdKnownAfterApply bool
	// Template is true under a foreachdirectory.
	Template bool
}

// RootScope is the scope of the commands at the top of a configuration, inside a root batch of the given type.
func RootScope() Scope {
	return Scope{Cwd: "."}
}

// ChildScope returns the scope of the children of n.
func (n *Node) ChildScope() Scope {
	s := Scope{
		ParentType:         n.Type,
		ParentLabel:        n.EffectiveLabel(),
		LabelPath:          append(slices.Clone(n.LabelPath), n.EffectiveLabel()),
		Cwd:                n.Cwd,
		Env:                maps.Clone(n.Env),
		CwdKnownAfterApply: n.CwdKnownAfterApply,
		Template:           n.Template,
	}

	if n.Type == TypeForEachDirectory {
		s.Template = true
		// Each item sets ITEM when it runs; the commands' own ITEM still wins.
		delete(s.Env, ItemEnvVar)

		if fe, ok := n.Spec.(*ForEachSpec); ok && fe.CwdStrategy == CwdStrategyItemRelative {
			s.CwdKnownAfterApply = true
		}
	}

	return s
}

// RunsChildrenInOrder reports whether a batch of the given type runs its children one after another,
// so a copycwdtotemp changes the working directory of the children after it.
func RunsChildrenInOrder(typ string) bool {
	return typ == TypeSerial || typ == TypeForEachDirectory
}
