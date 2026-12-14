// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

// generatedIDPrefix starts the node IDs made for runnables that were not built from a plan.
// Plan node IDs never start with it.
const generatedIDPrefix = "~"

// lastGeneratedID numbers the node IDs made for runnables that were not built from a plan.
var lastGeneratedID atomic.Uint64

// identity returns the node ID and label path of r. A runnable that was not built from a plan,
// and is not in a batch that gave it an ID (see prepareChildren), gets a generated ID.
func identity(r Runnable) (id string, path []string) {
	b := baseOf(r)
	if b == nil {
		return generatedIDPrefix + r.GetLabel(), []string{r.GetLabel()}
	}

	b.reporterMu.Lock()
	if b.NodeID == "" {
		b.NodeID = generatedIDPrefix + strconv.FormatUint(lastGeneratedID.Add(1), 10)
	}

	id = b.NodeID
	b.reporterMu.Unlock()

	return id, b.GetLabelPath()
}

// nodeIDOf returns the node ID of r, see identity.
func nodeIDOf(r Runnable) string {
	id, _ := identity(r)

	return id
}

// prepareChildren gives the children of a batch the batch's reporter, if it has one, and gives those
// that were not built from a plan a node ID and label path under the batch's.
func prepareChildren(parent Runnable, children []Runnable) {
	rep := parent.GetProgressReporter()
	pid, ppath := identity(parent)

	for i, c := range children {
		if b := baseOf(c); b != nil {
			b.reporterMu.Lock()
			if b.NodeID == "" {
				b.NodeID = pid + "/" + strconv.Itoa(i)
			}
			b.reporterMu.Unlock()

			if len(b.LabelPath) == 0 {
				b.LabelPath = append(slices.Clone(ppath), c.GetLabel())
			}
		}

		// A child given its own reporter keeps it when the batch has none.
		if rep != nil {
			c.SetProgressReporter(rep)
		}
	}
}

// newEvent returns an event of the given kind about r.
func newEvent(r Runnable, kind progress.Kind, t time.Time) progress.Event {
	id, path := identity(r)

	return progress.Event{
		Kind:         kind,
		NodeID:       id,
		LabelPath:    slices.Clone(path),
		RunnableType: r.GetType(),
		Time:         t,
	}
}

// reportStarted reports that r started now. It does nothing when r has no reporter.
func reportStarted(r Runnable) {
	reportStartedAt(r, time.Now())
}

// reportStartedAt reports that r started at the given time. It does nothing when r has no reporter.
func reportStartedAt(r Runnable, t time.Time) {
	rep := r.GetProgressReporter()
	if rep == nil {
		return
	}

	rep.Report(newEvent(r, progress.KindStarted, t))
}

// reportReady reports that the service r is ready. It does nothing when r has no reporter.
func reportReady(r Runnable, res *Result) {
	rep := r.GetProgressReporter()
	if rep == nil {
		return
	}

	e := newEvent(r, progress.KindReady, time.Now())
	e.Cwd = res.Cwd

	rep.Report(e)
}

// reportSkipped reports that r was skipped, with the result recorded for it and the reason.
// It does nothing when r has no reporter.
func reportSkipped(r Runnable, res *Result, reason string) {
	rep := r.GetProgressReporter()
	if rep == nil {
		return
	}

	e := newEvent(r, progress.KindSkipped, time.Now())
	e.Status = ResultStatusSkipped.String()
	e.Reason = reason
	e.Cwd = res.Cwd

	rep.Report(e)
}

// reportExpanded reports the nodes a foreach made, one per item. It does nothing when r has no reporter.
func reportExpanded(r Runnable, items []progress.Item) {
	rep := r.GetProgressReporter()
	if rep == nil {
		return
	}

	e := newEvent(r, progress.KindExpanded, time.Now())
	e.Items = items

	rep.Report(e)
}

// reportFinished reports that r finished, with its results: the first is r's own.
// A result that says r skipped itself is reported as skipped. It does nothing when r has no reporter.
func reportFinished(ctx context.Context, r Runnable, results Results) {
	rep := r.GetProgressReporter()
	if rep == nil {
		return
	}

	if len(results) > 0 && results[0].Status == ResultStatusSkipped {
		reason := "Skipped"
		if results[0].Error != nil {
			reason = results[0].Error.Error()
		}

		reportSkipped(r, results[0], reason)

		return
	}

	e := newEvent(r, progress.KindFinished, time.Now())

	if len(results) > 0 {
		own := results[0]
		e.Status = own.Status.String()
		e.ExitCode = own.ExitCode
		e.Err = own.Error
		e.Duration = own.Duration
		e.Cwd = own.Cwd
	}

	switch {
	case len(results) > 0 && results[0].Status == ResultStatusCancelled:
		e.ExitCode = -1
	case results.HasError():
		if len(results) == 0 {
			e.ExitCode = -1
			e.Err = ErrResultChildrenHasError
		}

		if len(results) == 0 || !results[0].Status.IsFailure() {
			// A child failed but the first result does not say so, or there is no result.
			e.Status = ResultStatusError.String()
		}

		if len(results) > 0 {
			// The first line of stderr usually says why a command failed; it is already masked.
			e.Diagnostic, _, _ = strings.Cut(string(results[0].StdErr), "\n")
		}

		ctxlog.Logger(ctx).Debug("reportFinished: reporting failed command",
			"nodeID", e.NodeID,
			"exitCode", e.ExitCode,
			"resultsLength", len(results))
	}

	rep.Report(e)
}
