// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	// tracerName is the instrumentation scope of porch's spans.
	tracerName = "github.com/matt-FFFFFF/porch"
	// rootSpanName is the name of the span for the whole run.
	rootSpanName = "porch run"
	// defaultServiceName is the service.name used unless OTEL_SERVICE_NAME or
	// OTEL_RESOURCE_ATTRIBUTES set one.
	defaultServiceName = "porch"
	// shutdownTimeout bounds how long porch waits to send the spans at the end of the run.
	shutdownTimeout = 5 * time.Second

	envTraceParent = "TRACEPARENT"
	envTraceState  = "TRACESTATE"
)

var (
	// ErrUnsupportedProtocol is returned when the OTLP protocol asked for is not supported.
	ErrUnsupportedProtocol = errors.New("unsupported OTLP protocol: only http/protobuf is supported")
	// ErrSetup is returned when the trace exporter cannot be set up.
	ErrSetup = errors.New("cannot set up OpenTelemetry tracing")
)

// Tracing is the trace of one porch run.
type Tracing struct {
	provider *sdktrace.TracerProvider
	root     trace.Span
	reporter *SpanReporter
}

// Getenv looks up an environment variable. Tests replace it.
type Getenv func(string) string

// Enabled reports whether the environment asks for traces to be sent.
func Enabled(getenv Getenv) bool {
	if strings.EqualFold(getenv("OTEL_SDK_DISABLED"), "true") {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(getenv("OTEL_TRACES_EXPORTER"))) {
	case "none":
		return false
	case "otlp":
		return true
	}

	return getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != ""
}

// Setup starts the trace of the run, sent with OTLP over HTTP as the OTEL_* environment variables
// say. It returns nil, and no error, when the environment does not ask for traces.
// The trace joins the one in the TRACEPARENT and TRACESTATE environment variables, if set.
func Setup(ctx context.Context) (*Tracing, error) {
	if !Enabled(os.Getenv) {
		return nil, nil //nolint:nilnil // nil means tracing is off
	}

	if err := checkProtocol(os.Getenv); err != nil {
		return nil, err
	}

	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSetup, err)
	}

	res, err := newResource(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSetup, err)
	}

	// The sampler is left to the SDK, which honours OTEL_TRACES_SAMPLER.
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
	)

	return start(ctx, tp, os.Getenv), nil
}

// start starts the root span with tp, as a child of the trace context in the environment.
func start(ctx context.Context, tp *sdktrace.TracerProvider, getenv Getenv) *Tracing {
	carrier := propagation.MapCarrier{}
	if v := getenv(envTraceParent); v != "" {
		carrier.Set("traceparent", v)
	}

	if v := getenv(envTraceState); v != "" {
		carrier.Set("tracestate", v)
	}

	ctx = propagation.TraceContext{}.Extract(ctx, carrier)

	tracer := tp.Tracer(tracerName, trace.WithInstrumentationVersion(version()))
	ctx, root := tracer.Start(ctx, rootSpanName, trace.WithSpanKind(trace.SpanKindInternal))

	return &Tracing{
		provider: tp,
		root:     root,
		reporter: newSpanReporter(ctx, tracer),
	}
}

// Reporter returns the progress reporter that makes the spans of the commands and batches.
func (t *Tracing) Reporter() *SpanReporter {
	if t == nil {
		return nil
	}

	return t.reporter
}

// Shutdown ends the spans still open and the root span, with the overall status of the run,
// then sends what has not been sent yet. It waits at most a few seconds.
// It is safe to call more than once and on a nil Tracing.
func (t *Tracing) Shutdown(ctx context.Context, status string) error {
	if t == nil {
		return nil
	}

	t.reporter.Close()

	if t.root.IsRecording() {
		t.root.SetAttributes(attribute.String(attrStatus, status))

		if isFailure(status) {
			t.root.SetStatus(codes.Error, "run "+status)
		}

		t.root.End()
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	if err := t.provider.Shutdown(ctx); err != nil {
		return fmt.Errorf("cannot send OpenTelemetry spans: %w", err)
	}

	return nil
}

// checkProtocol returns ErrUnsupportedProtocol when the environment asks for a protocol other
// than http/protobuf.
func checkProtocol(getenv Getenv) error {
	p := getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL")
	if p == "" {
		p = getenv("OTEL_EXPORTER_OTLP_PROTOCOL")
	}

	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "http/protobuf":
		return nil
	default:
		return fmt.Errorf("%w, got %q", ErrUnsupportedProtocol, p)
	}
}

// newResource describes porch, with what OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME add.
func newResource(ctx context.Context) (*resource.Resource, error) {
	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(
			attribute.String("service.name", defaultServiceName),
			attribute.String("service.version", version()),
		),
		// Later options win, so the environment overrides the defaults above.
		resource.WithFromEnv(),
	)
	if err != nil {
		return nil, fmt.Errorf("cannot describe the resource: %w", err)
	}

	return res, nil
}

// version returns porch's module version, or "(devel)".
func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}

	return "(devel)"
}
