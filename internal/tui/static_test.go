// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// staticPlan is a plan with what is only known after apply: a foreach, a copycwdtotemp, an if
// that reads outputs, one that skips, and a graph with depends_on.
func staticPlan(t *testing.T) *plan.Plan {
	t.Helper()

	shell := func(label, command string) *plan.Node {
		n := planNode(plan.TypeShell, label)
		n.Spec = &plan.ShellSpec{CommandLine: command}

		return n
	}

	no := false

	skipped := shell("docs", "make docs")
	skipped.If = "false"
	skipped.IfStatic = &no

	later := shell("publish", "make publish")
	later.If = "outputs.build.version != ''"

	copied := shell("in temp", "ls")
	copied.CwdKnownAfterApply = true

	lint := shell("lint", "golangci-lint run\n--fix")
	lint.Template = true
	lint.CwdKnownAfterApply = true

	each := planNode(plan.TypeForEachDirectory, "each", lint)
	each.Spec = &plan.ForEachSpec{Mode: "parallel"}

	a, b := shell("a", "echo a secret"), shell("b", "echo b")
	a.LocalID, b.LocalID = "a", "b"
	b.DependsOn = []string{"a"}

	p, err := plan.Finalize("static secret", nil, planNode(plan.TypeSerial, "root",
		shell("build", "go build ./..."),
		each,
		planNode(plan.TypeGraph, "graph", a, b),
		copied,
		skipped,
		later,
	))
	require.NoError(t, err)

	return p
}

//nolint:paralleltest // The colour profile is global.
func TestView_Plan(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)

	m := NewPlanModel(staticPlan(t), WithMask(maskSecret))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})

	assert.Nil(t, m.Init(), "a plan shown without running it does not tick")

	view := m.View()
	assert.NotContains(t, view, "secret")
	assertGolden(t, "plan", view)
}

//nolint:paralleltest // The colour profile is global.
func TestWritePlan(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)

	var b strings.Builder
	require.NoError(t, WritePlan(&b, staticPlan(t), maskSecret, 120))

	assert.NotContains(t, b.String(), "secret")
	assertGolden(t, "plan_print", b.String())
}

func TestPlanModel_QuitKeys(t *testing.T) {
	t.Parallel()

	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("q")},
		{Type: tea.KeyCtrlC}, // Nothing runs, so it closes the preview, with no signal.
	} {
		m := NewPlanModel(staticPlan(t))

		_, cmd := m.Update(key)
		require.NotNil(t, cmd, key.String())
		assert.Equal(t, tea.QuitMsg{}, cmd(), key.String())
	}
}

// The plan preview keeps the tree's keys, and has no output pane: the keys for it do nothing.
func TestPlanModel_Keys(t *testing.T) {
	t.Parallel()

	m := NewPlanModel(staticPlan(t))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})

	first := m.selected
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	assert.NotEqual(t, first, m.selected, "j moves the selection")

	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyTab}, {Type: tea.KeyEnter}, {Type: tea.KeyRunes, Runes: []rune("/")},
	} {
		_, cmd := m.Update(k)
		assert.Nil(t, cmd, k.String())
		assert.Equal(t, paneTree, m.focus, k.String())
		assert.False(t, m.searching, k.String())
	}

	view := m.View()
	assert.NotContains(t, view, "following", "no output pane")
	assert.NotContains(t, view, "switch pane")
	assert.Len(t, strings.Split(view, "\n"), 24)
}

// Pasted text that starts with / opens no search in the plan preview, which has no output.
func TestPlanModel_PasteDoesNotSearch(t *testing.T) {
	t.Parallel()

	m := NewPlanModel(staticPlan(t))
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/lint")})
	assert.False(t, m.searching)
	assert.Equal(t, paneTree, m.focus)
}

// A masked value can span lines: the whole command is masked before its first line is taken, in the
// preview and in the summary.
func TestPlan_MultiLineSecretInCommand(t *testing.T) {
	t.Parallel()

	secret := "first-secret-line\nsecond-secret-line"
	mask := func(s string) string { return strings.ReplaceAll(s, secret, "***") }

	cmd := planNode(plan.TypeShell, "deploy")
	cmd.Spec = &plan.ShellSpec{CommandLine: "deploy --token \"" + secret + "\"\necho done"}

	p, err := plan.Finalize("secrets", nil, planNode(plan.TypeSerial, "root", cmd))
	require.NoError(t, err)

	m := NewPlanModel(p, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	assert.NotContains(t, m.View(), "secret-line")
	assert.Contains(t, m.View(), "deploy --token \"***\" …")

	var b strings.Builder
	require.NoError(t, WritePlan(&b, p, mask, 120))
	assert.NotContains(t, b.String(), "secret-line")

	run := NewModel(p, t0, WithMask(mask))
	run.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	send(run, fin("0", time.Second, runbatch.ResultStatusError), fin(plan.RootID, time.Second, runbatch.ResultStatusError))
	run.Update(runDoneMsg{})
	assert.Contains(t, run.View(), "First failure")
	assert.NotContains(t, run.View(), "secret-line")
}

// Text from the configuration is drawn without its terminal controls: an OSC 52 sequence in a
// command must not reach the terminal (it would set the clipboard), nor a carriage return.
func TestPlan_CommandControlsAreNotDrawn(t *testing.T) {
	t.Parallel()

	osc := "\x1b]52;c;aGk=\x07"

	cmd := planNode(plan.TypeShell, "copy\x1b[2J")
	cmd.Spec = &plan.ShellSpec{CommandLine: "printf '" + osc + "'\r\necho done\r\n"}

	p, err := plan.Finalize("controls", nil, planNode(plan.TypeSerial, "root", cmd))
	require.NoError(t, err)

	m := NewPlanModel(p)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	var b strings.Builder
	require.NoError(t, WritePlan(&b, p, nil, 120))

	for name, out := range map[string]string{"view": m.View(), "print": b.String()} {
		assert.NotContains(t, out, "\x1b]", name)
		assert.NotContains(t, out, "\x1b[2J", name)
		assert.NotContains(t, out, "\r", name)
		assert.Contains(t, out, "printf '' …", name, "the whole sequence is removed")
	}
}

// The printed tree fits the width it is given, its header lines too.
func TestWritePlan_FitsWidth(t *testing.T) {
	t.Parallel()

	p := staticPlan(t)
	p.Name = strings.Repeat("a very long configuration name ", 8)

	for _, width := range []int{100, 40} {
		var b strings.Builder
		require.NoError(t, WritePlan(&b, p, nil, width))

		for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
			assert.LessOrEqual(t, lipgloss.Width(l), width, "%d: %q", width, l)
		}
	}
}

// The preview masks what removing controls joins, interactive and printed.
func TestPlan_SplitSecretsStayMasked(t *testing.T) {
	t.Parallel()

	mask := func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }

	cmd := planNode(plan.TypeShell, "login hunt\x07er22")
	cmd.Spec = &plan.ShellSpec{CommandLine: "login hunt\x1b[1mer22"}

	p, err := plan.Finalize("split hunt\x07er22", nil, planNode(plan.TypeSerial, "root", cmd))
	require.NoError(t, err)

	m := NewPlanModel(p, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	var b strings.Builder
	require.NoError(t, WritePlan(&b, p, mask, 120))

	for name, out := range map[string]string{"view": m.View(), "print": b.String()} {
		assert.NotContains(t, ansi.Strip(out), "hunter22", name)
		assert.Contains(t, out, "split ***", name)
		assert.Contains(t, out, "login ***", name)
	}
}

// A preview closed by Ctrl+C, a signal or a cancelled context ends without an error.
func TestPlanExitErr(t *testing.T) {
	t.Parallel()

	require.NoError(t, planExitErr(nil))
	require.NoError(t, planExitErr(tea.ErrInterrupted))
	require.NoError(t, planExitErr(fmt.Errorf("%w: context canceled", tea.ErrProgramKilled)))
	require.ErrorContains(t, planExitErr(errors.New("no tty")), "showing the plan: no tty")
}
