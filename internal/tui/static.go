// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/matt-FFFFFF/porch/internal/plan"
)

// NewPlanModel returns a model that shows the plan without running it, as porch plan --tui does:
// the same tree as a run, with what each command runs and what is only known after apply.
func NewPlanModel(p *plan.Plan, opts ...Option) *Model {
	m := NewModel(p, time.Time{}, opts...)
	m.static = true
	m.autoSelect = false

	// Nothing runs, so there is no output, nothing fails and Ctrl+C only closes the preview: the
	// tree's keys stay, the others go (and leave the help).
	for _, k := range []*key.Binding{
		&m.keys.SwitchPane, &m.keys.ShowOutput, &m.keys.NextFailure, &m.keys.Filter, &m.keys.Copy,
		&m.keys.Follow, &m.keys.Search, &m.keys.NextMatch, &m.keys.PrevMatch,
	} {
		k.SetEnabled(false)
	}

	m.keys.Interrupt.SetHelp("ctrl+c", "quit")
	m.resize(m.width, m.height)

	return m
}

// ShowPlan shows the plan in the terminal until the user quits or ctx is cancelled. mask masks the
// text it shows (see WithMask).
func ShowPlan(ctx context.Context, p *plan.Plan, mask func(string) string) error {
	// Bubble Tea's signal handler stays: nothing runs, so a SIGTERM or SIGINT only closes the
	// preview, which porch's own handling would not do until a second signal.
	prog := tea.NewProgram(NewPlanModel(p, WithMask(mask)),
		tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx))

	_, err := prog.Run()

	return planExitErr(err)
}

// planExitErr returns the error of a plan preview that ended with err: none when it was closed, as
// Ctrl+C, a signal or a cancelled context close it as q does.
func planExitErr(err error) error {
	if err == nil || errors.Is(err, tea.ErrProgramKilled) || errors.Is(err, tea.ErrInterrupted) {
		return nil
	}

	return fmt.Errorf("showing the plan: %w", err)
}

// WritePlan writes the tree ShowPlan shows to w once, fitted to width columns, for when porch plan
// --tui does not write to a terminal. Styles follow lipgloss's colour profile, which has none then.
func WritePlan(w io.Writer, p *plan.Plan, mask func(string) string, width int) error {
	m := NewPlanModel(p, WithMask(mask))
	m.width = max(width, 1)
	m.viewport.Width = m.width
	m.rows = m.visibleRows()
	m.selected = "" // No cursor: nothing can be selected in print.

	var b strings.Builder

	b.WriteString(m.fit(m.renderTitle()))
	b.WriteString("\n")
	b.WriteString(m.fit(m.renderPlanHeader()))
	b.WriteString("\n\n")
	b.WriteString(m.renderTree())
	b.WriteString("\n")

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("writing the plan: %w", err)
	}

	return nil
}

// renderPlanHeader renders the line under the title of a plan shown without running it.
func (m *Model) renderPlanHeader() string {
	c := m.state.Counts()

	return fmt.Sprintf("Plan preview · %d commands · nothing runs", c.Total)
}

// planLook returns the icon and label style of a node of a plan shown without running it.
func (m *Model) planLook(n *Node) (string, lipgloss.Style) {
	if n.Batch {
		return "▾", m.styles.Title
	}

	return "•", lipgloss.NewStyle()
}

// planDetail returns the detail column of a node of a plan shown without running it: what is only
// known after apply, whether it will run, what it waits for and the first line of what it runs.
func (m *Model) planDetail(n *Node) (string, lipgloss.Style) {
	pn, ok := m.state.plan.Node(n.PlanID)
	if !ok {
		return "", m.styles.Output
	}

	var parts []string

	if pn.Template {
		// What it runs in is the item's; the item is only known after apply.
		parts = append(parts, "per item "+plan.KnownAfterApply)
	} else if pn.CwdKnownAfterApply {
		parts = append(parts, "cwd "+plan.KnownAfterApply)
	}

	switch {
	case pn.IfStatic != nil && !*pn.IfStatic:
		parts = append(parts, "will skip")
	case pn.IfStatic == nil && pn.If != "":
		parts = append(parts, "if "+plan.KnownAfterApply)
	}

	if len(pn.DependsOn) > 0 {
		var labels []string

		for _, id := range n.Needs {
			if need, ok := m.state.Node(id); ok {
				labels = append(labels, need.Label)
			}
		}

		parts = append(parts, "after "+strings.Join(labels, ", "))
	}

	// Mask the whole command before cutting it: a masked value can span lines, and its first line
	// alone would not match the mask.
	if c := strings.TrimSpace(m.mask(pn.Command())); c != "" {
		first, _, more := strings.Cut(c, "\n")
		// detail draws it safely (oneLine); a CRLF script's carriage return is not worth showing.
		first = strings.TrimSuffix(first, "\r")
		if more {
			first += " …"
		}

		parts = append(parts, first)
	}

	return strings.Join(parts, " · "), m.styles.Output
}
