// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

const outerTraceParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

// recorder keeps the ended spans; unlike the in-memory exporter, it keeps them after Shutdown.
type recorder struct{ *tracetest.SpanRecorder }

func (r recorder) GetSpans() tracetest.SpanStubs {
	return tracetest.SpanStubsFromReadOnlySpans(r.Ended())
}

func newTestTracing(t *testing.T, env map[string]string) (*Tracing, recorder) {
	t.Helper()

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))

	return start(context.Background(), tp, func(k string) string { return env[k] }), recorder{sr}
}

func spansByName(spans tracetest.SpanStubs) map[string]tracetest.SpanStub {
	m := make(map[string]tracetest.SpanStub, len(spans))
	for _, s := range spans {
		m[s.Name] = s
	}

	return m
}

func attrs(s tracetest.SpanStub) map[attribute.Key]attribute.Value {
	m := make(map[attribute.Key]attribute.Value, len(s.Attributes))
	for _, kv := range s.Attributes {
		m[kv.Key] = kv.Value
	}

	return m
}

func TestEnabled(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"nothing set", map[string]string{}, false},
		{"endpoint", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost:4318"}, true},
		{"traces endpoint", map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://x:4318/v1/traces"}, true},
		{"exporter otlp", map[string]string{"OTEL_TRACES_EXPORTER": "otlp"}, true},
		{"exporter none", map[string]string{
			"OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost:4318", "OTEL_TRACES_EXPORTER": "none",
		}, false},
		{"sdk disabled", map[string]string{
			"OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost:4318", "OTEL_SDK_DISABLED": "true",
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Enabled(func(k string) string { return tt.env[k] }))
		})
	}
}

func TestCheckProtocol(t *testing.T) {
	get := func(env map[string]string) Getenv { return func(k string) string { return env[k] } }

	require.NoError(t, checkProtocol(get(map[string]string{})))
	require.NoError(t, checkProtocol(get(map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf"})))
	require.ErrorIs(t, checkProtocol(get(map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"})),
		ErrUnsupportedProtocol)
	require.ErrorIs(t, checkProtocol(get(map[string]string{
		"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc",
	})), ErrUnsupportedProtocol)
}

func TestSetupDisabledReturnsNil(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_TRACES_EXPORTER", "")

	tr, err := Setup(context.Background())
	require.NoError(t, err)
	assert.Nil(t, tr)
	assert.Nil(t, tr.Reporter())
	require.NoError(t, tr.Shutdown(context.Background(), "success"))
}

func TestSpanReporterNesting(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: now,
		RunnableType: "SerialBatch"})
	rep.Report(progress.Event{CommandPath: []string{"top", "build"}, Type: progress.EventStarted,
		Timestamp: now, RunnableType: "OSCommand"})
	rep.Report(progress.Event{CommandPath: []string{"top", "build"}, Type: progress.EventFailed,
		Timestamp: now.Add(time.Second), RunnableType: "OSCommand",
		Data: progress.EventData{ExitCode: 2, Status: "error", Error: errors.New("exit status 2"), Cwd: "/src"}})
	rep.Report(progress.Event{CommandPath: []string{"top", "deploy"}, Type: progress.EventSkipped,
		Timestamp: now.Add(time.Second), RunnableType: "OSCommand", Message: "Command skipped due to previous error",
		Data: progress.EventData{Status: "skipped"}})
	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventFailed,
		Timestamp: now.Add(2 * time.Second), RunnableType: "SerialBatch",
		Data: progress.EventData{ExitCode: -1, Status: "error", Cwd: "/src"}})

	require.NoError(t, tr.Shutdown(context.Background(), "error"))

	spans := spansByName(exp.GetSpans())
	require.Len(t, spans, 4)

	root, top, build, deploy := spans[rootSpanName], spans["top"], spans["build"], spans["deploy"]

	assert.False(t, root.Parent.IsValid(), "root span has no parent")
	assert.Equal(t, root.SpanContext.SpanID(), top.Parent.SpanID())
	assert.Equal(t, top.SpanContext.SpanID(), build.Parent.SpanID())
	assert.Equal(t, top.SpanContext.SpanID(), deploy.Parent.SpanID())

	ba := attrs(build)
	assert.Equal(t, "build", ba[attrLabel].AsString())
	assert.Equal(t, []string{"top", "build"}, ba[attrPath].AsStringSlice())
	assert.Equal(t, "OSCommand", ba[attrType].AsString())
	assert.Equal(t, "error", ba[attrStatus].AsString())
	assert.Equal(t, int64(2), ba[attrExitCode].AsInt64())
	assert.Equal(t, "/src", ba[attrCwd].AsString())
	assert.Equal(t, "exit status 2", ba[attrError].AsString())
	assert.Equal(t, codes.Error, build.Status.Code)
	assert.Equal(t, time.Second, build.EndTime.Sub(build.StartTime))

	da := attrs(deploy)
	assert.Equal(t, "skipped", da[attrStatus].AsString())
	assert.Equal(t, "Command skipped due to previous error", da[attrSkipReason].AsString())
	assert.Equal(t, deploy.StartTime, deploy.EndTime, "a skipped command's span has no duration")
	assert.NotEqual(t, codes.Error, deploy.Status.Code)

	assert.Equal(t, "error", attrs(root)[attrStatus].AsString())
	assert.Equal(t, codes.Error, root.Status.Code)
}

func TestSpanReporterJoinsOuterTrace(t *testing.T) {
	tr, exp := newTestTracing(t, map[string]string{envTraceParent: outerTraceParent})
	require.NoError(t, tr.Shutdown(context.Background(), "success"))

	spans := exp.GetSpans()
	require.Len(t, spans, 1)
	assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", spans[0].SpanContext.TraceID().String())
	assert.Equal(t, "00f067aa0ba902b7", spans[0].Parent.SpanID().String())
	assert.Equal(t, codes.Unset, spans[0].Status.Code)
}

func TestSpanReporterCloseEndsOpenSpans(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: time.Now()})
	rep.Report(progress.Event{CommandPath: []string{"top", "long"}, Type: progress.EventStarted,
		Timestamp: time.Now()})

	require.NoError(t, tr.Shutdown(context.Background(), "cancelled"))

	spans := spansByName(exp.GetSpans())
	require.Len(t, spans, 3)
	assert.Equal(t, "cancelled", attrs(spans["long"])[attrStatus].AsString())
	assert.Equal(t, "cancelled", attrs(spans["top"])[attrStatus].AsString())

	// Events after Close are dropped.
	rep.Report(progress.Event{CommandPath: []string{"late"}, Type: progress.EventStarted, Timestamp: time.Now()})
	assert.Len(t, exp.GetSpans(), 3)
}

func TestSpanReporterTraceContext(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()

	// The command reports, and asks, through the wrappers the batches use, with the path relative to
	// the batch.
	child := runbatch.NewChildReporter(progress.NewMultiReporter(progress.NewNullReporter(), rep), []string{"top"})
	cmdRep := runbatch.NewTransparentReporter(child)

	tp, _ := progress.TraceContextFor(cmdRep, []string{"cmd"}, nil)
	assert.Empty(t, tp, "no span open yet")

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: time.Now()})
	cmdRep.Report(progress.Event{CommandPath: []string{"cmd"}, Type: progress.EventStarted, Timestamp: time.Now()})

	tp, _ = progress.TraceContextFor(cmdRep, []string{"cmd"}, nil)
	require.NotEmpty(t, tp)

	require.NoError(t, tr.Shutdown(context.Background(), "success"))

	cmd := spansByName(exp.GetSpans())["cmd"]
	assert.Equal(t, "00-"+cmd.SpanContext.TraceID().String()+"-"+cmd.SpanContext.SpanID().String()+"-01", tp)
}

func TestOSCommandGetsTraceParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh")
	}

	t.Setenv(envTraceParent, outerTraceParent)

	tr, exp := newTestTracing(t, nil)

	cmd := &runbatch.OSCommand{
		BaseCommand: runbatch.NewBaseCommand("print", "", runbatch.RunOnAlways, nil, nil),
		Path:        "/bin/sh",
		Args:        []string{"-c", "printf %s \"$TRACEPARENT\""},
	}
	batch := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("top", "", runbatch.RunOnAlways, nil, nil),
		Commands:    []runbatch.Runnable{cmd},
	}
	cmd.SetParent(batch)
	batch.SetProgressReporter(tr.Reporter())

	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	res := batch.Run(ctx)
	require.NoError(t, tr.Shutdown(ctx, res.OverallStatus().String()))
	require.Equal(t, runbatch.ResultStatusSuccess, res[0].Status)

	span := spansByName(exp.GetSpans())["print"]
	got := strings.TrimSpace(string(res[0].Children[0].StdOut))
	assert.Equal(t, "00-"+span.SpanContext.TraceID().String()+"-"+span.SpanContext.SpanID().String()+"-01", got)
	assert.NotEqual(t, outerTraceParent, got, "the inherited TRACEPARENT is replaced")
}

func TestSpanReporterSiblingsWithSameLabel(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	// Two children of a parallel batch with the same label, each with its own child reporter.
	a := runbatch.NewChildReporter(rep, []string{"top"})
	b := runbatch.NewChildReporter(rep, []string{"top"})

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: now})
	a.Report(progress.Event{CommandPath: []string{"same"}, Type: progress.EventStarted, Timestamp: now})
	b.Report(progress.Event{CommandPath: []string{"same"}, Type: progress.EventStarted,
		Timestamp: now.Add(time.Second)})

	tpA, _ := progress.TraceContextFor(a, []string{"same"}, nil)
	tpB, _ := progress.TraceContextFor(b, []string{"same"}, nil)
	assert.NotEqual(t, tpA, tpB)

	// A finishes first, with an error; B succeeds later.
	a.Report(progress.Event{CommandPath: []string{"same"}, Type: progress.EventFailed,
		Timestamp: now.Add(2 * time.Second), Data: progress.EventData{Status: "error", ExitCode: 1}})
	b.Report(progress.Event{CommandPath: []string{"same"}, Type: progress.EventCompleted,
		Timestamp: now.Add(4 * time.Second), Data: progress.EventData{Status: "success"}})
	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventFailed,
		Timestamp: now.Add(5 * time.Second), Data: progress.EventData{Status: "error"}})
	require.NoError(t, tr.Shutdown(context.Background(), "error"))

	var spanA, spanB tracetest.SpanStub

	for _, s := range exp.GetSpans() {
		switch {
		case s.Name == "same" && s.StartTime.Equal(now):
			spanA = s
		case s.Name == "same":
			spanB = s
		}
	}

	assert.Equal(t, "error", attrs(spanA)[attrStatus].AsString())
	assert.Equal(t, 2*time.Second, spanA.EndTime.Sub(spanA.StartTime))
	assert.Equal(t, "00-"+spanA.SpanContext.TraceID().String()+"-"+spanA.SpanContext.SpanID().String()+"-01", tpA)
	assert.Equal(t, "success", attrs(spanB)[attrStatus].AsString())
	assert.Equal(t, 3*time.Second, spanB.EndTime.Sub(spanB.StartTime))
}

func TestSpanReporterServiceLastsUntilBatchEnds(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()
	svc := runbatch.NewChildReporter(rep, []string{"top"})
	ok := runbatch.NewChildReporter(rep, []string{"top"})

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: now})
	svc.Report(progress.Event{CommandPath: []string{"db"}, Type: progress.EventStarted, Timestamp: now,
		RunnableType: runbatch.ServiceCommandType})
	svc.Report(progress.Event{CommandPath: []string{"db"}, Type: progress.EventCompleted,
		Timestamp: now.Add(time.Second), RunnableType: runbatch.ServiceCommandType,
		Data: progress.EventData{Status: "success"}})
	ok.Report(progress.Event{CommandPath: []string{"test"}, Type: progress.EventStarted,
		Timestamp: now.Add(time.Second)})
	ok.Report(progress.Event{CommandPath: []string{"test"}, Type: progress.EventCompleted,
		Timestamp: now.Add(2 * time.Second), Data: progress.EventData{Status: "success"}})
	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventCompleted,
		Timestamp: now.Add(3 * time.Second), Data: progress.EventData{Status: "success"}})
	require.NoError(t, tr.Shutdown(context.Background(), "success"))

	spans := spansByName(exp.GetSpans())
	require.Len(t, spans, 4)

	db := spans["db"]
	assert.Equal(t, 3*time.Second, db.EndTime.Sub(db.StartTime), "the service span lasts until its batch ends")
	assert.Equal(t, "success", attrs(db)[attrStatus].AsString())
	require.Len(t, db.Events, 1)
	assert.Equal(t, "ready", db.Events[0].Name)
	assert.Equal(t, now.Add(time.Second), db.Events[0].Time)
}

func TestSpanReporterServiceFailsAfterReady(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()
	svc := runbatch.NewChildReporter(rep, []string{"top"})

	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventStarted, Timestamp: now})
	svc.Report(progress.Event{CommandPath: []string{"db"}, Type: progress.EventStarted, Timestamp: now,
		RunnableType: runbatch.ServiceCommandType})
	svc.Report(progress.Event{CommandPath: []string{"db"}, Type: progress.EventCompleted,
		Timestamp: now.Add(time.Second), RunnableType: runbatch.ServiceCommandType,
		Data: progress.EventData{Status: "success"}})
	svc.Report(progress.Event{CommandPath: []string{"db"}, Type: progress.EventFailed,
		Timestamp: now.Add(2 * time.Second), RunnableType: runbatch.ServiceCommandType,
		Data: progress.EventData{Status: "error", ExitCode: 1, Error: errors.New("service exited")}})
	rep.Report(progress.Event{CommandPath: []string{"top"}, Type: progress.EventFailed,
		Timestamp: now.Add(3 * time.Second), Data: progress.EventData{Status: "error"}})
	require.NoError(t, tr.Shutdown(context.Background(), "error"))

	got := exp.GetSpans()
	require.Len(t, got, 3, "no second span for the service")

	db := spansByName(got)["db"]
	assert.Equal(t, 2*time.Second, db.EndTime.Sub(db.StartTime))
	assert.Equal(t, "error", attrs(db)[attrStatus].AsString())
	assert.Equal(t, codes.Error, db.Status.Code)
}
