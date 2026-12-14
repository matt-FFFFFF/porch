// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResults_WriteJSON(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	res := Results{{
		Label:      "root",
		Type:       SerialBatchType,
		Status:     ResultStatusTimedOut,
		ExitCode:   -1,
		Error:      errors.New("timed out"),
		StartedAt:  start,
		FinishedAt: start.Add(1500 * time.Millisecond),
		Duration:   1500 * time.Millisecond,
		Children: Results{
			{Label: "child", Type: OSCommandType, Status: ResultStatusSuccess, StdOut: []byte("out\n"), LogFile: "x.log"},
			{Label: "skipped", Status: ResultStatusSkipped},
		},
	}}

	buf := &bytes.Buffer{}
	require.NoError(t, res.WriteJSON(buf))

	var doc map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &doc))
	assert.Equal(t, "timed-out", doc["status"])

	root := doc["results"].([]any)[0].(map[string]any)
	assert.Equal(t, "root", root["label"])
	assert.Equal(t, []any{"root"}, root["path"])
	assert.Equal(t, "timed-out", root["status"])
	assert.InDelta(t, -1, root["exitCode"], 0)
	assert.Equal(t, "timed out", root["error"])
	assert.Equal(t, "2026-01-02T03:04:05Z", root["startedAt"])
	assert.Equal(t, "2026-01-02T03:04:06.5Z", root["finishedAt"])
	assert.InDelta(t, 1500, root["durationMs"], 0)

	children := root["children"].([]any)
	child := children[0].(map[string]any)
	assert.Equal(t, []any{"root", "child"}, child["path"])
	assert.Equal(t, "out\n", child["stdout"])
	assert.Equal(t, "x.log", child["logFile"])

	skipped := children[1].(map[string]any)
	assert.Equal(t, "skipped", skipped["status"])
	assert.NotContains(t, skipped, "startedAt", "results that never started have no times")
	assert.NotContains(t, skipped, "finishedAt")
}

func TestResults_OverallStatus(t *testing.T) {
	t.Parallel()

	assert.Equal(t, ResultStatusUnknown, Results{}.OverallStatus())
	assert.Equal(t, ResultStatusWarning, Results{{Status: ResultStatusWarning}}.OverallStatus())
	assert.Equal(t, ResultStatusError, Results{
		{Status: ResultStatusSuccess}, {Status: ResultStatusError}, {Status: ResultStatusCancelled},
	}.OverallStatus())
	assert.Equal(t, ResultStatusTimedOut, Results{
		{Status: ResultStatusSkipped}, {Status: ResultStatusTimedOut},
	}.OverallStatus())
}

func TestResult_GobKeepsTimes(t *testing.T) {
	t.Parallel()

	start := time.Now().Round(0)
	in := Results{{Label: "x", Status: ResultStatusSuccess, StartedAt: start,
		FinishedAt: start.Add(time.Second), Duration: time.Second}}

	buf := &bytes.Buffer{}
	require.NoError(t, in.WriteBinary(buf))

	var out Results
	require.NoError(t, gob.NewDecoder(buf).Decode(&out))
	require.Len(t, out, 1)
	assert.True(t, start.Equal(out[0].StartedAt))
	assert.True(t, start.Add(time.Second).Equal(out[0].FinishedAt))
	assert.Equal(t, time.Second, out[0].Duration)
}

// legacyGobResult is gobResult as it was before the timing fields were added.
type legacyGobResult struct {
	ExitCode int
	Status   ResultStatus
	Label    string
}

func TestResult_GobDecodesResultsWithoutTimes(t *testing.T) {
	t.Parallel()

	buf := &bytes.Buffer{}
	require.NoError(t, gob.NewEncoder(buf).Encode(legacyGobResult{ExitCode: 3, Status: ResultStatusError, Label: "old"}))

	var r Result
	require.NoError(t, r.GobDecode(buf.Bytes()))
	assert.Equal(t, "old", r.Label)
	assert.Equal(t, 3, r.ExitCode)
	assert.True(t, r.StartedAt.IsZero())
	assert.Zero(t, r.Duration)
}

func jsonNames(t reflect.Type) map[string]bool {
	names := make(map[string]bool)

	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		names[name] = true
	}

	return names
}

// TestJSONSchemaShared checks that the JSON results and the progress events use the same field
// names and status strings.
func TestJSONSchemaShared(t *testing.T) {
	t.Parallel()

	results := jsonNames(reflect.TypeFor[JSONResult]())
	events := jsonNames(reflect.TypeFor[progress.JSONEvent]())

	for _, name := range []string{"label", "path", "type", "status", "exitCode", "error", "durationMs"} {
		assert.True(t, results[name], "JSONResult has no %q field", name)
		assert.True(t, events[name], "progress.JSONEvent has no %q field", name)
	}

	for _, status := range []ResultStatus{
		ResultStatusSuccess, ResultStatusWarning, ResultStatusError, ResultStatusTimedOut, ResultStatusCancelled,
	} {
		t.Run(status.String(), func(t *testing.T) {
			t.Parallel()

			buf := &bytes.Buffer{}
			rep := progress.NewJSONLReporter(buf)
			r := &Result{Label: "x", Type: OSCommandType, Status: status, Duration: 42 * time.Millisecond}
			cmd := &OSCommand{BaseCommand: NewBaseCommand("x", ".", RunOnAlways, nil, nil)}
			cmd.SetProgressReporter(rep)

			reportFinished(context.Background(), cmd, Results{r})

			var ev progress.JSONEvent
			require.NoError(t, json.Unmarshal(buf.Bytes(), &ev))
			assert.Equal(t, progress.JSONEventFinished, ev.Event)
			assert.Equal(t, status.String(), ev.Status)
			assert.Equal(t, OSCommandType, ev.Type)
			require.NotNil(t, ev.DurationMs)
			assert.Equal(t, int64(42), *ev.DurationMs)
		})
	}

	buf := &bytes.Buffer{}
	skipped := &OSCommand{BaseCommand: NewBaseCommand("s", ".", RunOnAlways, nil, nil)}
	skipped.SetProgressReporter(progress.NewJSONLReporter(buf))
	reportSkipped(skipped, &Result{Label: "s", Status: ResultStatusSkipped}, "skipped")

	var ev progress.JSONEvent
	require.NoError(t, json.Unmarshal(buf.Bytes(), &ev))
	assert.Equal(t, ResultStatusSkipped.String(), ev.Status)
}

func TestFormatDuration(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "<1ms", formatDuration(300*time.Microsecond))
	assert.Equal(t, "350ms", formatDuration(350*time.Millisecond+200*time.Microsecond))
	assert.Equal(t, "1.2s", formatDuration(1234*time.Millisecond))
	assert.Equal(t, "1m3.4s", formatDuration(63*time.Second+420*time.Millisecond))

	buf := &bytes.Buffer{}
	require.NoError(t, Results{{Label: "Build", Status: ResultStatusSuccess, Duration: 1200 * time.Millisecond}}.
		WriteText(buf))
	assert.Contains(t, buf.String(), "Build")
	assert.Contains(t, buf.String(), " (1.2s)")

	buf.Reset()
	require.NoError(t, Results{{Label: "Skipped", Status: ResultStatusSkipped}}.WriteText(buf))
	assert.NotContains(t, buf.String(), "(")
}

func TestRun_RecordsTimes(t *testing.T) {
	t.Parallel()

	sleep := func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
		time.Sleep(20 * time.Millisecond)
		return FunctionCommandReturn{}
	}
	fail := func(context.Context, string, ...string) FunctionCommandReturn {
		return FunctionCommandReturn{Err: errors.New("fail")}
	}

	batch := &SerialBatch{
		BaseCommand: NewBaseCommand("serial", ".", RunOnSuccess, nil, nil),
		Commands: []Runnable{
			&ParallelBatch{
				BaseCommand: NewBaseCommand("parallel", ".", RunOnSuccess, nil, nil),
				Commands: []Runnable{
					&FunctionCommand{BaseCommand: NewBaseCommand("a", ".", RunOnSuccess, nil, nil), Func: sleep},
					&FunctionCommand{BaseCommand: NewBaseCommand("b", ".", RunOnSuccess, nil, nil), Func: sleep},
				},
			},
			&FunctionCommand{BaseCommand: NewBaseCommand("fail", ".", RunOnSuccess, nil, nil), Func: fail},
			&FunctionCommand{BaseCommand: NewBaseCommand("skipped", ".", RunOnSuccess, nil, nil), Func: sleep},
		},
	}

	res := batch.Run(context.Background())
	require.Len(t, res, 1)

	var check func(r *Result)

	check = func(r *Result) {
		if r.Status == ResultStatusSkipped {
			assert.True(t, r.StartedAt.IsZero(), r.Label)
			assert.Zero(t, r.Duration, r.Label)

			return
		}

		assert.False(t, r.StartedAt.IsZero(), r.Label)
		assert.False(t, r.FinishedAt.Before(r.StartedAt), r.Label)
		assert.Equal(t, r.FinishedAt.Sub(r.StartedAt), r.Duration, r.Label)

		for _, c := range r.Children {
			check(c)

			if !c.StartedAt.IsZero() {
				assert.False(t, c.StartedAt.Before(r.StartedAt), "child %s started before its parent", c.Label)
			}
		}
	}
	check(res[0])

	parallel := res[0].Children[0]
	assert.GreaterOrEqual(t, parallel.Duration, 20*time.Millisecond)
	assert.Less(t, parallel.Duration, 200*time.Millisecond, "children run at the same time")
	assert.Equal(t, ResultStatusSkipped, res[0].Children[2].Status)
}
