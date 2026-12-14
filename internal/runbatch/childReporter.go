// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"sync/atomic"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// lastChildReporterID numbers the child reporters, so each gets its own node ID.
var lastChildReporterID atomic.Uint64

// ChildReporter creates a child progress reporter that prefixes command paths.
// This is used by progressive implementations to create nested progress reporting.
// Each child reporter has its own node ID, see progress.Event.NodeIDs. Give each child of a batch
// its own child reporter, so siblings with the same label can be told apart.
type ChildReporter struct {
	parent progress.Reporter
	prefix []string
	id     uint64
}

// NewChildReporter creates a new child reporter with the given path prefix.
func NewChildReporter(parent progress.Reporter, prefix []string) *ChildReporter {
	return &ChildReporter{
		parent: parent,
		prefix: prefix,
		id:     lastChildReporterID.Add(1),
	}
}

// Report implements ProgressReporter by correctly handling nested command paths.
func (cr *ChildReporter) Report(event progress.Event) {
	// If the event has a non-empty command path, it represents the relative path
	// from our context. We need to prepend our prefix to create the full path.
	switch n := len(event.CommandPath); {
	case n > 0:
		// Create new slice to avoid modifying the original event
		fullPath := make([]string, 0, len(cr.prefix)+n)
		fullPath = append(fullPath, cr.prefix...)
		fullPath = append(fullPath, event.CommandPath...)
		event.CommandPath = fullPath
		event.NodeIDs = cr.nodeIDs(event.NodeIDs)
	default:
		// If event has no path, use our prefix
		event.CommandPath = cr.prefix
	}

	cr.parent.Report(event)
}

// TraceContext implements progress.TraceContextProvider by adding the prefix to path and
// asking the parent.
func (cr *ChildReporter) TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	if len(path) == 0 {
		return "", ""
	}

	fullPath := make([]string, 0, len(cr.prefix)+len(path))
	fullPath = append(fullPath, cr.prefix...)
	fullPath = append(fullPath, path...)

	return progress.TraceContextFor(cr.parent, fullPath, cr.nodeIDs(nodeIDs))
}

// nodeIDs returns the node IDs of a path once the prefix is added: this reporter's ID names the
// first element of the path it was given. The prefix's own elements, but the first, which the
// parent names, have no ID.
func (cr *ChildReporter) nodeIDs(ids []uint64) []uint64 {
	n := max(len(cr.prefix)-1, 0)
	out := make([]uint64, n, n+1+len(ids))
	out = append(out, cr.id)

	return append(out, ids...)
}

// Close implements Reporter by delegating to the parent.
func (cr *ChildReporter) Close() {
	// Don't close the parent reporter as it might be used by other children
}

// TransparentReporter is a reporter that passes events through without modifying the command path.
// This is useful for intermediate commands that should not appear in the progress hierarchy,
// such as ForEachCommand which creates a batch internally.
type TransparentReporter struct {
	parent progress.Reporter
}

// NewTransparentReporter creates a new transparent reporter that passes events through
// to the parent without adding any command path prefixes.
func NewTransparentReporter(parent progress.Reporter) *TransparentReporter {
	return &TransparentReporter{
		parent: parent,
	}
}

// Report implements ProgressReporter by passing the event through unchanged.
func (tr *TransparentReporter) Report(event progress.Event) {
	tr.parent.Report(event)
}

// TraceContext implements progress.TraceContextProvider by asking the parent.
func (tr *TransparentReporter) TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	return progress.TraceContextFor(tr.parent, path, nodeIDs)
}

// Close implements Reporter by delegating to the parent.
func (tr *TransparentReporter) Close() {
	// Don't close the parent reporter as it might be used by other children
}
