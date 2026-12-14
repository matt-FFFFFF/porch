// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package eventstore

import (
	"errors"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// ErrNotFinished is the error of a node that started but had not finished when the results were
// built, for example because porch stopped waiting for it.
var ErrNotFinished = errors.New("did not finish")

// Results builds the results of the run of the plan from the store's events, see Results.
func (s *Store) Results(p *plan.Plan) runbatch.Results {
	return Results(p, s.Events())
}

// Results builds the results of a run of the plan from its events, in the shape the plan's Run
// returns them: one result for the root, and under each batch a result for each of its children
// that started or was skipped, in the plan's order. A foreach has a result for each of its items,
// as its KindExpanded event lists them. A node that started, or has children that did, but has
// not finished, for example because the TUI returned while it ran, has a result that says it did
// not finish. It returns nil if no node started.
func Results(p *plan.Plan, events []progress.Event) runbatch.Results {
	root, ok := p.Node(p.Root)
	if !ok {
		return nil
	}

	pr := projection{
		plan:    p,
		final:   make(map[string]progress.Event),
		started: make(map[string]progress.Event),
		items:   make(map[string][]progress.Item),
	}

	for _, e := range events {
		switch e.Kind {
		case progress.KindSkipped, progress.KindFinished:
			// A service reports again when it stops after it was ready; the last event wins.
			pr.final[e.NodeID] = e
		case progress.KindExpanded:
			pr.items[e.NodeID] = e.Items
		case progress.KindStarted:
			pr.started[e.NodeID] = e
		case progress.KindReady:
			// A ready service is still running; its ready event knows its working directory.
			s, ok := pr.started[e.NodeID]
			if !ok {
				s = e
			}

			s.Cwd = e.Cwd
			pr.started[e.NodeID] = s
		case progress.KindOutput:
		}
	}

	res := pr.node(root, p.Root)
	if res == nil {
		return nil
	}

	return runbatch.Results{res}
}

// projection builds results from the final events of the nodes of a run.
type projection struct {
	plan *plan.Plan
	// final is the skipped or finished event of each node, by node ID.
	final map[string]progress.Event
	// started is the started event of each node that started, by node ID.
	started map[string]progress.Event
	// items are the nodes each foreach made at run time, by the foreach's node ID.
	items map[string][]progress.Item
}

// node returns the result of the plan node n, which ran with the node ID id: the plan's ID, or one
// made at run time under a foreach item. It returns nil if neither the node nor anything under it
// started or was skipped.
func (pr *projection) node(n plan.Node, id string) *runbatch.Result {
	var children runbatch.Results

	if items, ok := pr.items[id]; ok {
		// A foreach runs its commands once per item, in a batch of their own.
		for _, it := range items {
			if r := pr.result(it.NodeID, it.Label, pr.children(n, it.NodeID)); r != nil {
				children = append(children, r)
			}
		}
	} else {
		children = pr.children(n, id)
	}

	return pr.result(id, n.Label, children)
}

// children returns the results of the plan children of n, under the node ID parent: n's own, or
// that of a foreach item when n is the foreach.
func (pr *projection) children(n plan.Node, parent string) runbatch.Results {
	var out runbatch.Results

	for _, c := range pr.plan.Children(n.ID) {
		if r := pr.node(c, RuntimeID(n.ID, parent, c.ID)); r != nil {
			out = append(out, r)
		}
	}

	return out
}

// result returns the result of the node with the given ID and children, from its final event.
// label is the node's label for when it did not start, as its result would have it.
// A node with no final event did not finish: it has a result if it started or a child has one,
// and none if it never started.
func (pr *projection) result(id, label string, children runbatch.Results) *runbatch.Result {
	e, ok := pr.final[id]
	if !ok {
		s, started := pr.started[id]
		if !started && len(children) == 0 {
			return nil
		}

		if started {
			label = s.Label
		}

		return &runbatch.Result{
			Label:     label,
			ExitCode:  -1,
			Error:     ErrNotFinished,
			Status:    runbatch.ResultStatusCancelled,
			Children:  children,
			Type:      s.RunnableType,
			Cwd:       s.Cwd,
			StartedAt: s.Time,
		}
	}

	r := runbatch.ResultFromEvent(e)
	r.Children = children

	return r
}

// RuntimeID returns the node ID that the plan node childID ran with, when its parent, the plan node
// parentID, ran with the node ID parent. Under a foreach item the IDs are made at run time: the
// item's ID replaces the foreach's at the start (see runbatch's rebase). The IDs of the root's
// children have no prefix, so under a root foreach the item's ID is put in front of them.
func RuntimeID(parentID, parent, childID string) string {
	if parent == parentID {
		return childID
	}

	return parent + "/" + strings.TrimPrefix(childID, parentID+"/")
}
