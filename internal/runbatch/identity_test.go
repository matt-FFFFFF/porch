// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"strings"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func noopFn(label string) *FunctionCommand {
	return &FunctionCommand{
		BaseCommand: NewBaseCommand(label, ".", RunOnAlways, nil, nil),
		Func: func(context.Context, string, ...string) FunctionCommandReturn {
			return FunctionCommandReturn{}
		},
	}
}

// TestEvents_IdentityWithoutPlan checks that runnables not built from a plan get unique node IDs
// and label paths from their batches, so siblings with the same label are told apart.
func TestEvents_IdentityWithoutPlan(t *testing.T) {
	t.Parallel()

	inner := &SerialBatch{
		BaseCommand: NewBaseCommand("inner", ".", RunOnAlways, nil, nil),
		Commands:    []Runnable{noopFn("same"), noopFn("same")},
	}
	root := &SerialBatch{
		BaseCommand: NewBaseCommand("root", ".", RunOnAlways, nil, nil),
		Commands:    []Runnable{inner, noopFn("same")},
	}

	rep := &recordingReporter{}
	root.SetProgressReporter(rep)
	res := root.Run(context.Background())
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	started := map[string][]string{}

	for _, e := range rep.Events() {
		require.NotEmpty(t, e.NodeID, "every event has a node ID")

		if e.Kind == progress.KindStarted {
			started[e.NodeID] = e.LabelPath
		}
	}

	require.Len(t, started, 5, "root, inner and three commands each have their own node")

	rootID := root.NodeID
	assert.True(t, strings.HasPrefix(rootID, generatedIDPrefix))
	assert.Equal(t, []string{"root"}, started[rootID])
	assert.Equal(t, []string{"root", "inner"}, started[rootID+"/0"])
	assert.Equal(t, []string{"root", "inner", "same"}, started[rootID+"/0/0"])
	assert.Equal(t, []string{"root", "inner", "same"}, started[rootID+"/0/1"])
	assert.Equal(t, []string{"root", "same"}, started[rootID+"/1"])
}

// TestEvents_ForEachExpanded checks that a foreach reports the nodes it made before they report,
// and that each item's commands have IDs under their item.
func TestEvents_ForEachExpanded(t *testing.T) {
	t.Parallel()

	fe := NewForEachCommand(NewBaseCommand("each", ".", RunOnSuccess, nil, nil),
		func(context.Context, string) ([]string, error) { return []string{"a", "b"}, nil },
		ForEachSerial, []Runnable{noopFn("step")})
	fe.NodeID = "each"

	rep := &recordingReporter{}
	fe.SetProgressReporter(rep)
	res := fe.Run(context.Background())
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	events := rep.Events()

	expanded := -1

	for i, e := range events {
		if e.Kind == progress.KindExpanded {
			expanded = i

			assert.Equal(t, "each", e.NodeID)
			assert.Equal(t, []progress.Item{{NodeID: "each/0", Label: "[a]"}, {NodeID: "each/1", Label: "[b]"}}, e.Items)
		}
	}

	require.GreaterOrEqual(t, expanded, 0, "the foreach reports its items")

	steps := map[string]bool{}

	for i, e := range events {
		if strings.HasPrefix(e.NodeID, "each/") {
			assert.Greater(t, i, expanded, "items report after the foreach lists them")
		}

		if e.Kind == progress.KindStarted && e.LabelPath[len(e.LabelPath)-1] == "step" {
			steps[e.NodeID] = true
		}
	}

	assert.Equal(t, map[string]bool{"each/0/0": true, "each/1/0": true}, steps)
}

// TestEvents_ChildKeepsOwnReporter checks that a batch without a reporter leaves a child's own reporter alone.
func TestEvents_ChildKeepsOwnReporter(t *testing.T) {
	t.Parallel()

	child := noopFn("child")
	rep := &recordingReporter{}
	child.SetProgressReporter(rep)

	b := &SerialBatch{BaseCommand: NewBaseCommand("b", ".", RunOnAlways, nil, nil), Commands: []Runnable{child}}
	b.Run(context.Background())

	assert.NotEmpty(t, rep.Events(), "the child still reports")
}

// bareRunnable is a Runnable that does not embed *BaseCommand.
type bareRunnable struct {
	label string
	rep   progress.Reporter
}

func (b *bareRunnable) Run(context.Context) Results               { return Results{{Label: b.label}} }
func (b *bareRunnable) GetCwd() string                            { return "." }
func (b *bareRunnable) GetLabel() string                          { return b.label }
func (b *bareRunnable) ShouldRun(CommandStatus) ShouldRunAction   { return ShouldRunActionRun }
func (b *bareRunnable) SetProgressReporter(rep progress.Reporter) { b.rep = rep }
func (b *bareRunnable) GetProgressReporter() progress.Reporter    { return b.rep }
func (b *bareRunnable) GetType() string                           { return "bare" }

// TestEvents_IdentityWithoutBaseCommand checks that runnables that do not embed *BaseCommand get
// their own node IDs and label paths under their batch, even with the same label.
func TestEvents_IdentityWithoutBaseCommand(t *testing.T) {
	t.Parallel()

	a, b := &bareRunnable{label: "same"}, &bareRunnable{label: "same"}
	batch := &SerialBatch{BaseCommand: NewBaseCommand("b", ".", RunOnAlways, nil, nil), Commands: []Runnable{a, b}}
	batch.SetProgressReporter(&recordingReporter{})

	prepareChildren(batch, batch.Commands)

	idA, pathA := identity(a)
	idB, pathB := identity(b)

	assert.NotEqual(t, idA, idB)
	assert.Equal(t, batch.NodeID+"/0", idA)
	assert.Equal(t, batch.NodeID+"/1", idB)
	assert.Equal(t, []string{"b", "same"}, pathA)
	assert.Equal(t, []string{"b", "same"}, pathB)

	lone := &bareRunnable{label: "same"}
	idL, _ := identity(lone)
	assert.NotEqual(t, idA, idL, "a runnable outside a batch gets a generated ID of its own")
}

// anyFieldRunnable is a comparable type, with value receivers, whose values can hold a slice,
// which cannot be a map key.
type anyFieldRunnable struct {
	label string
	extra any
}

func (a anyFieldRunnable) Run(context.Context) Results             { return nil }
func (a anyFieldRunnable) GetCwd() string                          { return "." }
func (a anyFieldRunnable) GetLabel() string                        { return a.label }
func (a anyFieldRunnable) ShouldRun(CommandStatus) ShouldRunAction { return ShouldRunActionRun }
func (a anyFieldRunnable) SetProgressReporter(progress.Reporter)   {}
func (a anyFieldRunnable) GetProgressReporter() progress.Reporter  { return nil }
func (a anyFieldRunnable) GetType() string                         { return "anyField" }

func TestEvents_IdentityNonComparableValue(t *testing.T) {
	t.Parallel()

	r := anyFieldRunnable{label: "v", extra: []int{1}}
	batch := &SerialBatch{BaseCommand: NewBaseCommand("b", ".", RunOnAlways, nil, nil), Commands: []Runnable{r}}

	assert.NotPanics(t, func() { prepareChildren(batch, batch.Commands) })
	assert.NotPanics(t, func() { identity(r) })
}
