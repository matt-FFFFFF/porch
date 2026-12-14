// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/matt-FFFFFF/porch/internal/eventstore"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// Status is the state of a node in the TUI.
type Status int

const (
	// StatusPending means the node has not started.
	StatusPending Status = iota
	// StatusRunning means the node is running.
	StatusRunning
	// StatusSuccess means the node finished successfully.
	StatusSuccess
	// StatusFailed means the node failed or timed out.
	StatusFailed
	// StatusSkipped means the node was skipped.
	StatusSkipped
	// StatusCancelled means porch stopped the node, or cancelled it before it started.
	StatusCancelled
)

// String returns the name of the status.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusRunning:
		return "running"
	case StatusSuccess:
		return "success"
	case StatusFailed:
		return "failed"
	case StatusSkipped:
		return "skipped"
	case StatusCancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// done reports whether the status is final.
func (s Status) done() bool {
	return s != StatusPending && s != StatusRunning
}

// maxPartialLine bounds the unfinished line a node keeps per stream, so a stream that never ends a
// line does not grow memory without limit. Only the end of such a line is kept.
const maxPartialLine = 4096

// Node is a command or batch of the run, as the TUI shows it.
type Node struct {
	// ID is the node ID the node runs with: the plan's, or one made at run time under a foreach item.
	ID string
	// PlanID is the ID of the plan node this node runs, which differs from ID under a foreach item.
	PlanID string
	// Label is the label shown for the node.
	Label string
	// Type is the plan's command type, e.g. "shell".
	Type string
	// Parent is the ID of the node's batch, empty for the root.
	Parent string
	// Children are the IDs of the nodes in the batch, in plan order.
	Children []string
	// Needs are the IDs of the nodes that finish before this one starts.
	Needs []string
	// Status is the state of the node.
	Status Status
	// Ready is true once a service is ready. It keeps running until it stops.
	Ready bool
	// Started and Finished are when the node started and finished, zero until then.
	Started, Finished time.Time
	// Message explains a final status: the skip reason, or the error or first line of stderr of a
	// failure. It is empty for a success.
	Message string
	// LastLine is the last line of output with text in it.
	LastLine string
	// Template is true for the commands a foreach runs once per item, until it expands.
	Template bool
	// Batch is true for a batch, a foreach or a foreach item, which hold commands; it is not one.
	Batch bool
	// Cwd, ExitCode and Stderr are the working directory, exit code and the stderr the result kept
	// (its start and end when it was long) from the node's finished event, for the failure summary.
	Cwd      string
	ExitCode int
	Stderr   string

	// partial is the unfinished last line of each stream, by progress.Stream.
	partial [2]string
}

// Leaf reports whether the node is a command rather than a batch.
func (n *Node) Leaf() bool {
	return !n.Batch
}

// isBatchType reports whether the plan's command type holds other commands.
func isBatchType(typ string) bool {
	switch typ {
	case plan.TypeSerial, plan.TypeParallel, plan.TypeGraph, plan.TypeForEachDirectory:
		return true
	default:
		return false
	}
}

// State is what the TUI knows about a run: the whole plan from the start, updated by the run's
// events. It is plain data; only Apply changes it, and the Bubble Tea model owns it.
type State struct {
	// Root is the ID of the root node.
	Root string
	// Started is when the run started.
	Started time.Time
	// Finished is when the run finished, zero until it has.
	Finished time.Time

	plan  *plan.Plan
	nodes map[string]*Node
}

// NewState returns the state of a run of the plan that started at start, with every node pending.
// The commands under a foreach are shown once, as templates, until it lists its items.
func NewState(p *plan.Plan, start time.Time) *State {
	s := &State{Root: p.Root, Started: start, plan: p, nodes: make(map[string]*Node, len(p.Nodes))}

	root, ok := p.Node(p.Root)
	if !ok {
		return s
	}

	s.add(root, root.ID, "", root.ID, root.ID, false)

	return s
}

// add adds the plan node n, and the nodes under it, with the node ID id under the parent. A plan
// node under a foreach item runs with a node ID made at run time: planParent is the ID of the plan
// node of the batch it is in, and runParent the ID that batch runs with. template is true under a
// foreach that has not expanded.
func (s *State) add(n plan.Node, id, parent, planParent, runParent string, template bool) {
	node := &Node{
		ID:       id,
		PlanID:   n.ID,
		Label:    n.EffectiveLabel(),
		Type:     n.Type,
		Parent:   parent,
		Template: template,
		Batch:    isBatchType(n.Type) || len(n.Children) > 0,
	}

	for _, need := range n.Needs {
		node.Needs = append(node.Needs, eventstore.RuntimeID(planParent, runParent, need))
	}

	s.nodes[id] = node

	for _, c := range s.plan.Children(n.ID) {
		cid := eventstore.RuntimeID(n.ID, id, c.ID)
		node.Children = append(node.Children, cid)
		s.add(c, cid, id, n.ID, id, template || n.Type == plan.TypeForEachDirectory)
	}
}

// Node returns the node with the given ID.
func (s *State) Node(id string) (*Node, bool) {
	n, ok := s.nodes[id]

	return n, ok
}

// Walk calls fn for every node under the root, depth first in plan order, with its depth (1 for
// the root's children) and whether it is the last in its batch. The root itself is not visited.
func (s *State) Walk(fn func(n *Node, depth int, last bool)) {
	root, ok := s.nodes[s.Root]
	if !ok {
		return
	}

	var walk func(n *Node, depth int)

	walk = func(n *Node, depth int) {
		for i, id := range n.Children {
			c, ok := s.nodes[id]
			if !ok {
				continue
			}

			fn(c, depth, i == len(n.Children)-1)
			walk(c, depth+1)
		}
	}

	walk(root, 1)
}

// Apply updates the state with an event of the run.
func (s *State) Apply(e progress.Event) {
	if e.Kind == progress.KindExpanded {
		s.expand(e)

		return
	}

	n := s.node(e)

	switch e.Kind {
	case progress.KindStarted:
		n.Status = StatusRunning
		n.Started = e.Time
	case progress.KindReady:
		n.Ready = true
	case progress.KindOutput:
		n.appendOutput(e.Stream, e.Chunk)
	case progress.KindSkipped:
		n.Status = StatusSkipped
		n.Message = e.Reason
		n.Finished = e.Time

		s.settle(n, e.Reason)
	case progress.KindFinished:
		n.finish(e)
		s.settle(n, notRun)
	case progress.KindExpanded:
	}

	if len(e.LabelPath) > 0 {
		// Labels can hold values masked after the plan was made, even while a command runs (with
		// ::add-mask::): the event's are masked.
		s.relabel(n, e.LabelPath)
	}

	if e.NodeID == s.Root && (e.Kind == progress.KindFinished || e.Kind == progress.KindSkipped) {
		s.Finished = e.Time
	}
}

// node returns the node of the event, adding it under its batch if the plan does not have it, as
// for a command that was not built from the plan.
func (s *State) node(e progress.Event) *Node {
	if n, ok := s.nodes[e.NodeID]; ok {
		return n
	}

	parent := s.Root
	if i := strings.LastIndex(e.NodeID, "/"); i >= 0 {
		if _, ok := s.nodes[e.NodeID[:i]]; ok {
			parent = e.NodeID[:i]
		}
	}

	label := plan.DefaultLabel
	if len(e.LabelPath) > 0 {
		label = e.LabelPath[len(e.LabelPath)-1]
	}

	n := &Node{ID: e.NodeID, PlanID: e.NodeID, Label: label, Parent: parent}
	s.nodes[n.ID] = n

	if p, ok := s.nodes[parent]; ok {
		p.Children = append(p.Children, n.ID)
	}

	return n
}

// relabel sets the labels of the node and of the batches above it from a label path.
func (s *State) relabel(n *Node, path []string) {
	for i := len(path) - 1; i >= 0 && n != nil && n.ID != s.Root; i-- {
		n.Label = path[i]
		n = s.nodes[n.Parent]
	}
}

// expand replaces the template children of a foreach with one batch per item, each holding a copy
// of the templates with the node IDs the item runs them with.
func (s *State) expand(e progress.Event) {
	f, ok := s.nodes[e.NodeID]
	if !ok {
		return
	}

	for _, id := range f.Children {
		s.remove(id)
	}

	f.Children = nil

	pn, ok := s.plan.Node(f.PlanID)
	if !ok {
		return
	}

	for _, it := range e.Items {
		item := &Node{ID: it.NodeID, PlanID: f.PlanID, Label: it.Label, Type: "item", Parent: f.ID, Batch: true}
		s.nodes[item.ID] = item
		f.Children = append(f.Children, item.ID)

		for _, c := range s.plan.Children(pn.ID) {
			cid := eventstore.RuntimeID(pn.ID, it.NodeID, c.ID)
			item.Children = append(item.Children, cid)
			s.add(c, cid, item.ID, pn.ID, it.NodeID, false)
		}
	}
}

// notRun is the message of a command that did not run because its batch ended without it.
const notRun = "not run"

// settle marks the pending nodes under a batch that has ended as skipped, with the given reason: a
// batch that is skipped, or a foreach that cannot list its items, reports nothing for them.
func (s *State) settle(n *Node, reason string) {
	for _, id := range n.Children {
		c, ok := s.nodes[id]
		if !ok {
			continue
		}

		if c.Status == StatusPending {
			c.Status = StatusSkipped
			c.Message = reason
		}

		s.settle(c, reason)
	}
}

// remove deletes the node and the nodes under it.
func (s *State) remove(id string) {
	n, ok := s.nodes[id]
	if !ok {
		return
	}

	for _, c := range n.Children {
		s.remove(c)
	}

	delete(s.nodes, id)
}

// finish records a node's finished event.
func (n *Node) finish(e progress.Event) {
	n.Finished = e.Time
	n.Message = ""
	n.Cwd, n.ExitCode, n.Stderr = e.Cwd, e.ExitCode, e.Stderr

	switch e.Status {
	case runbatch.ResultStatusSuccess.String(), runbatch.ResultStatusWarning.String():
		n.Status = StatusSuccess
	case runbatch.ResultStatusCancelled.String():
		n.Status = StatusCancelled
	case runbatch.ResultStatusSkipped.String():
		n.Status = StatusSkipped
	default:
		// An error, a timeout, or a status the TUI does not know, which is not a success.
		n.Status = StatusFailed
	}

	if n.Started.IsZero() && e.Duration > 0 {
		n.Started = e.Time.Add(-e.Duration)
	}

	if n.Status == StatusSuccess {
		return
	}

	// Prefer the command's own explanation on stderr over porch's error.
	switch {
	case e.Diagnostic != "":
		n.Message = e.Diagnostic
	case e.Err != nil:
		n.Message = e.Err.Error()
	case e.Reason != "":
		n.Message = e.Reason
	}
}

// appendOutput adds a chunk of a stream's output and keeps the last line with text in it. A chunk
// can end in the middle of a line that the next chunk continues, so the unfinished line is kept
// per stream and the next chunk of that stream is read after it.
func (n *Node) appendOutput(stream progress.Stream, chunk string) {
	if stream != progress.Stderr {
		stream = progress.Stdout
	}

	text := n.partial[stream] + chunk

	if line := lastNonEmptyLine(text); line != "" {
		n.LastLine = line
	}

	rest := text[strings.LastIndexByte(text, '\n')+1:]
	if len(rest) > maxPartialLine {
		rest = rest[len(rest)-maxPartialLine:]

		// Don't start the kept part in the middle of a character.
		for rest != "" && !utf8.RuneStart(rest[0]) {
			rest = rest[1:]
		}
	}

	n.partial[stream] = rest
}

// Counts are the numbers of commands (leaf nodes) of a run in each state.
type Counts struct {
	Total, Pending, Running, Success, Failed, Skipped, Cancelled int
}

// Done returns the number of commands that have finished or were skipped.
func (c Counts) Done() int {
	return c.Success + c.Failed + c.Skipped + c.Cancelled
}

// Counts returns how many commands are in each state. The commands under a foreach that has not
// expanded count once.
func (s *State) Counts() Counts {
	var c Counts

	s.Walk(func(n *Node, _ int, _ bool) {
		if !n.Leaf() {
			return
		}

		c.Total++

		switch n.Status {
		case StatusPending:
			c.Pending++
		case StatusRunning:
			c.Running++
		case StatusSuccess:
			c.Success++
		case StatusFailed:
			c.Failed++
		case StatusSkipped:
			c.Skipped++
		case StatusCancelled:
			c.Cancelled++
		}
	})

	return c
}

// Failed reports whether a command or batch failed or was cancelled. A batch can fail when none of
// its commands did, as a foreach does when it cannot list its items.
func (s *State) Failed() bool {
	root, ok := s.nodes[s.Root]
	failed := ok && (root.Status == StatusFailed || root.Status == StatusCancelled)

	s.Walk(func(n *Node, _ int, _ bool) {
		failed = failed || n.Status == StatusFailed || n.Status == StatusCancelled
	})

	return failed
}

// ETA estimates how long the run has left at now, from the time per finished command so far, and
// reports false until a command has finished, or once the run has.
func (s *State) ETA(now time.Time) (time.Duration, bool) {
	c := s.Counts()
	if c.Done() == 0 || !s.Finished.IsZero() || c.Done() >= c.Total {
		return 0, false
	}

	elapsed := now.Sub(s.Started)

	return time.Duration(float64(elapsed) * float64(c.Total-c.Done()) / float64(c.Done())), true
}

// WaitingOn returns the labels of the nodes a pending node waits for, which have not finished.
func (s *State) WaitingOn(n *Node) []string {
	if n.Status != StatusPending {
		return nil
	}

	var out []string

	for _, id := range n.Needs {
		// A ready service lets the commands that need it start, though it runs on.
		if need, ok := s.nodes[id]; ok && !need.Status.done() && !need.Ready {
			out = append(out, need.Label)
		}
	}

	return slices.Clip(out)
}
