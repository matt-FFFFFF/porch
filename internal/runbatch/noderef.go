// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// nodeReporter sets the node ID of the events a command reports about itself.
// Events that already carry a node ID come from a command further down and pass through as they are.
type nodeReporter struct {
	parent progress.Reporter
	id     string
}

// Report implements progress.Reporter.
func (n *nodeReporter) Report(event progress.Event) {
	if event.NodeID == "" {
		event.NodeID = n.id
	}

	n.parent.Report(event)
}

// Close implements progress.Reporter. It does not close the parent, which other commands share.
func (n *nodeReporter) Close() {}

// TraceContext implements progress.TraceContextProvider by asking the parent.
func (n *nodeReporter) TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	return progress.TraceContextFor(n.parent, path, nodeIDs)
}

// based is implemented by every runnable that embeds *BaseCommand.
type based interface {
	base() *BaseCommand
}

// baseOf returns the BaseCommand of r, or nil.
func baseOf(r Runnable) *BaseCommand {
	if b, ok := r.(based); ok {
		return b.base()
	}

	return nil
}

// NodeIDOf returns the node ID of r, or "" if it has none.
func NodeIDOf(r Runnable) string {
	if b := baseOf(r); b != nil {
		return b.NodeID
	}

	return ""
}

// labelPathOf returns the labels from the root of the run down to r.
func labelPathOf(r Runnable) []string {
	if b := baseOf(r); b != nil {
		return b.GetLabelPath()
	}

	return []string{r.GetLabel()}
}

type cwdKey struct{}

// withCwd returns a context in which the children of a batch resolve their working directory against dir.
func withCwd(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, cwdKey{}, dir)
}

// cwdFor returns the working directory r runs in: its own working directory resolved against the
// one its batch runs in, as carried by the context, or the working directory resolved when the
// plan was made when there is none in the context.
func cwdFor(ctx context.Context, r Runnable) string {
	dir, ok := ctx.Value(cwdKey{}).(string)
	b := baseOf(r)

	if !ok || b == nil {
		return r.GetCwd()
	}

	switch rel := b.cwdRel; {
	case rel == "":
		return dir
	case filepath.IsAbs(rel):
		return rel
	default:
		return filepath.Join(dir, rel)
	}
}

// CwdFor returns the working directory r runs in, for runnables outside this package: see cwdFor.
func CwdFor(ctx context.Context, r Runnable) string {
	return cwdFor(ctx, r)
}

// SetLabelPaths sets the label path of every runnable in the tree under root from the tree,
// for runnables that were not built from a plan.
func SetLabelPaths(root Runnable) {
	setLabelPaths(root, nil)
}

func setLabelPaths(r Runnable, parent []string) {
	path := append(slices.Clone(parent), r.GetLabel())

	if b := baseOf(r); b != nil {
		b.LabelPath = path
	}

	for _, c := range childrenOf(r) {
		setLabelPaths(c, path)
	}
}

// childrenOf returns the children of a batch or foreach, or nil.
func childrenOf(r Runnable) []Runnable {
	switch b := r.(type) {
	case *SerialBatch:
		return b.Commands
	case *ParallelBatch:
		return b.Commands
	case *GraphBatch:
		return b.Commands
	case *ForEachCommand:
		return b.Commands
	}

	return nil
}

// rebase gives the runnables in the tree under r, copies made for a foreach item, their run-time
// node IDs and label paths: the foreach's ID oldID becomes newID, and its label path oldPath becomes
// newPath. parent is the new label path of r's batch, used for runnables not built from a plan.
func rebase(r Runnable, oldID, newID string, oldPath, newPath, parent []string) {
	path := append(slices.Clone(parent), r.GetLabel())

	if b := baseOf(r); b != nil {
		switch {
		case b.NodeID != "" && strings.HasPrefix(b.NodeID, oldID+"/"):
			b.NodeID = newID + "/" + strings.TrimPrefix(b.NodeID, oldID+"/")
		case b.NodeID != "":
			b.NodeID = newID + "/" + b.NodeID
		}

		if len(b.LabelPath) > len(oldPath) && slices.Equal(b.LabelPath[:len(oldPath)], oldPath) {
			path = slices.Concat(newPath, b.LabelPath[len(oldPath):])
		}

		b.LabelPath = path
	}

	for _, c := range childrenOf(r) {
		rebase(c, oldID, newID, oldPath, newPath, path)
	}
}
