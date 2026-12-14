// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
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

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	return parseEvents(t, data)
}

func parseEvents(t *testing.T, data []byte) []progress.JSONEvent {
	t.Helper()

	var events []progress.JSONEvent

	sc := bufio.NewScanner(bytes.NewReader(data))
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

// TestRun_EventsToStdout checks that with --events - stdout carries only the events, and the logs
// and the results tree are not mixed in.
func TestRun_EventsToStdout(t *testing.T) {
	t.Cleanup(func() { ctxlog.SetOutput(os.Stdout) })

	dir := t.TempDir()
	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(eventsWorkflow), 0o600))

	var factory commands.CommanderFactory = commandregistry.New(serialcommand.Register, shellcommand.Register)

	ctx := ctxlog.New(context.Background(), ctxlog.DefaultLogger)
	ctx = context.WithValue(ctx, commands.FactoryContextKey{}, factory)

	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	cmd := NewRunCmd()
	cmd.Writer = stdout
	cmd.ErrWriter = stderr
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	// --var is ignored for YAML, and the warning about it is logged before the run starts.
	err := cmd.Run(ctx, []string{"run", "-f", cfg, "--events", "-", "--var", "unused=1"})
	require.Error(t, err)

	checkEvents(t, parseEvents(t, stdout.Bytes()))
	assert.Contains(t, stderr.String(), "were ignored", "logs from before the run go to stderr")
	assert.Contains(t, stderr.String(), "Some commands failed", "logs go to stderr")
	assert.NotContains(t, stdout.String(), "✗", "the results tree is not shown")
}

func TestRun_EventsToStdoutWithTUI(t *testing.T) {
	t.Cleanup(func() { ctxlog.SetOutput(os.Stdout) })

	for _, target := range []string{"-", "1", "01"} {
		_, err := runCommand(t, "-f", "./testdata/hcl", "--events", target, "--tui")
		require.Error(t, err, target)
	}
}

func Test_eventsToStdout(t *testing.T) {
	t.Parallel()

	for target, want := range map[string]bool{
		"-": true, "1": true, "01": true, "001": true, "2": false, "3": false, "events.jsonl": false, "1.jsonl": false,
	} {
		assert.Equal(t, want, eventsToStdout(target), target)
	}
}

// TestRun_EventsWriteFailure checks that a run whose events could not be written fails,
// even when every command succeeds.
func TestRun_EventsWriteFailure(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, r.Close())

	defer w.Close()

	output, err := runCommand(t, "-f", "./testdata/hcl", "--events", strconv.Itoa(int(w.Fd())))
	require.Error(t, err, output)
	assert.Contains(t, output, "✓ HCL Test", "the results are still shown")
}

const outputWorkflow = `name: Output
commands:
  - type: shell
    name: talk
    command_line: 'echo "token $PORCH_EVENTS_SECRET"; echo warn >&2'
`

// TestRun_EventsOutput checks that --events-output adds output events, masked and before the
// command's finished event, and that without it there are none.
func TestRun_EventsOutput(t *testing.T) {
	const secret = "events-output-secret-31337"

	t.Setenv("PORCH_EVENTS_SECRET", secret)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "workflow.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte(outputWorkflow), 0o600))

	run := func(extra ...string) []progress.JSONEvent {
		t.Helper()

		eventsPath := filepath.Join(t.TempDir(), "events.jsonl")
		args := append([]string{"-f", cfg, "--mask-env", "PORCH_EVENTS_SECRET", "--events", eventsPath}, extra...)

		output, err := runCommand(t, args...)
		require.NoError(t, err, output)

		data, err := os.ReadFile(eventsPath)
		require.NoError(t, err)
		assert.NotContains(t, string(data), secret)

		return parseEvents(t, data)
	}

	for _, ev := range run() {
		assert.NotEqual(t, progress.JSONEventOutput, ev.Event, "no output events without --events-output")
	}

	var (
		stdout, stderr string
		finished       bool
		talkID         string
	)

	for _, ev := range run("--events-output") {
		if ev.Label != "Output/talk" {
			continue
		}

		require.NotEmpty(t, ev.NodeID)

		if talkID == "" {
			talkID = ev.NodeID
		}

		assert.Equal(t, talkID, ev.NodeID)

		switch ev.Event {
		case progress.JSONEventOutput:
			assert.False(t, finished, "output after the finished event")

			switch ev.Stream {
			case "stdout":
				stdout += ev.Data
			case "stderr":
				stderr += ev.Data
			default:
				t.Errorf("unexpected stream %q", ev.Stream)
			}
		case progress.JSONEventFinished:
			finished = true
		}
	}

	assert.True(t, finished)
	assert.Equal(t, "token ***\n", stdout)
	assert.Equal(t, "warn\n", stderr)
}

func TestRun_EventsOutputNeedsEvents(t *testing.T) {
	output, err := runCommand(t, "-f", "./testdata/hcl", "--events-output")
	require.Error(t, err, output)
	assert.NotContains(t, output, "HCL Test", "nothing runs")
}
