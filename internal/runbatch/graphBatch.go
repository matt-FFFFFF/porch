// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

var _ Runnable = (*GraphBatch)(nil)

const (
	// GraphBatchType is the type identifier for GraphBatch runnables.
	GraphBatchType = "GraphBatch"
)

var (
	// ErrDuplicateID is returned when two commands in the same graph batch have the same id.
	ErrDuplicateID = errors.New("duplicate command id")
	// ErrUnknownDependency is returned when depends_on names an id that is not a command in the same graph batch.
	ErrUnknownDependency = errors.New("unknown dependency")
	// ErrDependencyCycle is returned when the depends_on relationships in a graph batch form a cycle.
	ErrDependencyCycle = errors.New("dependency cycle")
)

// identified is implemented by runnables that can carry an id and dependencies.
// Every runnable that embeds *BaseCommand implements it.
type identified interface {
	GetID() string
	GetDependsOn() []string
}

// GraphBatch runs its commands as a dependency graph: each command starts as soon as
// the sibling commands named in its DependsOn have finished. Commands without dependencies
// start at once.
//
// Before a command starts, its RunsOnCondition is checked against the combined result of its
// dependencies: the most severe non-success status among them, or success when they all succeeded.
type GraphBatch struct {
	*BaseCommand
	Commands []Runnable // The commands or nested batches to run
	// MaxParallel limits how many children run at once. Zero means no limit.
	// A child waiting for its dependencies does not take a slot.
	MaxParallel int
	// FailFast cancels the remaining children when one fails.
	// Nil means use the run-wide default (RunOptions.FailFast).
	FailFast *bool
	// deps holds, for each child, the indices of the children it depends on. It is set by Validate.
	deps [][]int
	// ancestors holds, for each child, the indices of all the children it depends on directly or
	// through others, dependencies first (see order). It is set by Validate.
	ancestors [][]int
	// order lists the children dependencies first, ties broken by definition order. Exports are
	// merged in this order, so a command's values replace those of the commands it depends on.
	// It is set by Validate.
	order []int
}

// Validate checks the ids and dependencies of the children: ids must be unique, every
// dependency must name a sibling, and there must be no cycles. It must be called after
// Commands is set and before Run; Run calls it if it has not been called.
func (b *GraphBatch) Validate() error {
	index := make(map[string]int, len(b.Commands))

	for i, c := range b.Commands {
		id := idOf(c)
		if id == "" {
			continue
		}

		if j, ok := index[id]; ok {
			return fmt.Errorf("%w: %q is used by both %q and %q in graph %q",
				ErrDuplicateID, id, b.Commands[j].GetLabel(), c.GetLabel(), b.GetLabel())
		}

		index[id] = i
	}

	deps := make([][]int, len(b.Commands))

	for i, c := range b.Commands {
		for _, d := range dependsOnOf(c) {
			j, ok := index[d]
			if !ok {
				return fmt.Errorf("%w: %q depends on %q, which is not the id of a command in graph %q",
					ErrUnknownDependency, c.GetLabel(), d, b.GetLabel())
			}

			if !slices.Contains(deps[i], j) {
				deps[i] = append(deps[i], j)
			}
		}
	}

	if cycle := findCycle(deps); cycle != nil {
		names := make([]string, len(cycle))
		for k, n := range cycle {
			names[k] = idOf(b.Commands[n])
		}

		return fmt.Errorf("%w in graph %q: %s (each command depends on the next)",
			ErrDependencyCycle, b.GetLabel(), strings.Join(names, " → "))
	}

	b.deps = deps
	b.order = topoOrder(deps)
	b.ancestors = ancestorsOf(deps, b.order)

	return nil
}

// topoOrder returns the nodes dependencies first; among nodes that are ready at the same time,
// the lowest index comes first. The graph must have no cycles.
func topoOrder(deps [][]int) []int {
	pending := make([]int, len(deps))
	dependents := make([][]int, len(deps))

	for n, ds := range deps {
		pending[n] = len(ds)
		for _, d := range ds {
			dependents[d] = append(dependents[d], n)
		}
	}

	order := make([]int, 0, len(deps))
	done := make([]bool, len(deps))

	for len(order) < len(deps) {
		next := -1

		for n := range deps {
			if !done[n] && pending[n] == 0 {
				next = n

				break
			}
		}

		if next < 0 {
			break // a cycle; Validate reports it before this is called
		}

		done[next] = true
		order = append(order, next)

		for _, m := range dependents[next] {
			pending[m]--
		}
	}

	return order
}

// ancestorsOf returns, for each node, every node it depends on directly or transitively, in the
// given order. The graph must have no cycles.
func ancestorsOf(deps [][]int, order []int) [][]int {
	out := make([][]int, len(deps))
	seen := make([]bool, len(deps))

	var visit func(n int) []int

	visit = func(n int) []int {
		if seen[n] {
			return out[n]
		}

		seen[n] = true

		set := map[int]struct{}{}

		for _, d := range deps[n] {
			set[d] = struct{}{}

			for _, a := range visit(d) {
				set[a] = struct{}{}
			}
		}

		anc := make([]int, 0, len(set))
		for _, o := range order {
			if _, ok := set[o]; ok {
				anc = append(anc, o)
			}
		}

		out[n] = anc

		return out[n]
	}

	for n := range deps {
		visit(n)
	}

	return out
}

// findCycle returns the nodes of a cycle in the graph, with the first node repeated at the end,
// or nil if there is none. deps[i] lists the nodes that node i depends on.
func findCycle(deps [][]int) []int {
	const (
		white = iota
		grey
		black
	)

	colour := make([]int, len(deps))
	path := make([]int, 0, len(deps))

	var visit func(n int) []int

	visit = func(n int) []int {
		colour[n] = grey
		path = append(path, n)

		for _, d := range deps[n] {
			switch colour[d] {
			case grey:
				start := slices.Index(path, d)

				return append(slices.Clone(path[start:]), d)
			case white:
				if c := visit(d); c != nil {
					return c
				}
			}
		}

		path = path[:len(path)-1]
		colour[n] = black

		return nil
	}

	for n := range deps {
		if colour[n] == white {
			if c := visit(n); c != nil {
				return c
			}
		}
	}

	return nil
}

func idOf(r Runnable) string {
	if i, ok := r.(identified); ok {
		return i.GetID()
	}

	return ""
}

func dependsOnOf(r Runnable) []string {
	if i, ok := r.(identified); ok {
		return i.GetDependsOn()
	}

	return nil
}

// Run implements the Runnable interface for GraphBatch.
func (b *GraphBatch) Run(ctx context.Context) Results {
	ctx = ensureRunOptions(ctx)
	start := time.Now()

	label := FullLabel(b)
	logger := ctxlog.Logger(ctx).
		With("label", label).
		With("runnableType", "GraphBatch")

	if b.deps == nil || b.ancestors == nil || b.order == nil {
		if err := b.Validate(); err != nil {
			res := Results{&Result{
				Label:    b.Label,
				ExitCode: -1,
				Error:    err,
				Status:   ResultStatusError,
				Cwd:      b.GetCwd(),
				Type:     b.GetType(),
			}}
			res[0].markTimes(start)

			reportStartedAt(b.GetProgressReporter(), b.Label, b.GetType(), start)
			ReportExecutionComplete(ctx, b.GetProgressReporter(), b.Label, res, "", err.Error())

			return res
		}
	}

	ctx, cancelTimeout, ownTimeout := withTimeout(ctx, b.Timeout)
	defer cancelTimeout()

	// Services started in this batch run until it ends.
	ctx, services := withServiceScope(ctx)
	defer services.stopAll(ctx)

	failFast := runOptionsFrom(ctx).FailFast
	if b.FailFast != nil {
		failFast = *b.FailFast
	}

	// Cancelled with ErrFailFast when fail-fast is on and a child fails.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	if rep := b.GetProgressReporter(); rep != nil {
		ReportBatchStarted(rep, b.Label, "graph", b.GetType())
	}

	PropagateReporterToChildren(b.GetProgressReporter(), b.Label, b.Commands)

	for _, cmd := range b.Commands {
		cmd.InheritEnv(b.Env)

		logger.Debug("setting environment for child commands",
			"commandLabel", cmd.GetLabel(),
			"env", runOptionsFrom(ctx).maskEnv(b.Env))
	}

	var sem chan struct{}
	if b.MaxParallel > 0 {
		sem = make(chan struct{}, b.MaxParallel)
	}

	// Results are stored by index so they keep the order of the definition.
	// childResults[i] is written before done[i] is closed, and read only after it is closed.
	childResults := make([]Results, len(b.Commands))
	done := make([]chan struct{}, len(b.Commands))

	for i := range done {
		done[i] = make(chan struct{})
	}

	wg := &sync.WaitGroup{}

	for i, cmd := range b.Commands {
		wg.Add(1)

		go func(i int, c Runnable) {
			defer wg.Done()
			defer close(done[i])

			// onFinish runs while the child still holds its max_parallel slot, so with fail-fast
			// no queued sibling can take the slot and start before the batch is cancelled.
			onFinish := func(r Results) {
				// Record the outcome before the slot is released, so the next command to take it
				// sees this one in success() and failure().
				recordOutcome(ctx, r)

				if failFast && r.HasError() {
					logger.Debug("child failed, cancelling remaining children (fail_fast)", "child", c.GetLabel())
					cancel(ErrFailFast)
				}
			}

			childResults[i] = b.runChild(ctx, c, i, done, childResults, sem, onFinish, logger)
			recordOutcome(ctx, childResults[i])
		}(i, cmd)
	}

	wg.Wait()

	children := slices.Concat(childResults...)

	// Stop the services first: one that exited on its own fails the batch.
	services.stopAll(ctx)

	status, err := batchOutcome(ctx, children, ownTimeout)

	res := Results{&Result{
		Label:    b.Label,
		Children: children,
		Status:   status,
		Error:    err,
		Cwd:      b.GetCwd(),
		Type:     b.GetType(),
	}}
	if status != ResultStatusSuccess {
		res[0].ExitCode = -1
	}

	ordered := make([]Results, len(b.order))
	for k, n := range b.order {
		ordered[k] = childResults[n]
	}

	res[0].exports = mergeChildExports(ordered)

	res[0].markTimes(start)

	if rep := b.GetProgressReporter(); rep != nil {
		ReportExecutionComplete(ctx, rep, b.Label, res,
			"Graph batch completed successfully",
			"Graph batch failed")
	}

	return res
}

// runChild waits for the child's dependencies, decides whether it should run, and runs it.
func (b *GraphBatch) runChild(
	ctx context.Context,
	c Runnable,
	i int,
	done []chan struct{},
	childResults []Results,
	sem chan struct{},
	onFinish func(Results),
	logger *slog.Logger,
) Results {
	deps := b.deps[i]

	for _, d := range deps {
		select {
		case <-done[d]:
		case <-ctx.Done():
		case <-signalbroker.Interrupted(ctx):
		}
	}

	if reason := notStartedReason(ctx); reason != nil {
		return b.notStarted(ctx, c, reason)
	}

	// Take a max_parallel slot before deciding whether to run, so a status function in the if
	// expression sees the outcome of every command that ran before the slot was free.
	if sem != nil {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-ctx.Done():
		case <-signalbroker.Interrupted(ctx):
		}

		if reason := notStartedReason(ctx); reason != nil {
			return b.notStarted(ctx, c, reason)
		}
	}

	prev := dependencyStatus(childResults, deps)

	// The child sees what its dependencies, and theirs, exported: never what a command it does not
	// depend on exported, even one that has finished.
	ancestorExports := make([]*Exports, 0, len(b.ancestors[i]))
	for _, a := range b.ancestors[i] {
		ancestorExports = append(ancestorExports, exportsOf(childResults[a]))
	}

	ctx = withScope(ctx, scopeFrom(ctx).With(mergeExports(ancestorExports...)))

	if r := checkRun(ctx, c, prev, true, "Command skipped because of the result of its dependencies"); r != nil {
		// An if expression that could not be evaluated is a failure, so fail-fast applies.
		res := Results{r}
		onFinish(res)

		return res
	}

	logger.Debug("dependencies finished, starting child", "child", c.GetLabel())

	r := c.Run(ctx)
	onFinish(r)

	return r
}

// notStarted builds and reports the result of a child that was stopped before it started.
func (b *GraphBatch) notStarted(ctx context.Context, c Runnable, reason error) Results {
	r := stoppedResultFor(c, statusForStopCause(reason), reason)
	ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{r},
		"", "Command stopped before it started")

	return Results{r}
}

// dependencyStatus combines the results of the given children into the status a dependent
// command's RunsOnCondition is checked against, as if they were the previous command of a serial batch:
//   - the most severe non-success result, if any dependency did not succeed;
//   - otherwise the first successful dependency, in depends_on order, that carries an error
//     (an intentional skip from skip_exit_codes), so its dependents are skipped as they would be in a serial batch;
//   - otherwise the first dependency, keeping its exit code (which success_exit_codes may allow to be nonzero);
//   - success with exit code 0 when there are no dependencies.
func dependencyStatus(childResults []Results, deps []int) CommandStatus {
	var worst, firstWithErr, first *Result

	for _, d := range deps {
		if len(childResults[d]) == 0 {
			continue
		}

		r := childResults[d][0]

		// A dependency that skipped itself counts as a success, so its dependents run.
		if r.Status == ResultStatusSkipped && errors.Is(r.Error, ErrSelfSkipped) {
			r = &Result{Status: ResultStatusSuccess}
		}

		if first == nil {
			first = r
		}

		if r.Status == ResultStatusSuccess {
			if firstWithErr == nil && r.Error != nil {
				firstWithErr = r
			}

			continue
		}

		if worst == nil || statusSeverity[r.Status] > statusSeverity[worst.Status] {
			worst = r
		}
	}

	pick := worst
	if pick == nil {
		pick = firstWithErr
	}

	if pick == nil {
		pick = first
	}

	if pick == nil {
		return CommandStatus{State: ResultStatusSuccess}
	}

	return CommandStatus{State: pick.Status, ExitCode: pick.ExitCode, Err: pick.Error}
}

// SetProgressReporter sets the progress reporter. It is passed to the children in Run.
func (b *GraphBatch) SetProgressReporter(reporter progress.Reporter) {
	b.BaseCommand.SetProgressReporter(reporter)
}

// GetType returns the type of the runnable.
func (b *GraphBatch) GetType() string {
	return GraphBatchType
}
