// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keyMsg returns the message of a key, by its name as key.Binding names it.
func keyMsg(k string) tea.KeyMsg {
	switch k {
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "end":
		return tea.KeyMsg{Type: tea.KeyEnd}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
	}
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		m.Update(keyMsg(k))
	}
}

// rowIDs returns the IDs of the rows of the tree as shown.
func rowIDs(m *Model) []string {
	out := make([]string, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r.node.ID)
	}

	return out
}

// finishedModel returns a model of a run of testPlan where unit failed, db was cancelled and
// deploy was skipped, with lint still running under the foreach.
func finishedModel(t *testing.T) *Model {
	t.Helper()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		fin("0", time.Second, runbatch.ResultStatusSuccess),
		progress.Event{Kind: progress.KindExpanded, NodeID: "1", Items: []progress.Item{{NodeID: "1/0", Label: "[a]"}}},
		ev(progress.KindStarted, "1/0", time.Second),
		ev(progress.KindStarted, "1/0/0", time.Second),
		ev(progress.KindStarted, "2/0", 2*time.Second),
		fin("2/0", 3*time.Second, runbatch.ResultStatusError),
		fin("2/1", 3*time.Second, runbatch.ResultStatusCancelled),
		fin("2", 3*time.Second, runbatch.ResultStatusError),
	)

	return m
}

func TestModel_Navigation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		keys      []string
		selected  string
		collapsed []string
		rows      []string
	}{
		{name: "first row", selected: "0"},
		{name: "down", keys: []string{"j", "down"}, selected: "1/0"},
		{name: "down stops at the end", keys: []string{"G", "j"}, selected: "3"},
		{name: "up stops at the start", keys: []string{"j", "k", "up", "k"}, selected: "0"},
		{name: "end", keys: []string{"end"}, selected: "3"},
		{
			name: "collapse a batch", keys: []string{"j", "h"}, selected: "1", collapsed: []string{"1"},
			rows: []string{"0", "1", "2", "2/0", "2/1", "3"},
		},
		{name: "collapse a command selects its batch", keys: []string{"j", "j", "h"}, selected: "1"},
		{name: "expand a collapsed batch", keys: []string{"j", "h", "l"}, selected: "1"},
		{name: "expand an expanded batch selects its first node", keys: []string{"j", "l"}, selected: "1/0"},
		{name: "space toggles", keys: []string{"j", "j", "j", " "}, selected: "2", collapsed: []string{"2"}},
		{name: "space toggles back", keys: []string{"j", "j", "j", " ", " "}, selected: "2"},
		{name: "moving below a collapsed batch", keys: []string{"j", "h", "j"}, selected: "2", collapsed: []string{"1"}},
		{name: "a command does not expand", keys: []string{"l"}, selected: "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := NewModel(testPlan(t), t0)
			press(m, tt.keys...)

			assert.Equal(t, tt.selected, m.selected)

			var collapsed []string

			for id, c := range m.collapse {
				if c {
					collapsed = append(collapsed, id)
				}
			}

			assert.ElementsMatch(t, tt.collapsed, collapsed)

			if tt.rows != nil {
				assert.Equal(t, tt.rows, rowIDs(m))
			}
		})
	}
}

func TestModel_SelectionFollowsStartedCommands(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)

	send(m, ev(progress.KindStarted, plan.RootID, 0), ev(progress.KindStarted, "0", 0))
	assert.Equal(t, "0", m.selected)

	send(m, ev(progress.KindStarted, "2", 0), ev(progress.KindStarted, "2/0", 0))
	assert.Equal(t, "2/0", m.selected, "a batch starting does not take the selection")

	press(m, "k")
	send(m, ev(progress.KindStarted, "2/1", 0))
	assert.Equal(t, "2", m.selected, "the selection stays once the user moved it")
}

func TestModel_Filter(t *testing.T) {
	t.Parallel()

	m := finishedModel(t)

	assert.Equal(t, []string{"0", "1", "1/0", "1/0/0", "2", "2/0", "2/1", "3"}, rowIDs(m))

	press(m, "F")
	assert.Equal(t, filterFailed, m.filter)
	assert.Equal(t, []string{"2", "2/0", "2/1"}, rowIDs(m))
	assert.Contains(t, m.View(), "showing failed")

	press(m, "F")
	assert.Equal(t, filterRunning, m.filter)
	assert.Equal(t, []string{"1", "1/0", "1/0/0"}, rowIDs(m))

	press(m, "F")
	assert.Equal(t, filterAll, m.filter)
	assert.Len(t, m.rows, 8)
}

func TestModel_FilterWithNoMatches(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	press(m, "F")

	assert.Empty(t, m.rows)
	assert.Contains(t, m.View(), "No failed commands")
}

func TestModel_NextFailure(t *testing.T) {
	t.Parallel()

	m := finishedModel(t)

	press(m, "g", "e")
	assert.Equal(t, "2/0", m.selected, "the batch that failed because of unit is passed over")

	press(m, "e")
	assert.Equal(t, "2/1", m.selected)

	press(m, "e")
	assert.Equal(t, "2/0", m.selected, "round to the start")
}

func TestModel_NextFailureShowsIt(t *testing.T) {
	t.Parallel()

	m := finishedModel(t)

	press(m, "g", "j", "j", "j", "j", "h", "F", "F") // Collapse checks, then show the running commands.
	assert.True(t, m.collapse["2"])
	assert.Equal(t, filterRunning, m.filter)

	press(m, "e")
	assert.Equal(t, "2/0", m.selected)
	assert.Equal(t, filterAll, m.filter)
	assert.False(t, m.collapse["2"])
	assert.Equal(t, "2/0", m.rows[m.cursor()].node.ID)
}

func TestModel_SwitchPane(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	assert.Equal(t, paneTree, m.focus)

	press(m, "tab")
	assert.Equal(t, paneLog, m.focus)

	press(m, "j")
	assert.Equal(t, "0", m.selected, "keys scroll the output while it has the focus")

	press(m, "tab")
	assert.Equal(t, paneTree, m.focus)

	press(m, "enter")
	assert.Equal(t, paneLog, m.focus)
}

func TestModel_HelpToggle(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	short := m.viewport.Height

	press(m, "?")
	assert.True(t, m.help.ShowAll)
	assert.Contains(t, m.View(), "next match")
	assert.Less(t, m.viewport.Height, short, "the full help takes room from the panes")

	press(m, "?")
	assert.Equal(t, short, m.viewport.Height)
}

func TestModel_ScrollToCursor(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 9}) // The tree shows 3 rows.
	assert.Equal(t, 3, m.viewport.Height)

	press(m, "G")
	assert.Equal(t, 6, m.cursor())
	assert.Equal(t, 4, m.viewport.YOffset)

	press(m, "g")
	assert.Equal(t, 0, m.viewport.YOffset)
}

func TestModel_HomeAndEndScrollBack(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 9}) // The tree shows 3 rows.
	require.Equal(t, 0, m.cursor())

	wheel := func(b tea.MouseButton) {
		m.Update(tea.MouseMsg{X: 5, Y: 4, Action: tea.MouseActionPress, Button: b})
	}

	wheel(tea.MouseButtonWheelDown)
	require.Positive(t, m.viewport.YOffset, "the wheel scrolled the selection out of view")

	press(m, "g")
	assert.Equal(t, 0, m.cursor())
	assert.Equal(t, 0, m.viewport.YOffset, "g scrolls back to the selection, though it did not move")

	press(m, "G")
	require.Equal(t, 6, m.cursor())
	wheel(tea.MouseButtonWheelUp)
	wheel(tea.MouseButtonWheelUp)
	require.Zero(t, m.viewport.YOffset)

	press(m, "end")
	assert.Equal(t, 4, m.viewport.YOffset, "End scrolls back to the last row")
}

func TestModel_OnlyTheRunFailed(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	press(m, "j")

	// The run failed before any command ran: its commands are settled as skipped.
	root := fin(plan.RootID, time.Second, runbatch.ResultStatusError)
	root.Err = errors.New("listing items: boom")
	send(m, root)
	m.Update(runDoneMsg{})

	require.True(t, m.state.Failed())
	assert.False(t, m.failureShown())

	press(m, "e")
	assert.Equal(t, "1", m.selected, "there is no failure for e to select")

	view := m.View()
	assert.Contains(t, view, "Run failed: root", "the summary says the run failed")
	assert.Contains(t, view, "listing items: boom", "and why")
	assert.Contains(t, view, "Run failed, see below; press y to copy the error", "the status line points to it")
	assert.Equal(t, 1, strings.Count(view, "listing items: boom"), "the error is not repeated")
	assert.NotContains(t, view, "press e")
	assert.Len(t, strings.Split(view, "\n"), 20)

	// Without room for the summary, the status line says why.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	view = m.View()
	assert.NotContains(t, view, "Run failed: root")
	assert.Contains(t, view, "Run failed: listing items: boom")
	assert.NotContains(t, view, "press e")
	assert.Len(t, strings.Split(view, "\n"), 10)
}

func TestFilter_Next(t *testing.T) {
	t.Parallel()

	assert.Equal(t, filterFailed, filterAll.next())
	assert.Equal(t, filterRunning, filterFailed.next())
	assert.Equal(t, filterAll, filterRunning.next())
	assert.Equal(t, "running", filterRunning.String())
}

// twoStepPlan is a serial root holding a foreach of two commands.
func twoStepPlan(t *testing.T) *plan.Plan {
	t.Helper()

	p, err := plan.Finalize("demo", nil, planNode(plan.TypeSerial, "root",
		planNode(plan.TypeForEachDirectory, "each", planNode(plan.TypeShell, "lint"), planNode(plan.TypeShell, "test")),
		planNode(plan.TypeShell, "deploy"),
	))
	require.NoError(t, err)

	return p
}

func TestModel_ExpandKeepsTheSelectionInTheForeach(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, selected, want string
	}{
		{name: "a template", selected: "0/1", want: "0"},
		{name: "the foreach", selected: "0", want: "0"},
		{name: "a node after it", selected: "1", want: "1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := NewModel(twoStepPlan(t), t0)
			m.selected = tt.selected
			m.autoSelect = false

			items := []progress.Item{{NodeID: "0/0", Label: "[a]"}}
			send(m, progress.Event{Kind: progress.KindExpanded, NodeID: "0", Items: items})
			assert.Equal(t, tt.want, m.selected)
		})
	}
}

func TestModel_FixSelectionFallsBackToTheIDPath(t *testing.T) {
	t.Parallel()

	m := NewModel(twoStepPlan(t), t0)
	m.selected = "0/9/3" // A node that is gone.
	m.refresh()

	assert.Equal(t, "0", m.selected)
}
