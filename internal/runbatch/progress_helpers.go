// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

// generatedIDPrefix starts the node IDs made for runnables that were not built from a plan.
// Plan node IDs never start with it.
const generatedIDPrefix = "~"

// lastGeneratedID numbers the node IDs made for runnables that were not built from a plan.
var lastGeneratedID atomic.Uint64

// foreignIdentity is the node ID and label path of a runnable that does not embed *BaseCommand.
type foreignIdentity struct {
	id   string
	path []string
}

// foreignIdentities holds the identities given to runnables that do not embed *BaseCommand, which
// have nowhere to keep their own. Such runnables are rare (tests, mostly), so the map stays small.
var foreignIdentities sync.Map // Runnable -> foreignIdentity

// newGeneratedID returns a node ID not used before in this process.
func newGeneratedID() string {
	return generatedIDPrefix + strconv.FormatUint(lastGeneratedID.Add(1), 10)
}

// identity returns the node ID and label path of r. A runnable that was not built from a plan,
// and is not in a batch that gave it an ID (see prepareChildren), gets a generated ID.
func identity(r Runnable) (id string, path []string) {
	b := baseOf(r)
	if b == nil {
		if !reflect.ValueOf(r).Comparable() {
			// Cannot be a map key; such a runnable is a value, not one node, so a fresh ID will do.
			return newGeneratedID(), []string{r.GetLabel()}
		}

		v, _ := foreignIdentities.LoadOrStore(r, foreignIdentity{id: newGeneratedID(), path: []string{r.GetLabel()}})
		fi, _ := v.(foreignIdentity)

		return fi.id, fi.path
	}

	b.reporterMu.Lock()
	if b.NodeID == "" {
		b.NodeID = newGeneratedID()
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
		} else if reflect.ValueOf(c).Comparable() {
			foreignIdentities.LoadOrStore(c, foreignIdentity{
				id:   pid + "/" + strconv.Itoa(i),
				path: append(slices.Clone(ppath), c.GetLabel()),
			})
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
		Label:        r.GetLabel(),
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
	setResult(&e, res)
	e.Status = ResultStatusSkipped.String()
	e.Reason = reason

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
		setResult(&e, results[0])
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

// setResult copies the result's own fields, without its children, into a skipped or finished event,
// so the results can be built from the events (see ResultFromEvent).
func setResult(e *progress.Event, res *Result) {
	e.Label = res.Label
	e.Status = res.Status.String()
	e.ExitCode = res.ExitCode
	e.Err = res.Error
	e.Duration = res.Duration
	e.Cwd = res.Cwd
	e.Stdout = string(res.StdOut)
	e.Stderr = string(res.StdErr)
	e.Truncated = res.Truncated
	e.LogFile = res.LogFile
	e.NewCwd = res.newCwd
	e.Outputs = maps.Clone(res.Outputs)
	e.StartedAt = res.StartedAt
	e.FinishedAt = res.FinishedAt
}

// ResultFromEvent returns the result that a skipped or finished event reports, without children:
// the result the node's Run returned, as far as it is shown or written. What a node exports to the
// commands after it is not in its events, since only the run itself uses it.
func ResultFromEvent(e progress.Event) *Result {
	r := &Result{
		Label:      e.Label,
		ExitCode:   e.ExitCode,
		Error:      e.Err,
		Status:     parseResultStatus(e.Status),
		StdOut:     bytesOrNil(e.Stdout),
		StdErr:     bytesOrNil(e.Stderr),
		newCwd:     e.NewCwd,
		Outputs:    maps.Clone(e.Outputs),
		Cwd:        e.Cwd,
		Type:       e.RunnableType,
		LogFile:    e.LogFile,
		Truncated:  e.Truncated,
		StartedAt:  e.StartedAt,
		FinishedAt: e.FinishedAt,
		Duration:   e.Duration,
	}

	return r
}

// parseResultStatus returns the status whose String is s, or ResultStatusUnknown.
func parseResultStatus(s string) ResultStatus {
	for st := range statusSeverity {
		if st.String() == s {
			return st
		}
	}

	return ResultStatusUnknown
}

// bytesOrNil returns s as bytes, or nil when it is empty, as a result holds no output.
func bytesOrNil(s string) []byte {
	if s == "" {
		return nil
	}

	return []byte(s)
}

// outputEvents reports a command's output as KindOutput events while it runs, one ChunkWriter per
// stream, so stdout and stderr keep their own partial lines. A nil *outputEvents reports nothing.
type outputEvents struct {
	stdout, stderr *outputpipe.ChunkWriter
}

// newOutputEvents returns the output reporting for r, or nil when r has no reporter.
// Give its sinks to the output pipelines, which mask the output before it reaches them.
func newOutputEvents(r Runnable) *outputEvents {
	rep := r.GetProgressReporter()
	if rep == nil {
		return nil
	}

	chunks := func(stream progress.Stream) *outputpipe.ChunkWriter {
		return outputpipe.NewChunkWriter(func(chunk string) {
			e := newEvent(r, progress.KindOutput, time.Now())
			e.Stream = stream
			e.Chunk = chunk

			rep.Report(e)
		})
	}

	return &outputEvents{stdout: chunks(progress.Stdout), stderr: chunks(progress.Stderr)}
}

// sink returns the writer for a stream, or nil (which outputpipe.New skips) when o is nil.
func (o *outputEvents) sink(stream progress.Stream) io.Writer {
	switch {
	case o == nil:
		return nil
	case stream == progress.Stderr:
		return o.stderr
	default:
		return o.stdout
	}
}

// close reports the output still held back. Call it once both streams have ended and before the
// command's finished event, so no output is reported after it; later writes are dropped.
func (o *outputEvents) close() {
	if o == nil {
		return
	}

	_ = o.stdout.Close()
	_ = o.stderr.Close()
}
