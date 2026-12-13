// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCloneRunnable_SetsParents checks that every cloned child points at its cloned batch,
// so that working directory and label resolution walk the cloned tree.
func TestCloneRunnable_CopiesOutputFile(t *testing.T) {
	t.Parallel()

	orig := &OSCommand{BaseCommand: NewBaseCommand("leaf", "", RunOnAlways, nil, nil), OutputFile: "out.log"}
	clone, ok := cloneRunnable(orig).(*OSCommand)
	require.True(t, ok)
	assert.Equal(t, "out.log", clone.OutputFile)
}

func TestCloneRunnable_CopiesPrepare(t *testing.T) {
	t.Parallel()

	calls := 0
	orig := &OSCommand{BaseCommand: NewBaseCommand("leaf", "", RunOnAlways, nil, nil)}
	orig.SetPrepare(func(context.Context) ([]string, func(), error) {
		calls++

		return nil, nil, nil
	})

	clone, ok := cloneRunnable(orig).(*OSCommand)
	require.True(t, ok)
	require.NotNil(t, clone.prepare)

	_, _, err := clone.prepare(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
}

func TestCloneRunnable_SetsParents(t *testing.T) {
	t.Parallel()

	leaf := &OSCommand{BaseCommand: NewBaseCommand("leaf", "", RunOnAlways, nil, nil)}
	inner := &ParallelBatch{BaseCommand: NewBaseCommand("parallel", "", RunOnAlways, nil, nil), Commands: []Runnable{leaf}}
	nested := &ForEachCommand{
		BaseCommand:       NewBaseCommand("foreach", "", RunOnAlways, nil, nil),
		Commands:          []Runnable{inner},
		CwdStrategy:       CwdStrategyItemRelative,
		ItemsSkipOnErrors: []error{ErrSkipOnError},
	}
	top := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil), Commands: []Runnable{nested}}

	for _, p := range []struct {
		child  Runnable
		parent Runnable
	}{{leaf, inner}, {inner, nested}, {nested, top}} {
		p.child.SetParent(p.parent)
	}

	clone, ok := cloneRunnable(top).(*SerialBatch)
	require.True(t, ok)

	cNested, ok := clone.Commands[0].(*ForEachCommand)
	require.True(t, ok)
	assert.Same(t, clone, cNested.GetParent())
	assert.Equal(t, CwdStrategyItemRelative, cNested.CwdStrategy)
	assert.Equal(t, []error{ErrSkipOnError}, cNested.ItemsSkipOnErrors)

	cInner, ok := cNested.Commands[0].(*ParallelBatch)
	require.True(t, ok)
	assert.Same(t, cNested, cInner.GetParent())

	cLeaf := cInner.Commands[0]
	assert.Same(t, cInner, cLeaf.GetParent())
	assert.NotSame(t, leaf, cLeaf)
}
