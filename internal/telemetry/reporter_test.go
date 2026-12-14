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
	"github.com/matt-FFFFFF/porch/internal/eventstore"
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

	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: now,
		RunnableType: "SerialBatch"})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "build", LabelPath: []string{"top", "build"},
		Time: now, RunnableType: "OSCommand"})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "build", LabelPath: []string{"top", "build"},
		Time: now.Add(time.Second), RunnableType: "OSCommand",
		ExitCode: 2, Status: "error", Err: errors.New("exit status 2"), Cwd: "/src"})
	rep.Report(progress.Event{Kind: progress.KindSkipped, NodeID: "deploy", LabelPath: []string{"top", "deploy"},
		Time: now.Add(time.Second), RunnableType: "OSCommand", Reason: "Command skipped due to previous error",
		Status: "skipped"})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: ".", LabelPath: []string{"top"},
		Time: now.Add(2 * time.Second), RunnableType: "SerialBatch",
		ExitCode: -1, Status: "error", Cwd: "/src"})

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
	assert.Equal(t, "build", ba[attrNodeID].AsString())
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

	assert.Equal(t, ".", attrs(top)[attrNodeID].AsString())
	assert.Equal(t, "error", attrs(root)[attrStatus].AsString())
	assert.Equal(t, codes.Error, root.Status.Code)
}

func TestSpanReporterDeepNesting(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	// A foreach item's child, with no span open for the item: it nests under the foreach.
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "~3", LabelPath: []string{"each"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "~3/0/1", LabelPath: []string{"each", "[a]", "cmd"},
		Time: now})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "~3/0/1", Time: now.Add(time.Second)})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "~3", Time: now.Add(time.Second)})
	require.NoError(t, tr.Shutdown(context.Background(), "success"))

	spans := spansByName(exp.GetSpans())
	require.Len(t, spans, 3)
	assert.Equal(t, spans["each"].SpanContext.SpanID(), spans["cmd"].Parent.SpanID())
	assert.Equal(t, "success", attrs(spans["cmd"])[attrStatus].AsString())
	assert.Equal(t, codes.Unset, spans["cmd"].Status.Code)
}

func TestParentID(t *testing.T) {
	for id, want := range map[string]string{
		".":      "",
		"build":  ".",
		"0":      ".",
		"a/b":    "a",
		"~3":     ".",
		"~3/0/1": "~3/0",
	} {
		assert.Equal(t, want, parentID(id), id)
	}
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

	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: time.Now()})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "long", LabelPath: []string{"top", "long"},
		Time: time.Now()})

	require.NoError(t, tr.Shutdown(context.Background(), "cancelled"))

	spans := spansByName(exp.GetSpans())
	require.Len(t, spans, 3)
	assert.Equal(t, "cancelled", attrs(spans["long"])[attrStatus].AsString())
	assert.Equal(t, "cancelled", attrs(spans["top"])[attrStatus].AsString())

	// Events after Close are dropped.
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "late", LabelPath: []string{"late"},
		Time: time.Now()})
	assert.Len(t, exp.GetSpans(), 3)
}

func TestSpanReporterCancelledBeforeStart(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "never", LabelPath: []string{"top", "never"},
		Time: now, Status: "cancelled"})
	require.NoError(t, tr.Shutdown(context.Background(), "cancelled"))

	span := spansByName(exp.GetSpans())["never"]
	assert.Equal(t, "cancelled", attrs(span)[attrStatus].AsString())
	assert.Equal(t, span.StartTime, span.EndTime)
	assert.NotEqual(t, codes.Error, span.Status.Code)
}

func TestSpanReporterTraceContext(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()

	// The command reports, and asks, through the run's event store.
	cmdRep := eventstore.New(nil)
	cmdRep.Subscribe(rep, eventstore.Sync)

	tp, _ := progress.TraceContextFor(cmdRep, "cmd")
	assert.Empty(t, tp, "no span open yet")

	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: time.Now()})
	cmdRep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "cmd", LabelPath: []string{"top", "cmd"},
		Time: time.Now()})

	tp, _ = progress.TraceContextFor(cmdRep, "cmd")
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

	// Two children of a parallel batch with the same label and their own node IDs.
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "0", LabelPath: []string{"top", "same"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "1", LabelPath: []string{"top", "same"},
		Time: now.Add(time.Second)})

	tpA, _ := rep.TraceContext("0")
	tpB, _ := rep.TraceContext("1")
	assert.NotEqual(t, tpA, tpB)

	// A finishes first, with an error; B succeeds later.
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "0", LabelPath: []string{"top", "same"},
		Time: now.Add(2 * time.Second), Status: "error", ExitCode: 1})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "1", LabelPath: []string{"top", "same"},
		Time: now.Add(4 * time.Second), Status: "success"})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: ".", LabelPath: []string{"top"},
		Time: now.Add(5 * time.Second), Status: "error"})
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
	assert.Equal(t, "0", attrs(spanA)[attrNodeID].AsString())
	assert.Equal(t, 2*time.Second, spanA.EndTime.Sub(spanA.StartTime))
	assert.Equal(t, "00-"+spanA.SpanContext.TraceID().String()+"-"+spanA.SpanContext.SpanID().String()+"-01", tpA)
	assert.Equal(t, "success", attrs(spanB)[attrStatus].AsString())
	assert.Equal(t, "1", attrs(spanB)[attrNodeID].AsString())
	assert.Equal(t, 3*time.Second, spanB.EndTime.Sub(spanB.StartTime))
}

func TestSpanReporterServiceStaysOpenUntilFinished(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "db", LabelPath: []string{"top", "db"}, Time: now,
		RunnableType: runbatch.ServiceCommandType})
	rep.Report(progress.Event{Kind: progress.KindReady, NodeID: "db", LabelPath: []string{"top", "db"},
		Time: now.Add(time.Second), RunnableType: runbatch.ServiceCommandType})

	assert.Empty(t, exp.GetSpans(), "the service span stays open after ready")

	tp, _ := rep.TraceContext("db")
	assert.NotEmpty(t, tp, "the ready service's span is still open")

	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "db", LabelPath: []string{"top", "db"},
		Time: now.Add(2 * time.Second), RunnableType: runbatch.ServiceCommandType, Status: "success"})

	got := exp.GetSpans()
	require.Len(t, got, 1, "the service span ends when it finishes")

	db := got[0]
	assert.Equal(t, "db", db.Name)
	assert.Equal(t, 2*time.Second, db.EndTime.Sub(db.StartTime))
	assert.Equal(t, "success", attrs(db)[attrStatus].AsString())
	require.Len(t, db.Events, 1)
	assert.Equal(t, "ready", db.Events[0].Name)
	assert.Equal(t, now.Add(time.Second), db.Events[0].Time)

	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: ".", LabelPath: []string{"top"},
		Time: now.Add(3 * time.Second), Status: "success"})
	require.NoError(t, tr.Shutdown(context.Background(), "success"))
	assert.Len(t, exp.GetSpans(), 3, "no second span for the service")
}

func TestSpanReporterServiceLastsUntilBatchEnds(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()
	now := time.Now()

	// The service never reports finished: the batch's end stops it.
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "~1", LabelPath: []string{"top"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "~1/0", LabelPath: []string{"top", "db"},
		Time: now, RunnableType: runbatch.ServiceCommandType})
	rep.Report(progress.Event{Kind: progress.KindReady, NodeID: "~1/0", LabelPath: []string{"top", "db"},
		Time: now.Add(time.Second), RunnableType: runbatch.ServiceCommandType})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "~1/1", LabelPath: []string{"top", "test"},
		Time: now.Add(time.Second)})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "~1/1", LabelPath: []string{"top", "test"},
		Time: now.Add(2 * time.Second), Status: "success"})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "~1", LabelPath: []string{"top"},
		Time: now.Add(3 * time.Second), Status: "success"})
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

	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: ".", LabelPath: []string{"top"}, Time: now})
	rep.Report(progress.Event{Kind: progress.KindStarted, NodeID: "db", LabelPath: []string{"top", "db"}, Time: now,
		RunnableType: runbatch.ServiceCommandType})
	rep.Report(progress.Event{Kind: progress.KindReady, NodeID: "db", LabelPath: []string{"top", "db"},
		Time: now.Add(time.Second), RunnableType: runbatch.ServiceCommandType})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: "db", LabelPath: []string{"top", "db"},
		Time: now.Add(2 * time.Second), RunnableType: runbatch.ServiceCommandType,
		Status: "error", ExitCode: 1, Err: errors.New("service exited")})
	rep.Report(progress.Event{Kind: progress.KindFinished, NodeID: ".", LabelPath: []string{"top"},
		Time: now.Add(3 * time.Second), Status: "error"})
	require.NoError(t, tr.Shutdown(context.Background(), "error"))

	got := exp.GetSpans()
	require.Len(t, got, 3, "no second span for the service")

	db := spansByName(got)["db"]
	assert.Equal(t, 2*time.Second, db.EndTime.Sub(db.StartTime))
	assert.Equal(t, "error", attrs(db)[attrStatus].AsString())
	assert.Equal(t, "service exited", attrs(db)[attrError].AsString())
	assert.Equal(t, codes.Error, db.Status.Code)
}

func TestSpanReporterLabelsRefreshedOnEnd(t *testing.T) {
	tr, exp := newTestTracing(t, nil)
	rep := tr.Reporter()

	now := time.Now()
	rep.Report(progress.Event{
		Kind: progress.KindStarted, NodeID: "d", LabelPath: []string{"top", "deploy s3cret"}, Time: now,
	})
	// The value was masked after the span started.
	rep.Report(progress.Event{
		Kind: progress.KindFinished, NodeID: "d", LabelPath: []string{"top", "deploy ***"}, Time: now,
	})
	require.NoError(t, tr.Shutdown(context.Background(), "success"))

	var node *tracetest.SpanStub

	for _, s := range exp.GetSpans() {
		assert.NotContains(t, s.Name, "s3cret")

		if attrs(s)[attrNodeID].AsString() == "d" {
			node = &s
		}
	}

	require.NotNil(t, node)
	assert.Equal(t, "deploy ***", node.Name)
	assert.Equal(t, "deploy ***", attrs(*node)[attrLabel].AsString())
	assert.Equal(t, []string{"top", "deploy ***"}, attrs(*node)[attrPath].AsStringSlice())
}
