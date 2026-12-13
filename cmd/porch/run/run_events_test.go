// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package run

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const eventsWorkflow = `name: Events
commands:
  - type: shell
    name: ok
    command_line: 'echo hi'
  - type: shell
    name: fails
    command_line: 'echo bad >&2; exit 3'
  - type: shell
    name: never
    command_line: 'echo never'
`

func readEvents(t *testing.T, path string) []progress.JSONEvent {
	t.Helper()

	f, err := os.Open(path)
	require.NoError(t, err)

	defer f.Close()

	var events []progress.JSONEvent

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev progress.JSONEvent
		require.NoError(t, json.Unmarshal(sc.Bytes(), &ev), sc.Text())
		events = append(events, ev)
	}

	return events
}

// checkEvents checks that the events alone describe the run: every started command finishes,
// and the last event is run_finished with the overall status.
func checkEvents(t *testing.T, events []progress.JSONEvent) {
	t.Helper()

	require.NotEmpty(t, events)

	open := map[string]bool{}
	byLabel := map[string]progress.JSONEvent{}

	for _, ev := range events[:len(events)-1] {
		switch ev.Event {
		case progress.JSONEventStarted:
			open[ev.Label] = true
		case progress.JSONEventFinished:
			assert.True(t, open[ev.Label], "%s finished without starting", ev.Label)
			delete(open, ev.Label)
		}

		byLabel[ev.Label] = ev
	}

	assert.Empty(t, open, "commands that never finished")

	last := events[len(events)-1]
	assert.Equal(t, progress.JSONEventRunFinished, last.Event)
	assert.Equal(t, "error", last.Status)

	assert.Equal(t, "success", byLabel["Events/ok"].Status)
	assert.Equal(t, "error", byLabel["Events/fails"].Status)
	require.NotNil(t, byLabel["Events/fails"].ExitCode)
	assert.Equal(t, 3, *byLabel["Events/fails"].ExitCode)
	assert.Equal(t, progress.JSONEventSkipped, byLabel["Events/never"].Event)
	assert.Equal(t, "skipped", byLabel["Events/never"].Status)
	assert.Equal(t, runbatch.OSCommandType, byLabel["Events/ok"].Type)
}

func TestRun_EventsFileAndJSONOut(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(eventsWorkflow), 0o600))

	eventsPath := filepath.Join(dir, "events.jsonl")
	outPath := filepath.Join(dir, "results.JSON")

	output, err := runCommand(t, "-f", cfg, "--events", eventsPath, "--out", outPath)
	require.Error(t, err, output)

	checkEvents(t, readEvents(t, eventsPath))

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)

	var doc runbatch.JSONResults
	require.NoError(t, json.Unmarshal(data, &doc), "a .JSON file name gets JSON results")
	assert.Equal(t, "error", doc.Status)
	require.Len(t, doc.Results, 1)

	root := doc.Results[0]
	assert.Equal(t, "Events", root.Label)
	require.Len(t, root.Children, 3)
	assert.Equal(t, "fails", root.Children[1].Label)
	assert.Equal(t, 3, root.Children[1].ExitCode)
	assert.Equal(t, "bad\n", root.Children[1].StdErr)
	assert.NotNil(t, root.Children[1].StartedAt)
	assert.Nil(t, root.Children[2].StartedAt, "skipped commands have no start time")
}

func TestRun_EventsFileDescriptor(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(eventsWorkflow), 0o600))

	eventsPath := filepath.Join(dir, "events.jsonl")
	f, err := os.Create(eventsPath)
	require.NoError(t, err)

	defer f.Close()

	output, err := runCommand(t, "-f", cfg, "--events", strconv.Itoa(int(f.Fd())))
	require.Error(t, err, output)

	checkEvents(t, readEvents(t, eventsPath))

	// porch does not close a descriptor it was given.
	_, err = f.Stat()
	require.NoError(t, err)
}

func TestRun_EventsBadTarget(t *testing.T) {
	_, err := runCommand(t, "-f", "./testdata/hcl", "--events", filepath.Join(t.TempDir(), "missing", "events.jsonl"))
	require.Error(t, err)

	_, err = runCommand(t, "-f", "./testdata/hcl", "--events", "987654")
	require.Error(t, err)
}
