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

// pathKey joins a command path into a map key. The separator cannot appear in a label.
const pathKeySeparator = "\x00"

var _ progress.Reporter = (*SpanReporter)(nil)

var _ progress.TraceContextProvider = (*SpanReporter)(nil)

// SpanReporter is a progress.Reporter that makes a span for each command and batch:
// it starts the span when the started event arrives and ends it when the command finishes.
// A command skipped without starting gets a span with no duration.
// A span's parent is the span open for the enclosing path, or the root span of the run.
type SpanReporter struct {
	rootCtx context.Context //nolint:containedctx // the root span the command spans nest under
	tracer  trace.Tracer

	mu     sync.Mutex
	open   map[string][]trace.Span
	closed bool
}

func newSpanReporter(rootCtx context.Context, tracer trace.Tracer) *SpanReporter {
	return &SpanReporter{
		rootCtx: rootCtx,
		tracer:  tracer,
		open:    make(map[string][]trace.Span),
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
func (r *SpanReporter) TraceContext(path []string) (traceparent, tracestate string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	spans := r.open[pathKey(path)]
	if len(spans) == 0 {
		return "", ""
	}

	carrier := propagation.MapCarrier{}
	ctx := trace.ContextWithSpan(context.Background(), spans[len(spans)-1])
	propagation.TraceContext{}.Inject(ctx, carrier)

	return carrier.Get("traceparent"), carrier.Get("tracestate")
}

// Close implements progress.Reporter. It ends the spans still open as cancelled; events reported
// afterwards are dropped.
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
		for _, span := range slices.Backward(spans) {
			span.SetAttributes(attribute.String(attrStatus, statusCancelled))
			span.End(trace.WithTimestamp(now))
		}

		delete(r.open, key)
	}
}

func (r *SpanReporter) startSpan(event progress.Event) {
	span := r.newSpan(event)
	key := pathKey(event.CommandPath)
	r.open[key] = append(r.open[key], span)
}

func (r *SpanReporter) endSpan(event progress.Event) {
	key := pathKey(event.CommandPath)
	spans := r.open[key]

	var span trace.Span

	if n := len(spans); n > 0 {
		span = spans[n-1]

		if n == 1 {
			delete(r.open, key)
		} else {
			r.open[key] = spans[:n-1]
		}
	} else {
		// Finished without starting, for example skipped or stopped before it started.
		span = r.newSpan(event)
	}

	setOutcome(span, event)
	span.End(trace.WithTimestamp(timestamp(event)))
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

	_, span := r.tracer.Start(r.parentCtx(path), label,
		trace.WithTimestamp(timestamp(event)),
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...),
	)

	return span
}

func (r *SpanReporter) parentCtx(path []string) context.Context {
	for i := len(path) - 1; i > 0; i-- {
		if spans := r.open[pathKey(path[:i])]; len(spans) > 0 {
			return trace.ContextWithSpan(r.rootCtx, spans[len(spans)-1])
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

func pathKey(path []string) string {
	return strings.Join(path, pathKeySeparator)
}
