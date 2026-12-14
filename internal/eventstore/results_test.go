// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import (
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func planNode(typ, label string, kids ...*plan.Node) *plan.Node {
	n := &plan.Node{Type: typ, Label: label, Cwd: ".", RunsOn: "success"}
	for _, k := range kids {
		n.AddChild(k)
	}

	return n
}

// projectionPlan is a serial root holding a command, a foreach, a service, a command that is
// skipped and a batch that is cancelled before it starts.
func projectionPlan(t *testing.T) *plan.Plan {
	t.Helper()

	p, err := plan.Finalize("projection", nil, planNode(plan.TypeSerial, "root",
		planNode(plan.TypeShell, "build"),
		planNode(plan.TypeForEachDirectory, "each", planNode(plan.TypeShell, "lint")),
		planNode(plan.TypeService, "svc"),
		planNode(plan.TypeShell, "skipped"),
		planNode(plan.TypeSerial, "later", planNode(plan.TypeShell, "never")),
	))
	require.NoError(t, err)

	return p
}

func finished(id string, path []string, typ string, status runbatch.ResultStatus) progress.Event {
	return progress.Event{
		Kind: progress.KindFinished, NodeID: id, LabelPath: path, Label: path[len(path)-1],
		RunnableType: typ, Status: status.String(),
	}
}

func TestResults_Projection(t *testing.T) {
	t.Parallel()

	p := projectionPlan(t)
	start := time.Now()

	build := finished("0", []string{"root", "build"}, runbatch.OSCommandType, runbatch.ResultStatusSuccess)
	build.Stdout = "built\n"
	build.Outputs = map[string]string{"version": "1.2.3"}
	build.NewCwd = "/tmp/copy"
	build.StartedAt = start
	build.FinishedAt = start.Add(time.Second)
	build.Duration = time.Second

	lintA := finished("1/0/0", []string{"root", "each (parallel)", "[a]", "lint"},
		runbatch.OSCommandType, runbatch.ResultStatusError)
	lintA.ExitCode = 2
	lintA.Stderr = "lint failed\n"
	lintA.Err = runbatch.ErrResultChildrenHasError

	svcFinished := finished("2", []string{"root", "svc"}, runbatch.ServiceCommandType, runbatch.ResultStatusSuccess)
	svcFinished.Stdout = "served\n"

	events := []progress.Event{
		{Kind: progress.KindStarted, NodeID: "."},
		build,
		{Kind: progress.KindExpanded, NodeID: "1", Items: []progress.Item{
			{NodeID: "1/0", Label: "[a]"}, {NodeID: "1/1", Label: "[b]"},
		}},
		{Kind: progress.KindOutput, NodeID: "1/0/0", Chunk: "lint failed\n"},
		lintA,
		finished("1/1/0", []string{"root", "each (parallel)", "[b]", "lint"},
			runbatch.OSCommandType, runbatch.ResultStatusSuccess),
		finished("1/0", []string{"root", "each (parallel)", "[a]"}, runbatch.SerialBatchType, runbatch.ResultStatusError),
		finished("1/1", []string{"root", "each (parallel)", "[b]"}, runbatch.SerialBatchType, runbatch.ResultStatusSuccess),
		finished("1", []string{"root", "each (parallel)"}, runbatch.ParallelBatchType, runbatch.ResultStatusError),
		// A service is ready first, and finishes when its batch ends.
		{Kind: progress.KindReady, NodeID: "2", LabelPath: []string{"root", "svc"}},
		{
			Kind: progress.KindSkipped, NodeID: "3", LabelPath: []string{"root", "skipped"}, Label: "skipped",
			RunnableType: runbatch.OSCommandType, Status: runbatch.ResultStatusSkipped.String(),
			Err: runbatch.ErrSkipOnError, Reason: "Command skipped due to previous error",
		},
		// Cancelled before it started: none of its children report.
		{
			Kind: progress.KindFinished, NodeID: "4", LabelPath: []string{"root", "later"}, Label: "later",
			RunnableType: runbatch.SerialBatchType, Status: runbatch.ResultStatusCancelled.String(), ExitCode: -1,
		},
		svcFinished,
		finished(".", []string{"root"}, runbatch.SerialBatchType, runbatch.ResultStatusError),
	}

	res := Results(p, events)
	require.Len(t, res, 1)

	root := res[0]
	assert.Equal(t, "root", root.Label)
	assert.Equal(t, runbatch.ResultStatusError, root.Status)
	require.Len(t, root.Children, 5)

	b := root.Children[0]
	assert.Equal(t, "build", b.Label)
	assert.Equal(t, runbatch.OSCommandType, b.Type)
	assert.Equal(t, []byte("built\n"), b.StdOut)
	assert.Nil(t, b.StdErr, "no output is nil, as in a result")
	assert.Equal(t, map[string]string{"version": "1.2.3"}, b.Outputs)
	assert.Equal(t, "/tmp/copy", b.NewCwd())
	assert.Equal(t, start, b.StartedAt)
	assert.Equal(t, time.Second, b.Duration)

	each := root.Children[1]
	assert.Equal(t, "each (parallel)", each.Label, "the batch the foreach generated reports for it")
	require.Len(t, each.Children, 2)
	assert.Equal(t, "[a]", each.Children[0].Label)
	assert.Equal(t, "[b]", each.Children[1].Label)
	require.Len(t, each.Children[0].Children, 1)
	assert.Equal(t, 2, each.Children[0].Children[0].ExitCode)
	assert.Equal(t, []byte("lint failed\n"), each.Children[0].Children[0].StdErr)
	require.Len(t, each.Children[1].Children, 1)
	assert.Equal(t, runbatch.ResultStatusSuccess, each.Children[1].Children[0].Status)

	svc := root.Children[2]
	assert.Equal(t, runbatch.ResultStatusSuccess, svc.Status)
	assert.Equal(t, []byte("served\n"), svc.StdOut, "the result is the one reported when the service stopped")

	skipped := root.Children[3]
	assert.Equal(t, runbatch.ResultStatusSkipped, skipped.Status)
	require.ErrorIs(t, skipped.Error, runbatch.ErrSkipOnError)

	later := root.Children[4]
	assert.Equal(t, runbatch.ResultStatusCancelled, later.Status)
	assert.Equal(t, -1, later.ExitCode)
	assert.Empty(t, later.Children, "a batch cancelled before it started has no child results")
	assert.True(t, later.StartedAt.IsZero())
}

func TestResults_UnnamedCommandKeepsItsLabel(t *testing.T) {
	t.Parallel()

	p := projectionPlan(t)

	// A command with no name has an empty label; only its label path shows the default label.
	build := finished("0", []string{"root", plan.DefaultLabel}, runbatch.OSCommandType, runbatch.ResultStatusSuccess)
	build.Label = ""

	res := Results(p, []progress.Event{
		build,
		finished(".", []string{"root"}, runbatch.SerialBatchType, runbatch.ResultStatusSuccess),
	})
	require.Len(t, res, 1)
	require.Len(t, res[0].Children, 1)
	assert.Empty(t, res[0].Children[0].Label)
}

func TestResults_RootForeach(t *testing.T) {
	t.Parallel()

	p, err := plan.Finalize("root foreach", nil, planNode(plan.TypeForEachDirectory, "each",
		planNode(plan.TypeShell, "lint"),
	))
	require.NoError(t, err)

	res := Results(p, []progress.Event{
		{Kind: progress.KindExpanded, NodeID: plan.RootID, Items: []progress.Item{{NodeID: "./0", Label: "[a]"}}},
		finished("./0/0", []string{"each (serial)", "[a]", "lint"}, runbatch.OSCommandType, runbatch.ResultStatusSuccess),
		finished("./0", []string{"each (serial)", "[a]"}, runbatch.SerialBatchType, runbatch.ResultStatusSuccess),
		finished(plan.RootID, []string{"each (serial)"}, runbatch.SerialBatchType, runbatch.ResultStatusSuccess),
	})
	require.Len(t, res, 1)
	require.Len(t, res[0].Children, 1)
	require.Len(t, res[0].Children[0].Children, 1, "the item's command is under the item")
	assert.Equal(t, "lint", res[0].Children[0].Children[0].Label)
}

func TestResults_NotFinished(t *testing.T) {
	t.Parallel()

	p := projectionPlan(t)
	start := time.Now()

	assert.Nil(t, Results(p, nil), "nothing started")

	t.Run("first command still running", func(t *testing.T) {
		t.Parallel()

		// As when the TUI returns before any command has finished.
		res := Results(p, []progress.Event{
			{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"root"}, RunnableType: runbatch.SerialBatchType},
			{
				Kind: progress.KindStarted, NodeID: "0", LabelPath: []string{"root", "build"}, Label: "build",
				RunnableType: runbatch.OSCommandType, Time: start,
			},
		})
		require.Len(t, res, 1)

		root := res[0]
		assert.Equal(t, runbatch.ResultStatusCancelled, root.Status, "the run did not finish")
		require.ErrorIs(t, root.Error, ErrNotFinished)
		assert.Equal(t, runbatch.ResultStatusCancelled, res.OverallStatus())
		require.Len(t, root.Children, 1, "nodes that never started are left out")

		build := root.Children[0]
		assert.Equal(t, "build", build.Label)
		assert.Equal(t, runbatch.OSCommandType, build.Type)
		assert.Equal(t, -1, build.ExitCode)
		assert.Equal(t, start, build.StartedAt)
		require.ErrorIs(t, build.Error, ErrNotFinished)
	})

	t.Run("command still running after a finished sibling", func(t *testing.T) {
		t.Parallel()

		res := Results(p, []progress.Event{
			{Kind: progress.KindStarted, NodeID: "."},
			finished("0", []string{"root", "build"}, runbatch.OSCommandType, runbatch.ResultStatusSuccess),
			{Kind: progress.KindStarted, NodeID: "2", LabelPath: []string{"root", "svc"}, Label: "svc"},
			{Kind: progress.KindReady, NodeID: "2", LabelPath: []string{"root", "svc"}, Label: "svc", Cwd: "/srv"},
		})
		require.Len(t, res, 1)

		root := res[0]
		require.ErrorIs(t, root.Error, ErrNotFinished)
		require.Len(t, root.Children, 2)
		assert.Equal(t, runbatch.ResultStatusSuccess, root.Children[0].Status)

		svc := root.Children[1]
		assert.Equal(t, "svc", svc.Label)
		assert.Equal(t, runbatch.ResultStatusCancelled, svc.Status)
		assert.Equal(t, "/srv", svc.Cwd, "from the ready event")
		require.ErrorIs(t, svc.Error, ErrNotFinished)
	})
}

func TestRuntimeID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		parentID, parent, childID, want string
	}{
		{plan.RootID, plan.RootID, "0", "0"},
		{"a", "a", "a/b", "a/b"},
		// The commands of a foreach run once per item, under the item's ID.
		{"fe", "fe/2", "fe/0", "fe/2/0"},
		{"fe/0", "fe/2/0", "fe/0/x", "fe/2/0/x"},
		// A foreach in a foreach: the inner item's ID replaces the inner foreach's.
		{"fe/0", "fe/2/0/1", "fe/0/y", "fe/2/0/1/y"},
		// The root's children have no prefix, so the items of a root foreach add theirs in front.
		{plan.RootID, "./0", "0", "./0/0"},
		{"0", "./1/0", "0/x", "./1/0/x"},
	}

	for _, tc := range tests {
		assert.Equal(t, tc.want, RuntimeID(tc.parentID, tc.parent, tc.childID), "%+v", tc)
	}
}
