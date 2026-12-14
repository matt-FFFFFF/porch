// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// Attribute keys of the command and batch spans.
const (
	attrLabel      = "porch.label"
	attrPath       = "porch.path"
	attrType       = "porch.type"
	attrNodeID     = "porch.node_id"
	attrStatus     = "porch.status"
	attrExitCode   = "porch.exit_code"
	attrCwd        = "porch.cwd"
	attrSkipReason = "porch.skip_reason"
	attrError      = "porch.error"
)

// Status strings, the same as the result statuses.
const (
	statusSuccess   = "success"
	statusError     = "error"
	statusTimedOut  = "timed-out"
	statusSkipped   = "skipped"
	statusCancelled = "cancelled"
)

// rootNodeID is the ID of the root node of a plan (see plan.RootID).
const rootNodeID = "."

var _ progress.Reporter = (*SpanReporter)(nil)

var _ progress.TraceContextProvider = (*SpanReporter)(nil)

// openSpan is a span that has started and not ended yet.
type openSpan struct {
	span trace.Span
	// ready is the event that reported a service ready. A service's span stays open until the
	// service finishes.
	ready *progress.Event
}

// SpanReporter is a progress.Reporter that makes a span for each command and batch:
// it starts the span when the started event arrives and ends it when the node finishes.
// A node skipped or finished without starting gets a span with no duration. A service's span
// lasts until the service stops, not just until it is ready.
// Spans are keyed by node ID. A span's parent is the span open for the closest ancestor node,
// or the root span of the run.
type SpanReporter struct {
	rootCtx context.Context //nolint:containedctx // the root span the command spans nest under
	tracer  trace.Tracer

	mu   sync.Mutex
	open map[string][]*openSpan
	// readyServices counts the ready services' spans open for each node ID, so ending a batch
	// only looks at those rather than every open span.
	readyServices map[string]int
	closed        bool
}

func newSpanReporter(rootCtx context.Context, tracer trace.Tracer) *SpanReporter {
	return &SpanReporter{
		rootCtx: rootCtx,
		tracer:  tracer,
		open:    make(map[string][]*openSpan),

		readyServices: make(map[string]int),
	}
}

// Report implements progress.Reporter.
func (r *SpanReporter) Report(event progress.Event) {
	if event.NodeID == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	switch event.Kind {
	case progress.KindStarted:
		r.startSpan(event)
	case progress.KindReady:
		r.markReady(event)
	case progress.KindFinished, progress.KindSkipped:
		r.endSpan(event)
	case progress.KindOutput, progress.KindExpanded:
	}
}

// TraceContext implements progress.TraceContextProvider with the span open for the node.
func (r *SpanReporter) TraceContext(nodeID string) (traceparent, tracestate string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	spans := r.open[nodeID]
	if len(spans) == 0 {
		return "", ""
	}

	carrier := propagation.MapCarrier{}
	ctx := trace.ContextWithSpan(context.Background(), spans[len(spans)-1].span)
	propagation.TraceContext{}.Inject(ctx, carrier)

	return carrier.Get("traceparent"), carrier.Get("tracestate")
}

// Close implements progress.Reporter. It ends the spans still open: services that were ready as
// successful, anything else as cancelled. Events reported afterwards are dropped.
func (r *SpanReporter) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	r.closed = true
	now := time.Now()

	for id, spans := range r.open {
		// End the innermost spans first.
		for _, entry := range slices.Backward(spans) {
			if entry.ready != nil {
				setOutcome(entry.span, *entry.ready)
			} else {
				entry.span.SetAttributes(attribute.String(attrStatus, statusCancelled))
			}

			entry.span.End(trace.WithTimestamp(now))
		}

		delete(r.open, id)
	}

	clear(r.readyServices)
}

func (r *SpanReporter) startSpan(event progress.Event) {
	span := r.newSpan(event)
	r.open[event.NodeID] = append(r.open[event.NodeID], &openSpan{span: span})
}

// markReady records that the service of the event is ready, keeping its span open.
func (r *SpanReporter) markReady(event progress.Event) {
	spans := r.open[event.NodeID]

	var entry *openSpan

	// The innermost span not ready yet.
	for _, s := range slices.Backward(spans) {
		if s.ready == nil {
			entry = s

			break
		}
	}

	if entry == nil {
		// Ready without starting: open a span for it now.
		entry = &openSpan{span: r.newSpan(event)}
		r.open[event.NodeID] = append(r.open[event.NodeID], entry)
	}

	ready := event
	entry.ready = &ready
	r.readyServices[event.NodeID]++

	refreshLabels(entry.span, event)

	entry.span.AddEvent("ready", trace.WithTimestamp(timestamp(event)))
}

func (r *SpanReporter) endSpan(event progress.Event) {
	ts := timestamp(event)

	entry := r.pop(event.NodeID)
	if entry == nil {
		// Finished without starting, for example skipped or cancelled before it started.
		entry = &openSpan{span: r.newSpan(event)}
	}

	// Services inside a batch stop by the time it ends; end any still open.
	r.endServicesUnder(event.NodeID, ts)

	refreshLabels(entry.span, event)
	setOutcome(entry.span, event)
	entry.span.End(trace.WithTimestamp(ts))
}

// refreshLabels sets the span's name and label attributes from the event's label path. Labels are
// masked when an event is reported, so a value masked after the span started is masked here.
func refreshLabels(span trace.Span, event progress.Event) {
	path := event.LabelPath
	if len(path) == 0 {
		return
	}

	label := path[len(path)-1]
	span.SetName(label)
	span.SetAttributes(attribute.String(attrLabel, label), attribute.StringSlice(attrPath, path))
}

// pop removes and returns the innermost span open for the node, or nil.
func (r *SpanReporter) pop(nodeID string) *openSpan {
	spans := r.open[nodeID]
	if len(spans) == 0 {
		return nil
	}

	i := len(spans) - 1
	entry := spans[i]

	if entry.ready != nil {
		r.forgetReady(nodeID)
	}

	if spans = slices.Delete(spans, i, i+1); len(spans) == 0 {
		delete(r.open, nodeID)
	} else {
		r.open[nodeID] = spans
	}

	return entry
}

// endServicesUnder ends the spans of the ready services inside the batch with the given node ID,
// as successful at ts.
func (r *SpanReporter) endServicesUnder(nodeID string, ts time.Time) {
	if len(r.readyServices) == 0 {
		return
	}

	prefix := nodeID + "/"

	for id := range r.readyServices {
		if nodeID != rootNodeID && !strings.HasPrefix(id, prefix) {
			continue
		}

		spans := r.open[id]
		kept := spans[:0]

		for _, entry := range spans {
			if entry.ready == nil {
				kept = append(kept, entry)

				continue
			}

			setOutcome(entry.span, *entry.ready)
			entry.span.End(trace.WithTimestamp(ts))
			r.forgetReady(id)
		}

		if len(kept) == 0 {
			delete(r.open, id)
		} else {
			r.open[id] = kept
		}
	}
}

// forgetReady records that one ready service's span for the node is no longer open.
func (r *SpanReporter) forgetReady(nodeID string) {
	if r.readyServices[nodeID] <= 1 {
		delete(r.readyServices, nodeID)
	} else {
		r.readyServices[nodeID]--
	}
}

// newSpan starts a span for the node of the event, under the span of the closest ancestor node
// that has one open.
func (r *SpanReporter) newSpan(event progress.Event) trace.Span {
	label := event.NodeID
	if n := len(event.LabelPath); n > 0 {
		label = event.LabelPath[n-1]
	}

	attrs := []attribute.KeyValue{
		attribute.String(attrLabel, label),
		attribute.StringSlice(attrPath, event.LabelPath),
		attribute.String(attrNodeID, event.NodeID),
	}
	if event.RunnableType != "" {
		attrs = append(attrs, attribute.String(attrType, event.RunnableType))
	}

	_, span := r.tracer.Start(r.parentCtx(event.NodeID), label,
		trace.WithTimestamp(timestamp(event)),
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...),
	)

	return span
}

func (r *SpanReporter) parentCtx(nodeID string) context.Context {
	for id := parentID(nodeID); id != ""; id = parentID(id) {
		if spans := r.open[id]; len(spans) > 0 {
			return trace.ContextWithSpan(r.rootCtx, spans[len(spans)-1].span)
		}
	}

	return r.rootCtx
}

// parentID returns the ID of the parent of the node: "" for the root, the ID up to the last "/"
// for a nested node, else the root ID.
func parentID(nodeID string) string {
	if nodeID == rootNodeID || nodeID == "" {
		return ""
	}

	if i := strings.LastIndex(nodeID, "/"); i >= 0 {
		return nodeID[:i]
	}

	return rootNodeID
}

// setOutcome records how the command or batch finished on its span.
func setOutcome(span trace.Span, event progress.Event) {
	status := event.Status
	if status == "" {
		switch {
		case event.Kind == progress.KindSkipped:
			status = statusSkipped
		case event.Err != nil:
			status = statusError
		default:
			status = statusSuccess
		}
	}

	attrs := []attribute.KeyValue{
		attribute.String(attrStatus, status),
		attribute.Int(attrExitCode, event.ExitCode),
	}

	if event.Cwd != "" {
		attrs = append(attrs, attribute.String(attrCwd, event.Cwd))
	}

	if event.RunnableType != "" {
		attrs = append(attrs, attribute.String(attrType, event.RunnableType))
	}

	errMsg := ""
	if event.Err != nil {
		errMsg = event.Err.Error()
	}

	switch {
	case status == statusSkipped:
		reason := event.Reason
		if reason == "" {
			reason = errMsg
		}

		if reason != "" {
			attrs = append(attrs, attribute.String(attrSkipReason, reason))
		}
	case errMsg != "":
		attrs = append(attrs, attribute.String(attrError, errMsg))
	}

	span.SetAttributes(attrs...)

	if isFailure(status) {
		msg := errMsg
		if msg == "" {
			msg = status
		}

		if event.Err != nil {
			span.RecordError(event.Err)
		}

		span.SetStatus(codes.Error, msg)
	}
}

// isFailure reports whether the status counts as a failure, as runbatch.ResultStatus.IsFailure.
func isFailure(status string) bool {
	return status == statusError || status == statusTimedOut
}

func timestamp(event progress.Event) time.Time {
	if event.Time.IsZero() {
		return time.Now()
	}

	return event.Time
}
