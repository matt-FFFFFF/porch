// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

func planNode(typ, label string, kids ...*plan.Node) *plan.Node {
	n := &plan.Node{Type: typ, Label: label, Cwd: ".", RunsOn: "success"}
	for _, k := range kids {
		n.AddChild(k)
	}

	return n
}

// testPlan is a serial root holding a command, a foreach, a parallel batch and a command after it.
func testPlan(t *testing.T) *plan.Plan {
	t.Helper()

	p, err := plan.Finalize("demo", nil, planNode(plan.TypeSerial, "root",
		planNode(plan.TypeShell, "build"),
		planNode(plan.TypeForEachDirectory, "each", planNode(plan.TypeShell, "lint")),
		planNode(plan.TypeParallel, "checks",
			planNode(plan.TypeShell, "unit"),
			planNode(plan.TypeService, "db"),
		),
		planNode(plan.TypeShell, "deploy"),
	))
	require.NoError(t, err)

	return p
}

func ev(kind progress.Kind, id string, at time.Duration) progress.Event {
	return progress.Event{Kind: kind, NodeID: id, Time: t0.Add(at)}
}

func fin(id string, at time.Duration, status runbatch.ResultStatus) progress.Event {
	e := ev(progress.KindFinished, id, at)
	e.Status = status.String()

	return e
}

// ids returns the IDs of the nodes in the order Walk visits them.
func ids(s *State) []string {
	var out []string

	s.Walk(func(n *Node, _ int, _ bool) { out = append(out, n.ID) })

	return out
}

func TestState_ShowsWholePlanPending(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	assert.Equal(t, []string{"0", "1", "1/0", "2", "2/0", "2/1", "3"}, ids(s))

	lint, ok := s.Node("1/0")
	require.True(t, ok)
	assert.True(t, lint.Template, "commands under a foreach are templates until it expands")

	s.Walk(func(n *Node, _ int, _ bool) { assert.Equal(t, StatusPending, n.Status, n.ID) })

	assert.Equal(t, Counts{Total: 5, Pending: 5}, s.Counts())
	assert.False(t, s.Failed())

	_, ok = s.ETA(t0.Add(time.Second))
	assert.False(t, ok, "no ETA before a command finishes")
}

func TestState_Lifecycle(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	s.Apply(ev(progress.KindStarted, plan.RootID, 0))
	s.Apply(ev(progress.KindStarted, "0", 0))

	build, _ := s.Node("0")
	assert.Equal(t, StatusRunning, build.Status)
	assert.Equal(t, t0, build.Started)

	s.Apply(progress.Event{Kind: progress.KindOutput, NodeID: "0", Chunk: "compiling\nhalf a li"})
	assert.Equal(t, "half a li", build.LastLine, "the line being written shows too")
	s.Apply(progress.Event{Kind: progress.KindOutput, NodeID: "0", Chunk: "ne\n"})
	assert.Equal(t, "half a line", build.LastLine, "a chunk continues the line before it")

	s.Apply(fin("0", 2*time.Second, runbatch.ResultStatusSuccess))
	assert.Equal(t, StatusSuccess, build.Status)
	assert.Equal(t, t0.Add(2*time.Second), build.Finished)

	eta, ok := s.ETA(t0.Add(2 * time.Second))
	require.True(t, ok)
	assert.Equal(t, 8*time.Second, eta, "4 commands left at 2s each")

	failed := fin("2/0", 3*time.Second, runbatch.ResultStatusError)
	failed.Err = errors.New("exit status 1")
	failed.Diagnostic = "unit: 3 tests failed"
	s.Apply(failed)

	unit, _ := s.Node("2/0")
	assert.Equal(t, StatusFailed, unit.Status)
	assert.Equal(t, "unit: 3 tests failed", unit.Message, "stderr explains a failure better than the error")

	s.Apply(ev(progress.KindStarted, "2/1", time.Second))
	s.Apply(ev(progress.KindReady, "2/1", 2*time.Second))

	db, _ := s.Node("2/1")
	assert.True(t, db.Ready)
	assert.Equal(t, StatusRunning, db.Status, "a ready service runs until it stops")

	skipped := ev(progress.KindSkipped, "3", 4*time.Second)
	skipped.Reason = "previous command failed"
	s.Apply(skipped)

	deploy, _ := s.Node("3")
	assert.Equal(t, StatusSkipped, deploy.Status)
	assert.Equal(t, "previous command failed", deploy.Message)

	cancelled := fin("2/1", 5*time.Second, runbatch.ResultStatusCancelled)
	cancelled.Err = errors.New("context canceled")
	s.Apply(cancelled)
	assert.Equal(t, StatusCancelled, db.Status)

	assert.True(t, s.Failed())
	assert.True(t, s.Finished.IsZero())
	s.Apply(fin(plan.RootID, 6*time.Second, runbatch.ResultStatusError))
	assert.Equal(t, t0.Add(6*time.Second), s.Finished)

	assert.Equal(t, Counts{Total: 5, Success: 1, Failed: 1, Skipped: 2, Cancelled: 1}, s.Counts(),
		"the foreach's command did not run")
}

func TestState_ForeachExpands(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	s.Apply(progress.Event{Kind: progress.KindExpanded, NodeID: "1", Items: []progress.Item{
		{NodeID: "1/0", Label: "[a]"},
		{NodeID: "1/1", Label: "[b]"},
	}})

	assert.Equal(t, []string{"0", "1", "1/0", "1/0/0", "1/1", "1/1/0", "2", "2/0", "2/1", "3"}, ids(s))

	item, _ := s.Node("1/1")
	assert.Equal(t, "[b]", item.Label)

	lint, _ := s.Node("1/1/0")
	assert.Equal(t, "lint", lint.Label)
	assert.False(t, lint.Template)

	s.Apply(ev(progress.KindStarted, "1/1/0", 0))
	assert.Equal(t, StatusRunning, lint.Status)
	assert.Equal(t, 6, s.Counts().Total, "each item's commands count")
}

func TestState_RootForeachExpands(t *testing.T) {
	t.Parallel()

	p, err := plan.Finalize("root foreach", nil, planNode(plan.TypeForEachDirectory, "each",
		planNode(plan.TypeShell, "lint"),
	))
	require.NoError(t, err)

	s := NewState(p, t0)
	assert.Equal(t, []string{"0"}, ids(s))

	s.Apply(progress.Event{
		Kind: progress.KindExpanded, NodeID: plan.RootID, Items: []progress.Item{{NodeID: "./0", Label: "[a]"}},
	})
	assert.Equal(t, []string{"./0", "./0/0"}, ids(s), "the IDs the run gives the item's commands")
}

func TestState_SkippedBatchSettlesItsCommands(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	skipped := ev(progress.KindSkipped, "2", time.Second)
	skipped.Reason = "if was false"
	s.Apply(skipped)

	unit, _ := s.Node("2/0")
	assert.Equal(t, StatusSkipped, unit.Status)
	assert.Equal(t, "if was false", unit.Message)

	failed := fin("1", time.Second, runbatch.ResultStatusError)
	failed.Err = errors.New("items provider function failed")
	s.Apply(failed)

	lint, _ := s.Node("1/0")
	assert.Equal(t, StatusSkipped, lint.Status, "a foreach that cannot list its items runs none")
	assert.Equal(t, notRun, lint.Message)

	assert.Equal(t, Counts{Total: 5, Pending: 2, Skipped: 3}, s.Counts())
}

func TestState_EmptyForeachIsNotACommand(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	s.Apply(progress.Event{Kind: progress.KindExpanded, NodeID: "1"})
	s.Apply(fin("1", time.Second, runbatch.ResultStatusSuccess))

	assert.Equal(t, 4, s.Counts().Total)
}

func TestState_EmptyForeachFromTheExecutor(t *testing.T) {
	t.Parallel()

	fe := runbatch.NewForEachCommand(runbatch.NewBaseCommand("each", ".", runbatch.RunOnSuccess, nil, nil),
		func(context.Context, string) ([]string, error) { return nil, nil },
		runbatch.ForEachSerial, nil)
	fe.NodeID = "1"
	fe.LabelPath = []string{"root", "each"}

	rec := &recorder{}
	fe.SetProgressReporter(rec)
	fe.Run(t.Context())

	s := NewState(testPlan(t), t0)
	for _, e := range rec.events {
		s.Apply(e)
	}

	f, _ := s.Node("1")
	assert.Equal(t, StatusSuccess, f.Status)
	assert.Empty(t, f.Children, "a foreach with no items runs no commands")
	assert.Equal(t, 4, s.Counts().Total)
}

func TestState_FailedRoot(t *testing.T) {
	t.Parallel()

	p, err := plan.Finalize("root foreach", nil, planNode(plan.TypeForEachDirectory, "each",
		planNode(plan.TypeShell, "lint"),
	))
	require.NoError(t, err)

	s := NewState(p, t0)
	s.Apply(fin(plan.RootID, time.Second, runbatch.ResultStatusError))

	assert.True(t, s.Failed(), "the root failed listing its items, with no command failing")
}

func TestState_OutputRefreshesLabels(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	e := progress.Event{Kind: progress.KindOutput, NodeID: "0", LabelPath: []string{"root", "build ***"}, Chunk: "x\n"}
	s.Apply(e)

	n, _ := s.Node("0")
	assert.Equal(t, "build ***", n.Label)
}

// recorder records the events reported to it. The runnable reports from one goroutine.
type recorder struct{ events []progress.Event }

func (r *recorder) Report(e progress.Event) { r.events = append(r.events, e) }
func (*recorder) Close()                    {}

func TestState_StatusMapping(t *testing.T) {
	t.Parallel()

	for status, want := range map[runbatch.ResultStatus]Status{
		runbatch.ResultStatusSuccess:   StatusSuccess,
		runbatch.ResultStatusWarning:   StatusSuccess,
		runbatch.ResultStatusError:     StatusFailed,
		runbatch.ResultStatusTimedOut:  StatusFailed,
		runbatch.ResultStatusCancelled: StatusCancelled,
		runbatch.ResultStatusSkipped:   StatusSkipped,
		runbatch.ResultStatusUnknown:   StatusFailed,
	} {
		s := NewState(testPlan(t), t0)
		s.Apply(fin("0", time.Second, status))

		n, _ := s.Node("0")
		assert.Equal(t, want, n.Status, status.String())
	}
}

func TestState_WaitingOn(t *testing.T) {
	t.Parallel()

	compile := planNode(plan.TypeShell, "compile")
	compile.LocalID = "compile"
	db := planNode(plan.TypeService, "db")
	db.LocalID = "db"
	test := planNode(plan.TypeShell, "test")
	test.DependsOn = []string{"compile", "db"}

	p, err := plan.Finalize("graph", nil, planNode(plan.TypeGraph, "root", compile, db, test))
	require.NoError(t, err)

	s := NewState(p, t0)

	n, ok := s.Node("2")
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"compile", "db"}, s.WaitingOn(n))

	s.Apply(ev(progress.KindStarted, "db", 0))
	s.Apply(ev(progress.KindReady, "db", time.Second))
	assert.Equal(t, []string{"compile"}, s.WaitingOn(n), "a ready service lets its dependents start")

	s.Apply(fin("compile", time.Second, runbatch.ResultStatusSuccess))
	assert.Empty(t, s.WaitingOn(n))
}

func TestState_EventLabelsAreMasked(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	e := ev(progress.KindStarted, "2/0", 0)
	e.LabelPath = []string{"root", "checks ***", "unit ***"}
	s.Apply(e)

	unit, _ := s.Node("2/0")
	checks, _ := s.Node("2")

	assert.Equal(t, "unit ***", unit.Label)
	assert.Equal(t, "checks ***", checks.Label)
}

func TestState_UnknownNodeIsAdded(t *testing.T) {
	t.Parallel()

	s := NewState(testPlan(t), t0)

	e := ev(progress.KindStarted, "2/9", 0)
	e.LabelPath = []string{"root", "checks", "extra"}
	s.Apply(e)

	n, ok := s.Node("2/9")
	require.True(t, ok)
	assert.Equal(t, "2", n.Parent)
	assert.Equal(t, "extra", n.Label)
}

func TestNode_PartialLineIsBounded(t *testing.T) {
	t.Parallel()

	var n Node

	long := make([]byte, maxPartialLine*2)
	for i := range long {
		long[i] = 'x'
	}

	n.appendOutput(progress.Stdout, string(long))
	assert.Len(t, n.partial[progress.Stdout], maxPartialLine)
}

func TestLastNonEmptyLine(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"":                       "",
		"one\ntwo\n":             "two",
		"one\n\n  \n":            "one",
		"50%\r100%\r\n":          "100%",
		"  padded  ":             "padded",
		"progress 10%\rdone\n\n": "done",
	} {
		assert.Equal(t, want, lastNonEmptyLine(in), "%q", in)
	}
}
