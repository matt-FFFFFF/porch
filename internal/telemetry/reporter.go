// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

// Attribute keys of the command and batch spans.
const (
	attrLabel      = "porch.label"
	attrPath       = "porch.path"
	attrType       = "porch.type"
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

// keySeparator separates the elements of a span key. It cannot appear in a label.
const keySeparator = "\x00"

var _ progress.Reporter = (*SpanReporter)(nil)

var _ progress.TraceContextProvider = (*SpanReporter)(nil)

// openSpan is a span that has started and not ended yet.
type openSpan struct {
	span trace.Span
	// ready is the event that reported a service ready. A service's span stays open until the
	// service stops: when it fails, or when the batch it belongs to ends.
	ready *progress.Event
}

// SpanReporter is a progress.Reporter that makes a span for each command and batch:
// it starts the span when the started event arrives and ends it when the command finishes.
// A command skipped without starting gets a span with no duration. A service's span lasts until
// the service stops, not just until it is ready.
// A span's parent is the span open for the enclosing path, or the root span of the run.
// Spans are told apart by their path and node IDs (see progress.Event.NodeIDs), so siblings with
// the same label get their own spans.
type SpanReporter struct {
	rootCtx context.Context //nolint:containedctx // the root span the command spans nest under
	tracer  trace.Tracer

	mu   sync.Mutex
	open map[string][]*openSpan
	// readyServices counts the ready services' spans open for each key, so ending a batch only
	// looks at those rather than every open span.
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
	if len(event.CommandPath) == 0 {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	switch event.Type {
	case progress.EventStarted:
		r.startSpan(event)
	case progress.EventCompleted, progress.EventFailed, progress.EventCancelled, progress.EventSkipped:
		r.endSpan(event)
	case progress.EventProgress:
	}
}

// TraceContext implements progress.TraceContextProvider with the span open for path.
func (r *SpanReporter) TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	spans := r.open[spanKey(path, nodeIDs)]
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

	for key, spans := range r.open {
		// End the innermost spans first.
		for _, entry := range slices.Backward(spans) {
			if entry.ready != nil {
				setOutcome(entry.span, *entry.ready)
			} else {
				entry.span.SetAttributes(attribute.String(attrStatus, statusCancelled))
			}

			entry.span.End(trace.WithTimestamp(now))
		}

		delete(r.open, key)
	}

	clear(r.readyServices)
}

func (r *SpanReporter) startSpan(event progress.Event) {
	span := r.newSpan(event)
	key := eventKey(event)
	r.open[key] = append(r.open[key], &openSpan{span: span})
}

func (r *SpanReporter) endSpan(event progress.Event) {
	key := eventKey(event)
	ts := timestamp(event)

	entry := r.pop(key, event.RunnableType == runbatch.ServiceCommandType && event.Type != progress.EventCompleted)
	if entry == nil {
		// Finished without starting, for example skipped or stopped before it started.
		entry = &openSpan{span: r.newSpan(event)}
	}

	// A service is ready, not finished: keep its span open until it stops.
	if event.RunnableType == runbatch.ServiceCommandType && event.Type == progress.EventCompleted {
		ready := event
		entry.ready = &ready
		r.readyServices[key]++

		entry.span.AddEvent("ready", trace.WithTimestamp(ts))
		r.open[key] = append(r.open[key], entry)

		return
	}

	// Services stop when the batch they belong to ends.
	r.endServicesUnder(key, ts)

	setOutcome(entry.span, event)
	entry.span.End(trace.WithTimestamp(ts))
}

// pop removes and returns the innermost span open for key, or nil. With readyFirst, a ready
// service's span is preferred, so a service that stops after it was ready ends that span.
func (r *SpanReporter) pop(key string, readyFirst bool) *openSpan {
	spans := r.open[key]
	if len(spans) == 0 {
		return nil
	}

	i := len(spans) - 1

	if readyFirst {
		for j := len(spans) - 1; j >= 0; j-- {
			if spans[j].ready != nil {
				i = j

				break
			}
		}
	}

	entry := spans[i]
	if entry.ready != nil {
		r.forgetReady(key)
	}

	if spans = slices.Delete(spans, i, i+1); len(spans) == 0 {
		delete(r.open, key)
	} else {
		r.open[key] = spans
	}

	return entry
}

// endServicesUnder ends the spans of the ready services inside the batch with the given key,
// as successful at ts.
func (r *SpanReporter) endServicesUnder(key string, ts time.Time) {
	if len(r.readyServices) == 0 {
		return
	}

	prefix := key + keySeparator

	for k := range r.readyServices {
		if !strings.HasPrefix(k, prefix) {
			continue
		}

		spans := r.open[k]
		kept := spans[:0]

		for _, entry := range spans {
			if entry.ready == nil {
				kept = append(kept, entry)

				continue
			}

			setOutcome(entry.span, *entry.ready)
			entry.span.End(trace.WithTimestamp(ts))
			r.forgetReady(k)
		}

		if len(kept) == 0 {
			delete(r.open, k)
		} else {
			r.open[k] = kept
		}
	}
}

// forgetReady records that one ready service's span for key is no longer open.
func (r *SpanReporter) forgetReady(key string) {
	if r.readyServices[key] <= 1 {
		delete(r.readyServices, key)
	} else {
		r.readyServices[key]--
	}
}

// newSpan starts a span for the command or batch of the event, under the span of the closest
// enclosing path that has one open.
func (r *SpanReporter) newSpan(event progress.Event) trace.Span {
	path := event.CommandPath
	label := path[len(path)-1]

	attrs := []attribute.KeyValue{
		attribute.String(attrLabel, label),
		attribute.StringSlice(attrPath, path),
	}
	if event.RunnableType != "" {
		attrs = append(attrs, attribute.String(attrType, event.RunnableType))
	}

	_, span := r.tracer.Start(r.parentCtx(path, event.NodeIDs), label,
		trace.WithTimestamp(timestamp(event)),
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...),
	)

	return span
}

func (r *SpanReporter) parentCtx(path []string, nodeIDs []uint64) context.Context {
	for i := len(path) - 1; i > 0; i-- {
		if spans := r.open[spanKey(path[:i], nodeIDs)]; len(spans) > 0 {
			return trace.ContextWithSpan(r.rootCtx, spans[len(spans)-1].span)
		}
	}

	return r.rootCtx
}

// setOutcome records how the command or batch finished on its span.
func setOutcome(span trace.Span, event progress.Event) {
	status := event.Data.Status
	if status == "" {
		switch event.Type {
		case progress.EventCompleted:
			status = statusSuccess
		case progress.EventSkipped:
			status = statusSkipped
		case progress.EventCancelled:
			status = statusCancelled
		default:
			status = statusError
		}
	}

	attrs := []attribute.KeyValue{
		attribute.String(attrStatus, status),
		attribute.Int(attrExitCode, event.Data.ExitCode),
	}

	if event.Data.Cwd != "" {
		attrs = append(attrs, attribute.String(attrCwd, event.Data.Cwd))
	}

	if event.RunnableType != "" {
		attrs = append(attrs, attribute.String(attrType, event.RunnableType))
	}

	reason := ""
	if event.Data.Error != nil {
		reason = event.Data.Error.Error()
	}

	if reason == "" && event.Type == progress.EventSkipped {
		reason = event.Message
	}

	switch {
	case status == statusSkipped:
		if reason != "" {
			attrs = append(attrs, attribute.String(attrSkipReason, reason))
		}
	case reason != "":
		attrs = append(attrs, attribute.String(attrError, reason))
	}

	span.SetAttributes(attrs...)

	if isFailure(status) {
		msg := reason
		if msg == "" {
			msg = status
		}

		if event.Data.Error != nil {
			span.RecordError(event.Data.Error)
		}

		span.SetStatus(codes.Error, msg)
	}
}

// isFailure reports whether the status counts as a failure, as runbatch.ResultStatus.IsFailure.
func isFailure(status string) bool {
	return status == statusError || status == statusTimedOut
}

func timestamp(event progress.Event) time.Time {
	if event.Timestamp.IsZero() {
		return time.Now()
	}

	return event.Timestamp
}

func eventKey(event progress.Event) string {
	return spanKey(event.CommandPath, event.NodeIDs)
}

// spanKey identifies the span of a path: its labels, each but the first with its node ID.
// nodeIDs[i] names path[i+1]; a missing ID counts as zero.
func spanKey(path []string, nodeIDs []uint64) string {
	var sb strings.Builder

	for i, label := range path {
		if i > 0 {
			sb.WriteString(keySeparator)
		}

		sb.WriteString(label)

		if i > 0 {
			var id uint64
			if i-1 < len(nodeIDs) {
				id = nodeIDs[i-1]
			}

			sb.WriteString("#")
			sb.WriteString(strconv.FormatUint(id, 10))
		}
	}

	return sb.String()
}
