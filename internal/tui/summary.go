// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"io"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/plan"
)

const (
	summaryStderrLines  = 6 // The lines of stderr the summary shows, from its end.
	summaryCommandLines = 3 // The lines of a multi-line command the summary shows.
	summaryFieldWidth   = 9 // The width of the field names in the summary.
	minTreeLines        = 3 // The tree keeps at least this many lines when the summary is shown.
	tabWidth            = 4
)

// summary is the panel shown under the tree once a run has finished with a failure. It is about the
// first failure, so the user sees what went wrong without looking for it.
type summary struct {
	// id is the ID of the node the summary is about, empty when there is no summary.
	id string
	// notice says how the last copy to the clipboard went.
	notice string
}

// copiedMsg says how copying to the clipboard went.
type copiedMsg struct{ err error }

// WithMaskEnv names more environment variables whose values the summary hides, besides those the
// plan masks: those porch run masks with --mask-env.
func WithMaskEnv(names []string) Option {
	return func(m *Model) {
		m.maskEnv = append(m.maskEnv, names...)
	}
}

// WithClipboard makes y copy the failure's command and stderr to the system clipboard by writing
// an OSC 52 sequence to w, which should be the terminal the TUI draws on.
func WithClipboard(w io.Writer) Option {
	return func(m *Model) {
		m.clipboard = w
	}
}

// FirstFailure returns the first command, in plan order, that failed, or else the first batch that
// did, as a foreach does when it cannot list its items. Nodes porch cancelled are not failures.
func (s *State) FirstFailure() (*Node, bool) {
	var leaf, batch *Node

	s.Walk(func(n *Node, _ int, _ bool) {
		switch {
		case n.Status != StatusFailed:
		case n.Leaf() && leaf == nil:
			leaf = n
		case !n.Leaf() && batch == nil:
			batch = n
		}
	})

	if leaf != nil {
		return leaf, true
	}

	return batch, batch != nil
}

// Path returns the labels of the batches above the node, below the root, and of the node itself.
func (s *State) Path(n *Node) []string {
	var out []string

	for ; n != nil && n.ID != s.Root; n = s.nodes[n.Parent] {
		out = append([]string{n.Label}, out...)
	}

	return out
}

// showSummary picks the failure the summary is about, once the run is over, and scrolls the tree to it.
func (m *Model) showSummary() {
	n, ok := m.state.FirstFailure()
	if !ok {
		return
	}

	m.summary.id = n.ID
	m.resize(m.width, m.height)

	line, found := 0, false

	m.state.Walk(func(w *Node, _ int, _ bool) {
		if found = found || w.ID == n.ID; !found {
			line++
		}
	})

	if found && (line < m.viewport.YOffset || line >= m.viewport.YOffset+m.viewport.Height) {
		m.viewport.SetYOffset(line - m.viewport.Height/2) //nolint:mnd // Centre it.
	}
}

// summaryHeight returns the number of lines the summary takes, with its border, 0 without one.
func (m *Model) summaryHeight() int {
	if lines := m.summaryLines(); len(lines) > 0 {
		return len(lines) + borderSize
	}

	return 0
}

// renderSummary renders the summary in a box as wide as the terminal, or "" without one.
func (m *Model) renderSummary() string {
	lines := m.summaryLines()
	if len(lines) == 0 {
		return ""
	}

	box := m.styles.Border.BorderForeground(m.styles.Failed.GetForeground()).Width(max(m.width-borderSize, 1))

	return box.Render(strings.Join(lines, "\n"))
}

// summaryLines returns the lines of the summary, fitted to the terminal, or none without a failure
// to show or the room to show it. Everything in it is masked.
func (m *Model) summaryLines() []string {
	n, ok := m.state.Node(m.summary.id)
	if !ok || m.static {
		return nil
	}

	room := m.height - headerLines - footerLines - 2*borderSize - minTreeLines
	if m.signalCount > 0 {
		room--
	}

	if room < minTreeLines {
		return nil
	}

	pn, inPlan := m.state.plan.Node(n.PlanID)
	width := max(m.width-borderSize, 1)

	// Each field is one row: a value is split into lines before it gets here (see prefixed), and
	// tabs are expanded so the row is no wider than it is measured.
	field := func(name, value string, style lipgloss.Style) string {
		value = strings.ReplaceAll(value, "\t", strings.Repeat(" ", tabWidth))

		return m.styles.Help.Render(fmt.Sprintf("%-*s", summaryFieldWidth, name)) + style.Render(value)
	}

	title := "❌ First failure: " + m.mask(strings.Join(m.state.Path(n), " › "))
	if n.ExitCode != 0 {
		title += fmt.Sprintf(" (exit code %d)", n.ExitCode)
	}

	lines := []string{m.styles.Failed.Bold(true).Render(title)}

	lines = append(lines, prefixed("cwd", m.mask(m.failureCwd(n, pn)), 1, field, m.styles.Output)...)

	if inPlan {
		if parent, ok := m.state.plan.Node(pn.Parent); ok {
			diff := m.state.plan.EnvDiff(pn, parent, m.maskEnv...)
			lines = append(lines, field("env", envDiffText(diff, m.mask), m.styles.Output))
		}

		lines = append(lines, prefixed("command", m.mask(pn.Command()), summaryCommandLines, field, m.styles.Output)...)
	}

	if stderr := tailLines(n.Stderr, summaryStderrLines); stderr != "" {
		lines = append(lines, prefixed("stderr", m.mask(stderr), summaryStderrLines, field, m.styles.Error)...)
	} else {
		lines = append(lines, prefixed("error", m.mask(n.Message), summaryStderrLines, field, m.styles.Error)...)
	}

	hint := "y copy the command and stderr"
	if m.summary.notice != "" {
		hint += " · " + m.summary.notice
	}

	lines = append(lines, m.styles.Help.Render(hint))

	if len(lines) > room {
		lines = append(lines[:room-1], lines[len(lines)-1])
	}

	for i, l := range lines {
		lines[i] = ansi.Truncate(l, width, "…")
	}

	return lines
}

// failureCwd returns the working directory the node ran in, or the plan's when the run did not say.
func (*Model) failureCwd(n *Node, pn plan.Node) string {
	switch {
	case n.Cwd != "":
		return n.Cwd
	case pn.CwdKnownAfterApply:
		return plan.KnownAfterApply
	default:
		return pn.Cwd
	}
}

// prefixed returns a field for each line of text, at most limit of them, naming only the first.
func prefixed(
	name, text string, limit int, field func(name, value string, style lipgloss.Style) string, style lipgloss.Style,
) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	all := strings.Split(text, "\n")
	lines := all[:min(len(all), limit)]

	out := make([]string, 0, len(lines)+1)

	for i, l := range lines {
		if i > 0 {
			name = ""
		}

		out = append(out, field(name, l, style))
	}

	if more := len(all) - len(lines); more > 0 {
		unit := "lines"
		if more == 1 {
			unit = "line"
		}

		out = append(out, field("", fmt.Sprintf("… %d more %s", more, unit), style))
	}

	return out
}

// envDiffText formats the differences of an environment from its batch's, masked with mask, on one
// line: +NAME=value for a variable the batch does not set, ~NAME=value for one it sets to another
// value, -NAME for one the node does not set. Line breaks in values are escaped as \n and \r.
func envDiffText(diff []plan.EnvChange, mask func(string) string) string {
	if len(diff) == 0 {
		return "same as its batch"
	}

	parts := make([]string, 0, len(diff))

	for _, c := range diff {
		value := "=" + strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(mask(c.Value))
		if c.Masked {
			value = "=" + plan.Masked
		}

		switch c.Kind {
		case plan.EnvAdded:
			parts = append(parts, "+"+c.Name+value)
		case plan.EnvChanged:
			parts = append(parts, "~"+c.Name+value)
		case plan.EnvRemoved:
			parts = append(parts, "-"+c.Name)
		}
	}

	return strings.Join(parts, "  ")
}

// tailLines returns the last lines of output with text in them, at most limit, as plain text:
// without ANSI sequences, with tabs expanded and each line as a terminal shows it after carriage returns.
func tailLines(text string, limit int) string {
	text = strings.ReplaceAll(ansi.Strip(text), "\t", strings.Repeat(" ", tabWidth))

	var out []string

	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, " \r")
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:]
		}

		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}

	return strings.Join(out[max(len(out)-limit, 0):], "\n")
}

// copyText returns what y copies: the failure's command, then its stderr, or its error without it.
func (m *Model) copyText(n *Node) string {
	var parts []string

	if pn, ok := m.state.plan.Node(n.PlanID); ok {
		if c := strings.TrimSpace(pn.Command()); c != "" {
			parts = append(parts, c)
		}
	}

	switch stderr := strings.TrimSpace(ansi.Strip(n.Stderr)); {
	case stderr != "":
		parts = append(parts, stderr)
	case n.Message != "":
		parts = append(parts, n.Message)
	}

	return m.mask(strings.Join(parts, "\n\n"))
}

// copyFailure returns a command that copies the failure's command and stderr to the system
// clipboard with OSC 52, or nil when there is nothing to copy or nowhere to write it.
func (m *Model) copyFailure() tea.Cmd {
	n, ok := m.state.Node(m.summary.id)
	if !ok || m.clipboard == nil {
		return nil
	}

	w, seq := m.clipboard, ansi.SetSystemClipboard(m.copyText(n))

	return func() tea.Msg {
		_, err := io.WriteString(w, seq)

		return copiedMsg{err: err}
	}
}

// copied records how copying to the clipboard went, for the summary to say.
func (m *Model) copied(msg copiedMsg) {
	if msg.err != nil {
		m.summary.notice = "copy failed: " + msg.err.Error()

		return
	}

	m.summary.notice = "copied to the clipboard"
}
