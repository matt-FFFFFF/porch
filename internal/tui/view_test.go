// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildLabel is the label of testPlan's first command.
const buildLabel = "build"

var update = flag.Bool("update", false, "update the golden files")

// testModel returns a model of a run of p, sized width by height, whose clock is at t0+at.
func testModel(t *testing.T, p *plan.Plan, at *time.Duration) *Model {
	t.Helper()

	lipgloss.SetColorProfile(termenv.Ascii)

	m := NewModel(p, t0)
	m.now = func() time.Time { return t0.Add(*at) }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	return m
}

// send delivers events to the model, then the redraw of the log pane they ask for.
func send(m *Model, events ...progress.Event) {
	for _, e := range events {
		m.Update(eventMsg{event: e})
	}

	m.Update(logRenderMsg{})
}

// assertGolden compares the view with testdata/<name>.golden; go test -update rewrites it.
func assertGolden(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", name+".golden")

	if *update {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o600))
	}

	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

//nolint:paralleltest // The colour profile is global.
func TestView_InitialPlan(t *testing.T) {
	at := time.Duration(0)
	m := testModel(t, testPlan(t), &at)

	assertGolden(t, "initial", m.View())
}

//nolint:paralleltest // The colour profile is global.
func TestView_MidRun(t *testing.T) {
	at := 3 * time.Second
	m := testModel(t, testPlan(t), &at)

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", 0),
		fin("0", 2*time.Second, runbatch.ResultStatusSuccess),
		ev(progress.KindStarted, "1", 2*time.Second),
		progress.Event{Kind: progress.KindExpanded, NodeID: "1", Items: []progress.Item{
			{NodeID: "1/0", Label: "[a]"},
			{NodeID: "1/1", Label: "[b]"},
		}},
		ev(progress.KindStarted, "1/0", 2*time.Second),
		ev(progress.KindStarted, "1/0/0", 2*time.Second),
		progress.Event{Kind: progress.KindOutput, NodeID: "1/0/0", Chunk: "checking files\n"},
	)

	assertGolden(t, "midrun", m.View())
}

//nolint:paralleltest // The colour profile is global.
func TestView_Finished(t *testing.T) {
	at := 9 * time.Second
	m := testModel(t, testPlan(t), &at)

	unit := fin("2/0", 6*time.Second, runbatch.ResultStatusError)
	unit.Err = errors.New("exit status 1")
	unit.Diagnostic = "FAIL: TestThing"

	skipped := ev(progress.KindSkipped, "3", 7*time.Second)
	skipped.Reason = "a previous command failed"

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", 0),
		fin("0", time.Second, runbatch.ResultStatusSuccess),
		progress.Event{Kind: progress.KindExpanded, NodeID: "1", Items: []progress.Item{{NodeID: "1/0", Label: "[a]"}}},
		ev(progress.KindStarted, "1/0/0", time.Second),
		fin("1/0/0", 2*time.Second, runbatch.ResultStatusSuccess),
		fin("1/0", 2*time.Second, runbatch.ResultStatusSuccess),
		fin("1", 2*time.Second, runbatch.ResultStatusSuccess),
		ev(progress.KindStarted, "2/0", 2*time.Second),
		ev(progress.KindStarted, "2/1", 2*time.Second),
		ev(progress.KindReady, "2/1", 3*time.Second),
		unit,
		fin("2/1", 6*time.Second, runbatch.ResultStatusSuccess),
		fin("2", 6*time.Second, runbatch.ResultStatusError),
		skipped,
		fin(plan.RootID, 7*time.Second, runbatch.ResultStatusError),
	)
	m.Update(runDoneMsg{})

	assertGolden(t, "finished", m.View())
}

//nolint:paralleltest // The colour profile is global.
func TestView_LogPane(t *testing.T) {
	at := 3 * time.Second
	m := testModel(t, testPlan(t), &at)

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", 0),
		progress.Event{Kind: progress.KindOutput, NodeID: "0", Chunk: "go build ./...\n\x1b[32mok\x1b[0m\tporch\n"},
		progress.Event{Kind: progress.KindOutput, NodeID: "0", Stream: progress.Stderr, Chunk: "warning: slow\n"},
		progress.Event{Kind: progress.KindOutput, NodeID: "0", Chunk: "50%\r100%"},
	)

	assertGolden(t, "logpane", m.View())
}

//nolint:paralleltest // The colour profile is global.
func TestView_Narrow(t *testing.T) {
	at := time.Second
	m := testModel(t, testPlan(t), &at)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", 0),
		progress.Event{Kind: progress.KindOutput, NodeID: "0", Chunk: "compiling\n"},
	)

	assertGolden(t, "narrow_tree", m.View())

	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	assertGolden(t, "narrow_log", m.View())
}

//nolint:paralleltest // The colour profile is global.
func TestView_FilterAndHelp(t *testing.T) {
	at := 9 * time.Second
	m := testModel(t, testPlan(t), &at)

	unit := fin("2/0", 6*time.Second, runbatch.ResultStatusError)
	unit.Diagnostic = "FAIL: TestThing"

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		fin("0", time.Second, runbatch.ResultStatusSuccess),
		ev(progress.KindStarted, "2/0", 2*time.Second),
		unit,
		fin("2", 6*time.Second, runbatch.ResultStatusError),
	)

	press(m, "F", "?")
	assertGolden(t, "filter_help", m.View())
}

func TestView_LongLabelsShowWhole(t *testing.T) {
	t.Parallel()

	const long = "a label long enough to need most of the tree pane"

	p := testPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == "deploy" {
			p.Nodes[i].Label = long
		}
	}

	m := NewModel(p, t0)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	assert.Contains(t, m.View(), long, "the detail column gives way to the labels")
}

func TestView_MasksPlanLabels(t *testing.T) {
	t.Parallel()

	p := testPlan(t)
	p.Name = "deploy secret"

	for i := range p.Nodes {
		if p.Nodes[i].Label == buildLabel {
			p.Nodes[i].Label = "build secret"
		}
	}

	// The first frame, drawn before any message.
	m := NewModel(p, t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "secret", "***") }))
	view := m.View()

	assert.NotContains(t, view, "secret")
	assert.Contains(t, view, "deploy ***")
	assert.Contains(t, view, "build ***")
}

func TestModel_QuitKey(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	require.NotNil(t, cmd)
	assert.Equal(t, tea.QuitMsg{}, cmd())
	assert.Equal(t, "Shutting down...\n", m.View())
}

func TestOneLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{name: "plain", in: "build", want: "build"},
		{name: "line breaks are shown escaped", in: "a\nb\r", want: `a\nb\r`},
		{name: "tabs become spaces", in: "a\tb", want: "a    b"},
		{name: "escape sequences are removed", in: "\x1b[31mred\x1b[0m\x1b[2K\x1b]52;c;eA==\x07", want: "red"},
		{name: "C0 and DEL are removed", in: "a\x07\x08\x7fb", want: "ab"},
		{name: "C1 is removed", in: "a\xc2\x85\xc2\x84b", want: "ab"},
		{name: "unicode is kept", in: "✅ ok", want: "✅ ok"},
		{name: "8-bit sequences are removed whole", in: "\x9b31mred\xc2\x9b2J \x9d52;c;eA==\x9cok", want: "red ok"},
		{name: "8-bit strings ended by BEL", in: "\x90q\x07ok", want: "ok"},
		{name: "colours are removed", in: "\x1b[31mred\x1b[0m", want: "red"},
		{name: "invalid UTF-8 is removed", in: "a\xffb", want: "ab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, oneLine(tt.in))
		})
	}
}

func TestModel_Safe(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0, WithMask(func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, "hunter22", "***"), "two\nlines", "###")
	}))

	assert.Equal(t, "pw=***", m.safe("pw=hunt\x1b[31mer22"), "split by a colour")
	assert.Equal(t, "pw=***", m.safe("pw=hunt\aer22"), "split by a control character")
	assert.Equal(t, `### and \n`, m.safe("two\nlines and \n"), "masked before line breaks are escaped")
}

func TestView_RootFailureIsSafe(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	root := fin(plan.RootID, time.Second, runbatch.ResultStatusError)
	root.Err = errors.New("listing: pw=hunt\x1b[31mer22\x1b[2K\nnext")
	send(m, root)
	m.Update(runDoneMsg{})

	// With room for the failure summary, it holds the error; without, the status line does.
	view := m.View()
	assert.NotContains(t, ansi.Strip(view), "hunter22")
	assert.NotContains(t, view, "\x1b[2K")
	assert.NotContains(t, view, "\x1b[31m")
	assert.Contains(t, ansi.Strip(view), "Run failed, see below")
	assert.Contains(t, ansi.Strip(view), "error    listing: pw=***")

	m.Update(tea.WindowSizeMsg{Width: 120, Height: 10})
	view = m.View()
	assert.NotContains(t, ansi.Strip(view), "hunter22")
	assert.NotContains(t, view, "\x1b[2K")
	assert.NotContains(t, view, "\x1b[31m")
	assert.Contains(t, ansi.Strip(view), `Run failed: listing: pw=***\nnext`)
}

func TestView_LabelsAndNameAreSafe(t *testing.T) {
	t.Parallel()

	p := testPlan(t)
	p.Name = "demo\x1b]52;c;eA==\x07"

	for i := range p.Nodes {
		if p.Nodes[i].Label == buildLabel {
			p.Nodes[i].Label = "build\x1b[2J\nhunt\x07er22"
		}
	}

	m := NewModel(p, t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	view := m.View()
	assert.NotContains(t, view, "\x1b]52")
	assert.NotContains(t, view, "\x1b[2J")
	assert.NotContains(t, view, "hunter22")
	assert.Contains(t, ansi.Strip(view), `build\n***`, "in the tree and the output pane's title")
}
