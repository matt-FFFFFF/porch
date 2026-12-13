// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runWithEvents(t *testing.T, r Runnable) (Results, map[string][]progress.JSONEvent) {
	t.Helper()

	buf := &bytes.Buffer{}
	rep := progress.NewJSONLReporter(buf)
	r.SetProgressReporter(rep)

	res := r.Run(context.Background())

	require.NoError(t, rep.Err())

	byLabel := map[string][]progress.JSONEvent{}

	sc := bufio.NewScanner(buf)
	for sc.Scan() {
		var ev progress.JSONEvent
		require.NoError(t, json.Unmarshal(sc.Bytes(), &ev))
		byLabel[ev.Label] = append(byLabel[ev.Label], ev)
	}

	return res, byLabel
}

func eventNames(evs []progress.JSONEvent) []string {
	names := make([]string, len(evs))
	for i, ev := range evs {
		names[i] = ev.Event
	}

	return names
}

func TestEvents_NilFunctionCommand(t *testing.T) {
	t.Parallel()

	res, events := runWithEvents(t, &FunctionCommand{BaseCommand: NewBaseCommand("noop", ".", RunOnSuccess, nil, nil)})
	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, []string{"started", "finished"}, eventNames(events["noop"]))
	assert.Equal(t, "success", events["noop"][1].Status)
}

func TestEvents_ForEachEmptyAndFailedProvider(t *testing.T) {
	t.Parallel()

	empty := NewForEachCommand(NewBaseCommand("empty", ".", RunOnSuccess, nil, nil),
		func(context.Context, string) ([]string, error) { return nil, nil }, ForEachSerial, nil)
	res, events := runWithEvents(t, empty)
	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, []string{"started", "finished"}, eventNames(events["empty"]))

	failing := NewForEachCommand(NewBaseCommand("failing", ".", RunOnSuccess, nil, nil),
		func(context.Context, string) ([]string, error) { return nil, assert.AnError }, ForEachSerial, nil)
	res, events = runWithEvents(t, failing)
	require.Equal(t, ResultStatusError, res[0].Status)
	assert.Equal(t, []string{"started", "finished"}, eventNames(events["failing"]))
	assert.Equal(t, "error", events["failing"][1].Status)
}

// TestEvents_ForEachTimeoutAndStart checks that the result and the completion event of a foreach
// agree on a foreach timeout, and both include the time spent listing items.
func TestEvents_ForEachTimeoutAndStart(t *testing.T) {
	t.Parallel()

	slowItems := func(context.Context, string) ([]string, error) {
		time.Sleep(30 * time.Millisecond)
		return []string{"a"}, nil
	}

	block := &FunctionCommand{
		BaseCommand: NewBaseCommand("block", ".", RunOnSuccess, nil, nil),
		Func: func(ctx context.Context, _ string, _ ...string) FunctionCommandReturn {
			<-ctx.Done()
			return FunctionCommandReturn{Err: ctx.Err()}
		},
	}

	fe := NewForEachCommand(NewBaseCommand("each", ".", RunOnSuccess, nil, nil), slowItems, ForEachSerial,
		[]Runnable{block})
	fe.Timeout = 100 * time.Millisecond

	res, events := runWithEvents(t, fe)
	require.Len(t, res, 1)
	assert.Equal(t, ResultStatusTimedOut, res[0].Status)
	assert.GreaterOrEqual(t, res[0].Duration, 100*time.Millisecond, "the listing time is counted")

	evs := events["each (serial)"]
	require.NotEmpty(t, evs)

	last := evs[len(evs)-1]
	assert.Equal(t, "finished", last.Event)
	assert.Equal(t, res[0].Status.String(), last.Status, "the event agrees with the result")
	require.NotNil(t, last.DurationMs)
	assert.Equal(t, res[0].Duration.Milliseconds(), *last.DurationMs)
}
