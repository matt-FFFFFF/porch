// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"bytes"
	"errors"
	"io"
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

// summaryPlan is a serial root with an env, holding a command and a parallel batch whose test
// command changes the env and runs a script of several lines.
func summaryPlan(t *testing.T) *plan.Plan {
	t.Helper()

	shell := func(label, command string, env map[string]string) *plan.Node {
		n := planNode(plan.TypeShell, label)
		n.Spec = &plan.ShellSpec{CommandLine: command}
		n.Env = env

		return n
	}

	root := planNode(plan.TypeSerial, "pipeline",
		shell("build", "go build ./...", map[string]string{"GOFLAGS": "-mod=mod"}),
		planNode(plan.TypeParallel, "checks",
			shell("unit", "echo testing\ngo test ./...\necho done\nexit 2",
				map[string]string{"GOFLAGS": "-race", "TOKEN": "secret", "VERBOSE": "1"}),
			shell("vet", "go vet ./...", map[string]string{"GOFLAGS": "-mod=mod"}),
		),
	)
	root.Kids()[1].Env = map[string]string{"GOFLAGS": "-mod=mod", "CI": "true"}

	p, err := plan.Finalize("summary", []string{"TOKEN"}, root)
	require.NoError(t, err)

	return p
}

// failedRun sends the events of a run of summaryPlan in which unit fails, then says it is over.
func failedRun(m *Model) {
	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.ExitCode = 2
	unit.Cwd = "/work/secret"
	unit.Err = errors.New("exit status 2")
	unit.Diagnostic = "line 1"
	unit.Stderr = "line 1\n\x1b[31mline 2\x1b[0m\n\nline 3\tTAB\nline 4\nline 5\nline 6\nline 7 secret\n"

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", 0),
		fin("0", time.Second, runbatch.ResultStatusSuccess),
		ev(progress.KindStarted, "1/0", time.Second),
		ev(progress.KindStarted, "1/1", time.Second),
		fin("1/1", 2*time.Second, runbatch.ResultStatusSuccess),
		unit,
		fin("1", 3*time.Second, runbatch.ResultStatusError),
		fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError),
	)
	m.Update(runDoneMsg{})
}

// unitLabel is the label of the command that fails in summaryPlan.
const unitLabel = "unit"

func maskSecret(s string) string { return strings.ReplaceAll(s, "secret", "***") }

func TestState_FirstFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		events []progress.Event
		want   string // "" for none.
	}{
		{name: "none", events: []progress.Event{fin("0", time.Second, runbatch.ResultStatusSuccess)}},
		{
			name: "first command in plan order",
			events: []progress.Event{
				fin("3", time.Second, runbatch.ResultStatusError),
				fin("2/1", 2*time.Second, runbatch.ResultStatusError),
				fin("2", 2*time.Second, runbatch.ResultStatusError),
			},
			want: "2/1",
		},
		{
			name: "a command before a batch",
			events: []progress.Event{
				fin("1", time.Second, runbatch.ResultStatusError),
				fin("3", time.Second, runbatch.ResultStatusError),
			},
			want: "3",
		},
		{
			name:   "a batch when no command failed",
			events: []progress.Event{fin("1", time.Second, runbatch.ResultStatusError)},
			want:   "1",
		},
		{
			name:   "cancelled is not a failure",
			events: []progress.Event{fin("0", time.Second, runbatch.ResultStatusCancelled)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := NewState(testPlan(t), t0)
			for _, e := range tt.events {
				s.Apply(e)
			}

			n, ok := s.FirstFailure()
			if tt.want == "" {
				assert.False(t, ok)

				return
			}

			require.True(t, ok)
			assert.Equal(t, tt.want, n.ID)
		})
	}
}

func TestTailLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
		limit          int
	}{
		{name: "empty", in: "", want: "", limit: 3},
		{name: "last lines with text", in: "a\nb\n\n  \nc\nd\n", want: "b\nc\nd", limit: 3},
		{name: "ansi stripped", in: "\x1b[31mred\x1b[0m\n", want: "red", limit: 3},
		{name: "carriage returns", in: "10%\r50%\r100%\r\n", want: "100%", limit: 3},
		{name: "tabs", in: "a\tb", want: "a    b", limit: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tailLines(tt.in, tt.limit))
		})
	}
}

func TestEnvDiffText(t *testing.T) {
	t.Parallel()

	same := func(s string) string { return s }

	assert.Equal(t, "same as its batch", envDiffText(nil, same))
	assert.Equal(t, "+A=1  ~B=(masked)  -C", envDiffText([]plan.EnvChange{
		{Name: "A", Value: "1", Kind: plan.EnvAdded},
		{Name: "B", Masked: true, Kind: plan.EnvChanged},
		{Name: "C", Kind: plan.EnvRemoved},
	}, same))
	assert.Equal(t, `+A=one\ntwo\r  +B=***`, envDiffText([]plan.EnvChange{
		{Name: "A", Value: "one\ntwo\r", Kind: plan.EnvAdded},
		{Name: "B", Value: "x\nsecret", Kind: plan.EnvAdded},
	}, func(s string) string { return strings.ReplaceAll(s, "x\nsecret", "***") }), "masked before it is escaped")
}

// A multi-line error, cwd or env value takes as many rows as the summary counts, so the view fills
// the terminal and no more.
func TestModel_SummaryMultiLineFits(t *testing.T) {
	t.Parallel()

	p := summaryPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Env["MULTI"] = "one\ntwo\tthree"
		}
	}

	for _, height := range []int{16, 20, 40} {
		m := NewModel(p, t0)
		m.Update(tea.WindowSizeMsg{Width: 60, Height: height})

		unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
		unit.Cwd = "/work/a\nb"
		unit.Err = errors.Join(errors.New("first\tproblem"), errors.New("second problem"), errors.New("third"))
		send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
		m.Update(runDoneMsg{})

		view := m.View()
		assert.Contains(t, view, "First failure", height)
		assert.Len(t, strings.Split(view, "\n"), height, view)
		assert.Contains(t, view, `MULTI=one\ntwo`, height)

		if height == 40 {
			assert.Contains(t, view, "second problem")
			assert.Contains(t, view, "third")
		}
	}
}

func TestModel_SummaryMasksMaskEnv(t *testing.T) {
	t.Parallel()

	m := NewModel(summaryPlan(t), t0, WithMaskEnv([]string{"VERBOSE"}))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	failedRun(m)

	view := m.View()
	assert.Contains(t, view, "+VERBOSE=(masked)", "a variable --mask-env masks")
	assert.Contains(t, view, "+TOKEN=(masked)", "a variable the plan masks")
}

//nolint:paralleltest // The colour profile is global.
func TestView_Summary(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)

	m := NewModel(summaryPlan(t), t0, WithMask(maskSecret))
	m.now = func() time.Time { return t0.Add(3 * time.Second) }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	failedRun(m)

	view := m.View()
	assert.NotContains(t, view, "secret")
	assertGolden(t, "summary", view)
}

func TestModel_NoSummaryWithoutFailure(t *testing.T) {
	t.Parallel()

	m := NewModel(summaryPlan(t), t0, WithClipboard(new(bytes.Buffer)))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	send(m,
		fin("0", time.Second, runbatch.ResultStatusSuccess),
		fin(plan.RootID, time.Second, runbatch.ResultStatusSuccess),
	)
	m.Update(runDoneMsg{})

	assert.NotContains(t, m.View(), "First failure")

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	assert.Nil(t, cmd, "nothing to copy")
}

func TestModel_SummaryNeedsRoom(t *testing.T) {
	t.Parallel()

	m := NewModel(summaryPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	failedRun(m)

	assert.NotContains(t, m.View(), "First failure", "the tree keeps the room it needs")

	m.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	view := m.View()
	assert.Contains(t, view, "First failure")
	assert.Contains(t, view, "y copy the command and stderr", "the hint stays when lines are cut")
	assert.Len(t, strings.Split(view, "\n"), 16)
}

func TestModel_CopyFailure(t *testing.T) {
	t.Parallel()

	clip := new(bytes.Buffer)
	m := NewModel(summaryPlan(t), t0, WithMask(maskSecret), WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	failedRun(m)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)

	msg := cmd()
	assert.Equal(t, copiedMsg{}, msg)

	want := "echo testing\ngo test ./...\necho done\nexit 2\n\n" +
		"line 1\nline 2\n\nline 3\tTAB\nline 4\nline 5\nline 6\nline 7 ***"
	assert.Equal(t, ansi.SetSystemClipboard(want), clip.String())

	m.Update(msg)
	assert.Contains(t, m.View(), "copied to the clipboard")

	m.Update(copiedMsg{err: errors.New("broken pipe")})
	assert.Contains(t, m.View(), "copy failed: broken pipe")
}

// The summary fits the two-pane layout and the narrow one, where one pane shows at a time: the
// view is as high as the terminal.
//
//nolint:paralleltest // The colour profile is global.
func TestView_SummaryLayouts(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)

	for _, size := range []struct{ width, height int }{{120, 30}, {100, 24}, {89, 30}, {70, 20}, {60, 14}} {
		m := NewModel(summaryPlan(t), t0, WithMask(maskSecret))
		m.now = func() time.Time { return t0.Add(3 * time.Second) }
		m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		failedRun(m)

		view := m.View()
		assert.Len(t, strings.Split(view, "\n"), size.height, "%dx%d\n%s", size.width, size.height, view)
		assert.Contains(t, view, "First failure", "%dx%d", size.width, size.height)

		// A very short terminal leaves room for no output at all.
		if strings.Contains(view, "│stderr") {
			assert.Contains(t, view, "line 7 ***", "the end of stderr is kept at %dx%d", size.width, size.height)
		}

		for _, l := range strings.Split(view, "\n") {
			assert.LessOrEqual(t, lipgloss.Width(l), size.width, "%dx%d: %q", size.width, size.height, l)
		}

		if size.width == 70 {
			assertGolden(t, "summary_narrow", view)
		}
	}
}

// When the run fails, the first failure is selected and shown: the batches above it are expanded
// and a filter that hides it is cleared, so the output pane shows its output.
func TestModel_SummarySelectsFirstFailure(t *testing.T) {
	t.Parallel()

	m := NewModel(summaryPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Collapse the batch, then show only running nodes.
	m.selected, m.autoSelect = "1", false
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
	require.True(t, m.collapse["1"])
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("F")})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("F")})
	require.Equal(t, filterRunning, m.filter)

	failedRun(m)

	assert.Equal(t, "1/0", m.selected)
	assert.False(t, m.collapse["1"], "the batch above it is expanded")
	assert.Equal(t, filterAll, m.filter, "the filter that hid it is cleared")
	assert.Equal(t, "1/0", m.logNode, "the output pane shows its output")
	assert.True(t, m.keys.Copy.Enabled())
}

// Opening and closing the search, which takes the help's place, keeps the view as high as the
// terminal with the summary shown.
func TestModel_SummaryWithSearch(t *testing.T) {
	t.Parallel()

	for _, width := range []int{120, 70} {
		m := NewModel(summaryPlan(t), t0)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		failedRun(m)

		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
		require.True(t, m.searching)
		assert.Len(t, strings.Split(m.View(), "\n"), 24, "searching at %d", width)
		assert.Contains(t, m.View(), "First failure")

		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		assert.Len(t, strings.Split(m.View(), "\n"), 24, "after the search at %d", width)

		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		assert.Len(t, strings.Split(m.View(), "\n"), 24, "with the full help at %d", width)
	}
}

// The failure selected when the run is over shows its stored output, with stderr styled.
func TestModel_SummarySelectionStylesStderr(t *testing.T) {
	t.Parallel()

	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.ANSI)
	stderr := r.NewStyle().Foreground(lipgloss.Color("1"))

	stored := map[string][]progress.Event{
		"1/0": {
			{Kind: progress.KindOutput, NodeID: "1/0", Stream: progress.Stdout, Chunk: "testing\n"},
			{Kind: progress.KindOutput, NodeID: "1/0", Stream: progress.Stderr, Chunk: "FAIL secret\n"},
		},
	}

	m := NewModel(summaryPlan(t), t0, WithMask(maskSecret),
		WithOutput(func(id string) ([]progress.Event, int) { return stored[id], 0 }))
	m.styles.Stderr = stderr
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// vet starts last, so it is selected while the run goes on; unit's output arrives meanwhile.
	send(m, ev(progress.KindStarted, "1/0", 0), ev(progress.KindStarted, "1/1", 0))

	for _, e := range stored["1/0"] {
		send(m, e)
	}

	require.Equal(t, "1/1", m.selected)

	failedRun(m)

	require.Equal(t, "1/0", m.selected)

	lines := strings.Split(m.logView.View(), "\n")
	require.GreaterOrEqual(t, len(lines), 2)
	assert.True(t, strings.HasPrefix(lines[0], "testing"), lines[0])
	assert.True(t, strings.HasPrefix(lines[1], stderr.Render("FAIL ***")), "stderr is styled and masked: %q", lines[1])
}

// A root that failed alone, as a root foreach that cannot list its items does, is the failure the
// summary shows, though it has no row in the tree.
func TestModel_SummaryOfFailedRoot(t *testing.T) {
	t.Parallel()

	p, err := plan.Finalize("root foreach", nil, planNode(plan.TypeForEachDirectory, "each",
		planNode(plan.TypeShell, "lint"),
	))
	require.NoError(t, err)

	clip := new(bytes.Buffer)
	m := NewModel(p, t0, WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})

	root := fin(plan.RootID, time.Second, runbatch.ResultStatusError)
	root.Err = errors.New("listing directories: no such directory")
	send(m, root)
	m.Update(runDoneMsg{})

	n, ok := m.state.FirstFailure()
	require.True(t, ok)
	assert.Equal(t, plan.RootID, n.ID)

	view := m.View()
	assert.Contains(t, view, "Run failed: each")
	assert.Contains(t, view, "Run failed, see below")
	assert.Contains(t, view, "listing directories: no such directory")
	assert.Len(t, strings.Split(view, "\n"), 24)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, ansi.SetSystemClipboard("listing directories: no such directory"), clip.String())
}

// A line break in a label is escaped wherever the label is drawn on one row: the summary's title,
// the tree and the output pane's title. The view stays as high as the terminal.
func TestModel_SummaryLabelWithLineBreak(t *testing.T) {
	t.Parallel()

	p := summaryPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Label = "unit\nsecond line"
		}
	}

	for _, width := range []int{120, 70} {
		m := NewModel(p, t0)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		failedRun(m)

		view := m.View()
		assert.Len(t, strings.Split(view, "\n"), 24, view)
		assert.Contains(t, view, "First failure: checks › unit\\nsecond line")
		assert.Contains(t, view, "unit\\nsecond line (2s)")
	}
}

// The summary draws its values without terminal controls, and y copies the command as written,
// masked.
func TestModel_SummaryControlsAreNotDrawn(t *testing.T) {
	t.Parallel()

	osc := "\x1b]52;c;aGk=\x07"
	p := summaryPlan(t)

	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Label = "unit\x1b[2J"
			p.Nodes[i].Spec = &plan.ShellSpec{CommandLine: "printf '" + osc + "'\r\ngo test ./...\r\n"}
			p.Nodes[i].Env["X"] = "a\x1b]0;title\x07b"
		}
	}

	clip := new(bytes.Buffer)
	m := NewModel(p, t0, WithMask(maskSecret), WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.Stderr = "bad\r\x1b]52;c;aGk=\x07 secret\r\n"
	send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
	m.Update(runDoneMsg{})

	view := m.View()
	assert.Contains(t, view, "First failure")
	assert.NotContains(t, view, "\x1b]")
	assert.NotContains(t, view, "\x1b[2J")
	assert.NotContains(t, view, "\r")
	assert.Contains(t, view, "printf ''", "the whole sequence is removed")
	assert.Contains(t, view, "+X=ab")
	assert.Len(t, strings.Split(view, "\n"), 30)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, ansi.SetSystemClipboard("printf '"+osc+"'\r\ngo test ./...\r\n\n\nbad\r ***"), clip.String(),
		"the command as written and stderr without escape sequences, masked; OSC 52 carries them encoded")
}

// A masked value with white space at its end is masked before the copy is trimmed.
func TestModel_CopyMasksBeforeTrimming(t *testing.T) {
	t.Parallel()

	p := summaryPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Spec = &plan.ShellSpec{CommandLine: "login hunter22 "}
		}
	}

	mask := func(s string) string { return strings.ReplaceAll(s, "hunter22 ", "***") }

	clip := new(bytes.Buffer)
	m := NewModel(p, t0, WithMask(mask), WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.Stderr = "token hunter22 \n"
	send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
	m.Update(runDoneMsg{})

	assert.NotContains(t, m.View(), "hunter22")

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, ansi.SetSystemClipboard("login ***\n\ntoken ***"), clip.String())
}

// y copies the command verbatim, masked: trimming it could change what the shell runs.
func TestModel_CopyKeepsCommandVerbatim(t *testing.T) {
	t.Parallel()

	command := "  echo foo\\ "

	p := summaryPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Spec = &plan.ShellSpec{CommandLine: command}
		}
	}

	clip := new(bytes.Buffer)
	m := NewModel(p, t0, WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.Stderr = "boom\n"
	send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
	m.Update(runDoneMsg{})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, ansi.SetSystemClipboard(command+"\n\nboom"), clip.String())
}

// Removing a control or an escape sequence can join the parts of a masked value: what is drawn and
// copied is masked again afterwards.
func TestModel_SplitSecretsStayMasked(t *testing.T) {
	t.Parallel()

	mask := func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }

	p := summaryPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == unitLabel {
			p.Nodes[i].Label = "unit hunt\x07er22"
			p.Nodes[i].Spec = &plan.ShellSpec{CommandLine: "login hunt\x1b[0mer22"}
			p.Nodes[i].Env["PASS"] = "hunt\x07er22"
		}
	}

	clip := new(bytes.Buffer)
	m := NewModel(p, t0, WithMask(mask), WithClipboard(clip))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.Cwd = "/work/hunt\x07er22"
	unit.Stderr = "token hunt\x1b[31mer22\n"
	send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
	m.Update(runDoneMsg{})

	view := m.View()
	assert.Contains(t, view, "First failure: checks › unit ***")
	assert.Contains(t, view, "+PASS=***")
	assert.Contains(t, view, "login ***")
	assert.Contains(t, view, "token ***")
	assert.Contains(t, view, "/work/***")
	assert.NotContains(t, ansi.Strip(view), "hunter22")

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, ansi.SetSystemClipboard("login hunt\x1b[0mer22\n\ntoken ***"), clip.String(),
		"the command is copied as written, its secret not joined; stderr is stripped, then masked")
}

// The summary masks a node's stderr once, when it is picked, not on every frame: stderr can be
// megabytes long.
func TestModel_SummaryMasksStderrOnce(t *testing.T) {
	t.Parallel()

	big := strings.Repeat("noise line\n", 100000) + "the end secret\n"
	calls := 0
	mask := func(s string) string {
		if len(s) >= len(big)/2 {
			calls++
		}

		return maskSecret(s)
	}

	m := NewModel(summaryPlan(t), t0, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 20})

	unit := fin("1/0", 3*time.Second, runbatch.ResultStatusError)
	unit.Stderr = big
	send(m, unit, fin(plan.RootID, 3*time.Second, runbatch.ResultStatusError))
	m.Update(runDoneMsg{})

	picked := calls

	for range 3 {
		m.Update(tickMsg(t0))
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		_ = m.View()
	}

	assert.Equal(t, picked, calls, "no more masking of the whole stderr after it is picked")
	assert.Contains(t, m.View(), "the end ***")
}

// The copy's notice is drawn safely: masked, on one row.
func TestModel_CopyNoticeIsSafe(t *testing.T) {
	t.Parallel()

	m := NewModel(summaryPlan(t), t0, WithMask(maskSecret))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	failedRun(m)

	m.Update(copiedMsg{err: errors.New("write /dev/secret:\nbroken\x1b]52;c;aGk=\x07 pipe")})

	view := m.View()
	assert.Contains(t, view, "copy failed: write /dev/***:\\nbroken pipe")
	assert.NotContains(t, view, "secret")
	assert.NotContains(t, view, "\x1b]")
	assert.Len(t, strings.Split(view, "\n"), 30)
}
