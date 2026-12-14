// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCommandNode(t *testing.T) {
	path := []string{"build", "test"}
	name := "unit-tests"

	node := NewCommandNode(path, name)

	require.NotNil(t, node)
	assert.Equal(t, path, node.Path)
	assert.Equal(t, name, node.Name)
	assert.Equal(t, StatusPending, node.Status)
	assert.Nil(t, node.StartTime)
	assert.Nil(t, node.EndTime)
	assert.Empty(t, node.LastOutput)
	assert.Empty(t, node.ErrorMsg)
	assert.Empty(t, node.Children)
}

func TestCommandNode_UpdateStatus(t *testing.T) {
	node := NewCommandNode([]string{"test"}, "command")

	// Test setting to running
	node.UpdateStatus(StatusRunning)
	status, _, _, _, startTime, endTime := node.GetDisplayInfo()
	assert.Equal(t, StatusRunning, status)
	assert.NotNil(t, startTime)
	assert.Nil(t, endTime)

	// Test setting to success
	node.UpdateStatus(StatusSuccess)
	status, _, _, _, startTime, endTime = node.GetDisplayInfo()
	assert.Equal(t, StatusSuccess, status)
	assert.NotNil(t, startTime)
	assert.NotNil(t, endTime)
}

func TestCommandNode_UpdateOutput(t *testing.T) {
	node := NewCommandNode([]string{"test"}, "command")

	// Test single line output
	node.UpdateOutput("Single line output")
	_, _, output, _, _, _ := node.GetDisplayInfo()
	assert.Equal(t, "Single line output", output)

	// Test multi-line output (should keep only last line)
	node.UpdateOutput("Line 1\nLine 2\nLine 3")
	_, _, output, _, _, _ = node.GetDisplayInfo()
	assert.Equal(t, "Line 3", output)

	// Test with trailing whitespace
	node.UpdateOutput("   Trimmed line   \n")
	_, _, output, _, _, _ = node.GetDisplayInfo()
	assert.Equal(t, "Trimmed line", output)
}

func TestCommandNode_UpdateError(t *testing.T) {
	node := NewCommandNode([]string{"test"}, "command")

	errorMsg := "Something went wrong"
	node.UpdateError(errorMsg)

	_, _, _, errMsg, _, _ := node.GetDisplayInfo()
	assert.Equal(t, errorMsg, errMsg)
}

func TestModel_GetOrCreateNode(t *testing.T) {
	ctx := context.Background()
	model := NewModel(ctx)

	// Test creating new node
	path := []string{"build", "test"}
	name := "unit-tests"
	node := model.getOrCreateNode(path, name)

	require.NotNil(t, node)
	assert.Equal(t, path, node.Path)
	assert.Equal(t, name, node.Name)

	// Test getting existing node
	existingNode := model.getOrCreateNode(path, name)
	assert.Same(t, node, existingNode)

	// Verify it's in the nodeMap
	pathKey := pathToString(path)
	assert.Contains(t, model.nodeMap, pathKey)
	assert.Same(t, node, model.nodeMap[pathKey])
}

func TestModel_ProcessProgressEvent(t *testing.T) {
	ctx := context.Background()
	model := NewModel(ctx)

	commandPath := []string{"build", "test"}

	// Test EventStarted
	event := progress.Event{
		LabelPath: commandPath,
		Kind:      progress.KindStarted,
		Time:      time.Now(),
	}

	model.processProgressEvent(event)

	pathKey := pathToString(commandPath)
	node, exists := model.nodeMap[pathKey]
	require.True(t, exists)

	status, _, _, _, _, _ := node.GetDisplayInfo()
	assert.Equal(t, StatusRunning, status)

	// Test EventCompleted
	event = progress.Event{
		LabelPath: commandPath,
		Kind:      progress.KindFinished,
		Time:      time.Now(),
	}

	model.processProgressEvent(event)

	status, _, _, _, _, _ = node.GetDisplayInfo()
	assert.Equal(t, StatusSuccess, status)

	// Test EventFailed
	event = progress.Event{
		LabelPath: commandPath,
		Kind:      progress.KindFinished, Status: "error",
		Time: time.Now(),
		Err:  assert.AnError,
	}

	model.processProgressEvent(event)

	status, _, _, errMsg, _, _ := node.GetDisplayInfo()
	assert.Equal(t, StatusFailed, status)
	assert.Contains(t, errMsg, "assert.AnError")
}

func TestModel_SameLabelPathDifferentNodeIDs(t *testing.T) {
	// Two commands with the same name in the same batch get a node each (#72).
	model := NewModel(context.Background())

	path := []string{"root", "build", "test"}

	// The child reports before its batch, so the batch's node starts as a placeholder.
	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0/0", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0/1", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{LabelPath: path[:2], NodeID: "0", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0/0", Kind: progress.KindFinished})
	model.processProgressEvent(progress.Event{
		LabelPath: path, NodeID: "0/1", Kind: progress.KindFinished, Status: "error",
		Err: assert.AnError,
	})

	first := model.nodeMap[nodeKey(nil, "0/0")]
	second := model.nodeMap[nodeKey(nil, "0/1")]
	batch := model.nodeMap[nodeKey(nil, "0")]

	require.NotNil(t, first)
	require.NotNil(t, second)
	require.NotNil(t, batch)
	assert.NotSame(t, first, second)
	assert.Same(t, model.nodeMap[pathToString(path[:2])], batch, "the batch's event reuses its placeholder")
	assert.Len(t, batch.Children, 2)

	s1, _, _, _, _, _ := first.GetDisplayInfo()
	s2, _, _, _, _, _ := second.GetDisplayInfo()

	assert.Equal(t, StatusSuccess, s1)
	assert.Equal(t, StatusFailed, s2)
}

func TestTUIReporter(t *testing.T) {
	// This is a basic test since we can't easily test the full bubbletea integration
	reporter := &Reporter{}

	// Test that reporting on a nil program doesn't panic
	event := progress.Event{
		LabelPath: []string{"test"},
		Kind:      progress.KindStarted,
		Time:      time.Now(),
	}

	assert.NotPanics(t, func() {
		reporter.Report(event)
	})

	// Test close
	assert.NotPanics(t, func() {
		reporter.Close()
	})

	// Test that reporting after close doesn't panic
	assert.NotPanics(t, func() {
		reporter.Report(event)
	})
}

func TestPathToString(t *testing.T) {
	tests := []struct {
		name     string
		path     []string
		expected string
	}{
		{
			name:     "empty path",
			path:     []string{},
			expected: "",
		},
		{
			name:     "single element",
			path:     []string{"build"},
			expected: "build",
		},
		{
			name:     "multiple elements",
			path:     []string{"build", "test", "unit"},
			expected: "build/test/unit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := pathToString(tt.path)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func Test_formatColumn(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		width    int
		expected string
	}{
		{
			name:     "empty text, positive width",
			text:     "",
			width:    5,
			expected: "",
		},
		{
			name:     "text fits exactly",
			text:     "abc",
			width:    3,
			expected: "abc",
		},
		{
			name:     "text shorter than width, odd padding",
			text:     "hi",
			width:    5,
			expected: "hi",
		},
		{
			name:     "text shorter than width, even padding",
			text:     "ok",
			width:    4,
			expected: "ok",
		},
		{
			name:     "text longer than width, truncates with ellipsis",
			text:     "longtext",
			width:    6,
			expected: "lon...",
		},
		{
			name:     "text longer than width, width less than ellipsis",
			text:     "longtext",
			width:    2,
			expected: "lo",
		},
		{
			name:     "width is zero",
			text:     "abc",
			width:    0,
			expected: "",
		},
		{
			name:     "width is negative",
			text:     "abc",
			width:    -1,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatColumn(tt.text, tt.width)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestModel_FailureDiagnostic(t *testing.T) {
	model := NewModel(context.Background())
	path := []string{"cmd"}

	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "a", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{
		LabelPath: path, NodeID: "a", Kind: progress.KindFinished, Status: "error",
		Err: assert.AnError, Diagnostic: "missing file",
	})

	node := model.nodeMap[nodeKey(path, "a")]
	require.NotNil(t, node)

	_, _, _, errMsg, _, _ := node.GetDisplayInfo()
	assert.Equal(t, "missing file", errMsg, "stderr's first line is preferred over the error")
}

func TestModel_LabelsRefreshedFromLaterEvents(t *testing.T) {
	model := NewModel(context.Background())

	model.processProgressEvent(progress.Event{LabelPath: []string{"root"}, NodeID: ".", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{
		LabelPath: []string{"root", "use s3cret"}, NodeID: "a", Kind: progress.KindStarted,
	})
	// The value was masked after the node was made.
	model.processProgressEvent(progress.Event{
		LabelPath: []string{"root ***", "use ***"}, NodeID: "a", Kind: progress.KindFinished,
	})

	node := model.nodeMap[nodeKey(nil, "a")]
	require.NotNil(t, node)

	_, name, _, _, _, _ := node.GetDisplayInfo()
	assert.Equal(t, "use ***", name)

	root := model.nodeMap[nodeKey(nil, ".")]
	require.NotNil(t, root)

	_, rootName, _, _, _, _ := root.GetDisplayInfo()
	assert.Equal(t, "root ***", rootName, "the batch above is refreshed too")
}

func TestModel_OutputEventKeepsLastLine(t *testing.T) {
	model := NewModel(context.Background())
	path := []string{"root", "build"}

	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0", Kind: progress.KindStarted})
	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0", Kind: progress.KindOutput,
		Chunk: "compiling a\ncompiling b\n\n"})

	node := model.nodeMap[nodeKey(nil, "0")]
	require.NotNil(t, node)

	_, _, output, _, _, _ := node.GetDisplayInfo()
	assert.Equal(t, "compiling b", output, "the last line with text in it")

	model.processProgressEvent(progress.Event{LabelPath: path, NodeID: "0", Kind: progress.KindOutput, Chunk: "\n  \n"})

	_, _, output, _, _, _ = node.GetDisplayInfo()
	assert.Equal(t, "compiling b", output, "a chunk without text keeps the line shown")
}

func TestModel_OutputEventContinuesLine(t *testing.T) {
	model := NewModel(context.Background())
	path := []string{"root", "build"}

	report := func(stream progress.Stream, chunk string) string {
		t.Helper()

		model.processProgressEvent(progress.Event{
			LabelPath: path, NodeID: "0", Kind: progress.KindOutput, Stream: stream, Chunk: chunk,
		})

		node := model.nodeMap[nodeKey(nil, "0")]
		require.NotNil(t, node)

		_, _, output, _, _, _ := node.GetDisplayInfo()

		return output
	}

	// printf 'compiling '; sleep 0.2; printf 'module\n' gives two chunks.
	assert.Equal(t, "compiling", report(progress.Stdout, "compiling "))
	assert.Equal(t, "compiling module", report(progress.Stdout, "module\n"), "the second chunk continues the line")
	assert.Equal(t, "next", report(progress.Stdout, "next"), "a finished line is not continued")

	// Each stream has its own unfinished line.
	assert.Equal(t, "warn", report(progress.Stderr, "warn"))
	assert.Equal(t, "next step", report(progress.Stdout, " step\n"))
	assert.Equal(t, "warning", report(progress.Stderr, "ing\n"))
}

func TestCommandNode_AppendOutputKeepsPartialLineBounded(t *testing.T) {
	node := NewCommandNode([]string{"test"}, "command")

	node.AppendOutput(progress.Stdout, strings.Repeat("x", 3*maxPartialLine))
	node.AppendOutput(progress.Stdout, "y\n")

	_, _, output, _, _, _ := node.GetDisplayInfo()
	assert.Equal(t, strings.Repeat("x", maxPartialLine)+"y", output, "only the end of a long line is kept")
	assert.Empty(t, node.partial[progress.Stdout])
}

func TestLastNonEmptyLine(t *testing.T) {
	t.Parallel()

	for chunk, want := range map[string]string{
		"":                      "",
		"\n\n":                  "",
		"one":                   "one",
		"one\ntwo\n":            "two",
		"one\n  two  \n \n":     "two",
		"10%\r50%\r100%\n":      "100%",
		"10%\r50%\r100%\r\n":    "100%",
		"10%\r50%\r100%\r":      "100%",
		"done\r   \n":           "done",
		"\x1b[32mok\x1b[0m\n":   "\x1b[32mok\x1b[0m",
		"first\n\npartial line": "partial line",
	} {
		assert.Equal(t, want, lastNonEmptyLine(chunk), "%q", chunk)
	}
}
