// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"maps"
	"slices"
)

// cloneRunnable creates a deep copy of a Runnable to avoid shared state between foreach iterations.
func cloneRunnable(r Runnable) Runnable {
	switch cmd := r.(type) {
	case *OSCommand:
		return &OSCommand{
			BaseCommand:      cloneBaseCommand(cmd.BaseCommand),
			Args:             slices.Clone(cmd.Args),
			Path:             cmd.Path,
			SuccessExitCodes: slices.Clone(cmd.SuccessExitCodes),
			SkipExitCodes:    slices.Clone(cmd.SkipExitCodes),
			OutputFile:       cmd.OutputFile,
			prepare:          cmd.prepare, // creates fresh per-run state, so it can be shared
			// sigCh is left nil - it will be initialized during run if needed
		}
	case *ServiceCommand:
		var ready *ReadinessCheck

		if cmd.Ready != nil {
			r := *cmd.Ready
			r.Args = slices.Clone(cmd.Ready.Args)
			r.SuccessExitCodes = slices.Clone(cmd.Ready.SuccessExitCodes)
			ready = &r
		}

		return &ServiceCommand{
			BaseCommand: cloneBaseCommand(cmd.BaseCommand),
			Path:        cmd.Path,
			Args:        slices.Clone(cmd.Args),
			OutputFile:  cmd.OutputFile,
			Ready:       ready,
		}
	case *FunctionCommand:
		return &FunctionCommand{
			BaseCommand: cloneBaseCommand(cmd.BaseCommand),
			Func:        cmd.Func, // function pointers can be shared
		}
	case *SerialBatch:
		clonedCommands := make([]Runnable, len(cmd.Commands))
		for i, subCmd := range cmd.Commands {
			clonedCommands[i] = cloneRunnable(subCmd)
		}

		clone := &SerialBatch{
			BaseCommand: cloneBaseCommand(cmd.BaseCommand),
			Commands:    clonedCommands,
		}
		setParent(clonedCommands, clone)

		return clone
	case *ParallelBatch:
		clonedCommands := make([]Runnable, len(cmd.Commands))
		for i, subCmd := range cmd.Commands {
			clonedCommands[i] = cloneRunnable(subCmd)
		}

		clone := &ParallelBatch{
			BaseCommand: cloneBaseCommand(cmd.BaseCommand),
			Commands:    clonedCommands,
			MaxParallel: cmd.MaxParallel,
			FailFast:    cmd.FailFast,
		}
		setParent(clonedCommands, clone)

		return clone
	case *GraphBatch:
		clonedCommands := make([]Runnable, len(cmd.Commands))
		for i, subCmd := range cmd.Commands {
			clonedCommands[i] = cloneRunnable(subCmd)
		}

		// deps is nil until Validate has been called; the clone then validates on Run.
		var deps [][]int
		if cmd.deps != nil {
			deps = make([][]int, len(cmd.deps))
			for i, d := range cmd.deps {
				deps[i] = slices.Clone(d)
			}
		}

		clone := &GraphBatch{
			BaseCommand: cloneBaseCommand(cmd.BaseCommand),
			Commands:    clonedCommands,
			MaxParallel: cmd.MaxParallel,
			FailFast:    cmd.FailFast,
			deps:        deps,
			ancestors:   cmd.ancestors, // never changed once set
			order:       cmd.order,     // never changed once set
		}

		setParent(clonedCommands, clone)

		return clone
	case *ForEachCommand:
		clonedCommands := make([]Runnable, len(cmd.Commands))
		for i, subCmd := range cmd.Commands {
			clonedCommands[i] = cloneRunnable(subCmd)
		}

		clone := &ForEachCommand{
			BaseCommand:       cloneBaseCommand(cmd.BaseCommand),
			ItemsProvider:     cmd.ItemsProvider,
			Commands:          clonedCommands,
			Mode:              cmd.Mode,
			CwdStrategy:       cmd.CwdStrategy,
			MaxParallel:       cmd.MaxParallel,
			FailFast:          cmd.FailFast,
			ItemsSkipOnErrors: slices.Clone(cmd.ItemsSkipOnErrors),
		}
		setParent(clonedCommands, clone)

		return clone
	default:
		// For unknown types, return the original - this should not happen in normal usage
		return r
	}
}

// setParent sets the parent of each cloned child to the cloned batch, so that working directory
// and label resolution follow the cloned tree instead of stopping at a nil parent.
func setParent(children []Runnable, parent Runnable) {
	for _, child := range children {
		child.SetParent(parent)
	}
}

// cloneBaseCommand creates a deep copy of a BaseCommand.
func cloneBaseCommand(base *BaseCommand) *BaseCommand {
	return &BaseCommand{
		Label:           base.Label,
		cwd:             base.cwd,
		RunsOnCondition: base.RunsOnCondition,
		RunsOnExitCodes: slices.Clone(base.RunsOnExitCodes),
		Env:             maps.Clone(base.Env),
		Timeout:         base.Timeout,
		ID:              base.ID,
		DependsOn:       slices.Clone(base.DependsOn),
		ifProgram:       base.ifProgram, // never changed once compiled
		// parent is intentionally not copied - it will be set later
	}
}
