// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decodeLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()

	var out []map[string]any

	sc := bufio.NewScanner(buf)
	for sc.Scan() {
		var m map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &m), sc.Text())
		out = append(out, m)
	}

	return out
}

func TestJSONLReporter_Events(t *testing.T) {
	t.Parallel()

	buf := &bytes.Buffer{}
	r := NewJSONLReporter(buf)
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	path := []string{"a", "b", "c"}

	r.Report(Event{Kind: KindStarted, NodeID: "0/1/0", LabelPath: path, Time: t0, RunnableType: "OSCommand"})
	r.Report(Event{Kind: KindOutput, NodeID: "0/1/0", LabelPath: path, Time: t0, Chunk: "hello\n"})
	r.Report(Event{
		Kind: KindFinished, NodeID: "0/1/0", LabelPath: path, Time: t0.Add(1500 * time.Millisecond),
		RunnableType: "OSCommand", ExitCode: 2, Err: errors.New("boom"), Status: "timed-out",
		Duration: 1200 * time.Millisecond,
	})
	r.Report(Event{
		Kind: KindSkipped, NodeID: "0/2", LabelPath: []string{"a", "d"}, Time: t0,
		Reason: "skip execution due to previous error",
	})
	r.Report(Event{
		Kind: KindFinished, NodeID: "0/3", LabelPath: []string{"a", "e"}, Time: t0, ExitCode: -1, Status: "cancelled",
	})
	r.Report(Event{
		Kind: KindReady, NodeID: "0/4", LabelPath: []string{"a", "svc"}, Time: t0, RunnableType: "ServiceCommand",
	})
	r.Report(Event{Kind: KindExpanded, NodeID: "0/5", Time: t0, Items: []Item{{NodeID: "0/5/0", Label: "[x]"}}})
	r.RunFinished("error", 3*time.Second)
	r.Close()
	r.Report(Event{Kind: KindStarted, LabelPath: path, Time: t0}) // dropped after Close
	require.NoError(t, r.Err())

	lines := decodeLines(t, buf)
	require.Len(t, lines, 6)

	assert.Equal(t, map[string]any{
		"event": "started", "label": "a/b/c", "path": []any{"a", "b", "c"}, "nodeId": "0/1/0",
		"type": "OSCommand", "time": "2026-01-02T03:04:05Z",
	}, lines[0])

	assert.Equal(t, "finished", lines[1]["event"])
	assert.Equal(t, "timed-out", lines[1]["status"])
	assert.InDelta(t, 2, lines[1]["exitCode"], 0)
	assert.InDelta(t, 1200, lines[1]["durationMs"], 0, "the duration of the result is preferred")
	assert.Equal(t, "boom", lines[1]["error"])

	assert.Equal(t, "skipped", lines[2]["event"])
	assert.Equal(t, "skipped", lines[2]["status"])
	assert.Equal(t, "a/d", lines[2]["label"])
	assert.Equal(t, "skip execution due to previous error", lines[2]["error"])
	assert.NotContains(t, lines[2], "exitCode")

	assert.Equal(t, "finished", lines[3]["event"])
	assert.Equal(t, "cancelled", lines[3]["status"])
	assert.InDelta(t, 0, lines[3]["durationMs"], 0, "never started, so no duration")

	assert.Equal(t, map[string]any{
		"event": "ready", "label": "a/svc", "path": []any{"a", "svc"}, "nodeId": "0/4",
		"type": "ServiceCommand", "time": "2026-01-02T03:04:05Z",
	}, lines[4])

	assert.Equal(t, "run_finished", lines[5]["event"])
	assert.Equal(t, "error", lines[5]["status"])
	assert.InDelta(t, 3000, lines[5]["durationMs"], 0)
}

func TestJSONLReporter_ZeroDurationIsKept(t *testing.T) {
	t.Parallel()

	buf := &bytes.Buffer{}
	r := NewJSONLReporter(buf)
	t0 := time.Now()

	r.Report(Event{Kind: KindStarted, NodeID: "x", LabelPath: []string{"x"}, Time: t0})
	r.Report(Event{
		Kind: KindFinished, NodeID: "x", LabelPath: []string{"x"}, Time: t0.Add(250 * time.Millisecond),
		Err: errors.New("x"),
	})

	lines := decodeLines(t, buf)
	require.Len(t, lines, 2)
	assert.Equal(t, "error", lines[1]["status"])
	assert.InDelta(t, 0, lines[1]["durationMs"], 0, "a result without timing is not given the time between events")
	assert.InDelta(t, 0, lines[1]["exitCode"], 0, "exitCode is present on finished events even when zero")
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestJSONLReporter_WriteError(t *testing.T) {
	t.Parallel()

	r := NewJSONLReporter(errWriter{})
	r.Report(Event{Kind: KindStarted, NodeID: "x", LabelPath: []string{"x"}, Time: time.Now()})
	require.Error(t, r.Err())
	assert.Contains(t, r.Err().Error(), "disk full")
}

type recordingReporter struct {
	events []Event
	closed bool
}

func (r *recordingReporter) Report(e Event) { r.events = append(r.events, e) }
func (r *recordingReporter) Close()         { r.closed = true }

func TestMultiReporter(t *testing.T) {
	t.Parallel()

	a, b := &recordingReporter{}, &recordingReporter{}
	m := NewMultiReporter(a, nil, b)

	m.Report(Event{Kind: KindStarted})
	m.Report(Event{Kind: KindFinished})
	m.Close()

	assert.Len(t, a.events, 2)
	assert.Len(t, b.events, 2)
	assert.True(t, a.closed)
	assert.True(t, b.closed)
}
