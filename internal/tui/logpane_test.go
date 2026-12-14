// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCleanLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{name: "plain", in: "hello", want: "hello"},
		{name: "carriage return redraws", in: "10%\r50%\r100%", want: "100%"},
		{name: "trailing carriage return", in: "done\r", want: "done"},
		{name: "tabs", in: "a\tb", want: "a    b"},
		{name: "colours are kept and reset", in: "\x1b[31mred\x1b[0m", want: "\x1b[31mred\x1b[0m" + ansi.ResetStyle},
		{name: "cursor movement is removed", in: "\x1b[2Kline\x1b[1A", want: "line"},
		{name: "titles are removed", in: "\x1b]0;title\x07text", want: "text"},
		{name: "strings ended by ST are removed", in: "\x1b]8;;url\x1b\\link", want: "link"},
		{name: "other escapes are removed", in: "\x1b7saved", want: "saved"},
		{name: "control characters are removed", in: "bell\x07\x08", want: "bell"},
		{name: "unfinished sequence", in: "text\x1b[3", want: "text"},
		{name: "lone escape", in: "text\x1b", want: "text"},
		{name: "unicode", in: "✅ ok", want: "✅ ok"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, cleanLine(tt.in))
		})
	}
}

func texts(lines []logLine) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.text)
	}

	return out
}

func TestLogBuffer_Append(t *testing.T) {
	t.Parallel()

	var b logBuffer

	b.append(progress.Stdout, "one\ntw")
	b.append(progress.Stderr, "oops")
	assert.Equal(t, []string{"one", "tw", "oops"}, texts(b.all()), "unfinished lines come last")

	b.append(progress.Stdout, "o\n")
	b.append(progress.Stderr, "!\n")
	assert.Equal(t, []string{"one", "two", "oops!"}, texts(b.all()))
	assert.Equal(t, []bool{false, false, true}, []bool{b.lines[0].stderr, b.lines[1].stderr, b.lines[2].stderr})
	assert.False(t, b.dropped)
}

func TestLogBuffer_KeepsTheEnd(t *testing.T) {
	t.Parallel()

	var b logBuffer

	b.append(progress.Stdout, strings.Repeat("line\n", maxLogLines)+"last\n")
	assert.Len(t, b.lines, maxLogLines)
	assert.Equal(t, "last", b.lines[maxLogLines-1].text)
	assert.True(t, b.dropped)

	b.append(progress.Stdout, strings.Repeat("x", 2*maxPartialLine))
	assert.Len(t, b.partial[progress.Stdout], maxPartialLine)
}

func out(id string, stream progress.Stream, chunk string) progress.Event {
	return progress.Event{Kind: progress.KindOutput, NodeID: id, Stream: stream, Chunk: chunk}
}

// fakeStore keeps output events like eventstore.Store, for WithOutput.
type fakeStore struct {
	events  map[string][]progress.Event
	dropped int
}

func (s *fakeStore) add(events ...progress.Event) {
	if s.events == nil {
		s.events = make(map[string][]progress.Event)
	}

	for _, e := range events {
		s.events[e.NodeID] = append(s.events[e.NodeID], e)
	}
}

func (s *fakeStore) output(id string) ([]progress.Event, int) {
	return s.events[id], s.dropped
}

func logText(m *Model) []string {
	return texts(m.log.all())
}

func TestModel_LogShowsStoredOutput(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))

	// build ran and wrote two chunks while another node was selected.
	written := []progress.Event{out("0", progress.Stdout, "compiling\n"), out("0", progress.Stdout, "linking\n")}
	store.add(written...)
	press(m, "j")
	send(m, written...)

	press(m, "k")
	assert.Equal(t, "0", m.logNode)
	assert.Equal(t, []string{"compiling", "linking"}, logText(m))
}

func TestModel_LogDoesNotRepeatOutputOnItsWay(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	press(m, "j")

	// The store has three chunks of build's output, but the model has only received the first:
	// the others are still on their way to it.
	chunks := []progress.Event{
		out("0", progress.Stdout, "one\n"), out("0", progress.Stdout, "two\n"), out("0", progress.Stdout, "three\n"),
	}
	store.add(chunks...)
	send(m, chunks[0])

	press(m, "k")
	assert.Equal(t, []string{"one"}, logText(m))

	send(m, chunks[1:]...)
	assert.Equal(t, []string{"one", "two", "three"}, logText(m))
}

func TestModel_LogWithDroppedOutput(t *testing.T) {
	t.Parallel()

	store := &fakeStore{dropped: 5}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	press(m, "j")

	store.add(out("0", progress.Stdout, "tail\n"))

	m.seen["0"] = 6
	press(m, "k")

	assert.Equal(t, []string{"tail"}, logText(m))
	assert.Contains(t, m.View(), "older output dropped")
}

func TestModel_LogWithoutStore(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)

	send(m, out("1/0", progress.Stdout, "not shown\n"), out("0", progress.Stderr, "shown\n"))
	assert.Equal(t, []string{"shown"}, logText(m), "only the selected node's output arrives without a store")
}

// longRun returns a model whose selected command, build, has written n numbered lines.
func longRun(t *testing.T, n int) *Model {
	t.Helper()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}

	send(m, ev(progress.KindStarted, "0", 0), out("0", progress.Stdout, b.String()))

	return m
}

func TestModel_Follow(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)
	require.True(t, m.follow)
	assert.True(t, m.logView.AtBottom(), "following shows the end")

	press(m, "tab", "k")
	assert.False(t, m.follow, "scrolling up stops following")

	send(m, out("0", progress.Stdout, "more\n"))
	assert.False(t, m.logView.AtBottom(), "new output does not move the pane")

	press(m, "f")
	assert.True(t, m.follow)
	assert.True(t, m.logView.AtBottom())

	press(m, "f")
	assert.False(t, m.follow, "f toggles")

	press(m, "G")
	assert.True(t, m.follow, "scrolling to the end follows again")
}

func TestModel_Search(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)

	press(m, "/")
	require.True(t, m.searching)
	assert.Equal(t, paneLog, m.focus)

	press(m, "l", "i", "n", "e", " ", "2")
	assert.Contains(t, m.View(), "/line 2", "the search shows as it is typed")

	press(m, "enter")
	require.False(t, m.searching)
	assert.Equal(t, "line 2", m.query)
	// line 2, then line 20 to line 29.
	require.Len(t, m.matches, 11)
	assert.False(t, m.follow)

	press(m, "n")
	first := m.match

	press(m, "N")
	assert.Equal(t, (first+len(m.matches)-1)%len(m.matches), m.match)

	line := m.matches[m.match]
	assert.GreaterOrEqual(t, line, m.logView.YOffset)
	assert.Less(t, line, m.logView.YOffset+m.logView.Height, "the match is in view")
	assert.Contains(t, m.logTitle(), fmt.Sprintf("/line 2 %d/11", m.match+1))
}

func TestModel_SearchWraps(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)
	m.query = "line 1"

	m.firstMatch()
	require.Len(t, m.matches, 11) // line 1, and line 10 to line 19.

	m.match = len(m.matches) - 1
	press(m, "n")
	assert.Equal(t, 0, m.match)

	press(m, "N")
	assert.Equal(t, len(m.matches)-1, m.match)
}

func TestModel_SearchCancel(t *testing.T) {
	t.Parallel()

	m := longRun(t, 5)

	press(m, "/", "x", "esc")
	assert.False(t, m.searching)
	assert.Empty(t, m.query)

	press(m, "q")
	assert.True(t, m.quitting, "keys are the model's again")
}

func TestModel_LogMasksOutput(t *testing.T) {
	t.Parallel()

	p := testPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == "build" {
			p.Nodes[i].Label = "build secret"
		}
	}

	m := NewModel(p, t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "secret", "***") }))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", time.Second),
		out("0", progress.Stdout, "token=secret\n"),
	)

	view := m.View()
	assert.NotContains(t, view, "secret")
	assert.Contains(t, view, "token=***")
	assert.Contains(t, ansi.Strip(m.logTitle()), "build ***")

	m.query = "secret"
	m.firstMatch()
	assert.Empty(t, m.matches, "searches see the masked output")
}
