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
)

// summary is the panel shown under the tree once a run has finished with a failure. It is about the
// first failure, so the user sees what went wrong without looking for it.
type summary struct {
	// id is the ID of the node the summary is about, empty when there is no summary.
	id string
	// notice says how the last copy to the clipboard went.
	notice string
	// stderr is the end of the node's stderr as the summary shows it, at most summaryStderrLines
	// lines: masked, without escape sequences, and masked again. It is made once, when the summary
	// is picked, as stderr can be megabytes long; the run is over by then, so neither it nor the
	// masks change.
	stderr string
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
// did, as a foreach does when it cannot list its items, or else the root, when it failed alone (a
// root foreach that cannot list its items). Nodes porch cancelled are not failures.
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

	switch root, ok := s.nodes[s.Root]; {
	case leaf != nil:
		return leaf, true
	case batch != nil:
		return batch, true
	case ok && root.Status == StatusFailed:
		return root, true
	default:
		return nil, false
	}
}

// Path returns the labels of the batches above the node, below the root, and of the node itself;
// for the root, its own label.
func (s *State) Path(n *Node) []string {
	if n != nil && n.ID == s.Root {
		return []string{n.Label}
	}

	var out []string

	for ; n != nil && n.ID != s.Root; n = s.nodes[n.Parent] {
		out = append([]string{n.Label}, out...)
	}

	return out
}

// showSummary picks the failure the summary is about, once the run is over, and selects it, so the
// output pane shows its output; y can copy it from then on.
func (m *Model) showSummary() {
	n, ok := m.state.FirstFailure()
	if !ok {
		return
	}

	m.summary.id = n.ID
	// Masked before its lines are trimmed, so a masked value that ends in a space still matches,
	// and again once escape sequences are stripped, which can join the parts of one.
	m.summary.stderr = tailLines(m.mask(ansi.Strip(m.mask(n.Stderr))), summaryStderrLines)
	m.keys.Copy.SetEnabled(true)
	m.autoSelect = false

	// The root has no row in the tree to select.
	if n.ID != m.state.Root {
		m.selected = n.ID
		m.reveal(n)
	}

	m.resize(m.width, m.height)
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

	// The panes keep their borders and minTreeLines rows; the summary's box takes a border too.
	room := m.height - m.baseChromeHeight() - (borderSize + minTreeLines) - borderSize
	if room < minTreeLines {
		return nil
	}

	pn, inPlan := m.state.plan.Node(n.PlanID)
	width := max(m.width-borderSize, 1)

	// Each field is one row: a value is split into lines before it gets here (see prefixed), masked,
	// and made safe to draw (safe), so the row is no wider than it is measured.
	field := func(name, value string, style lipgloss.Style) string {
		value = m.safe(value)

		return m.styles.Help.Render(fmt.Sprintf("%-*s", summaryFieldWidth, name)) + style.Render(value)
	}

	// Labels are masked whole, then their line breaks escaped, so the title is one row.
	title := "❌ First failure: " + m.safe(strings.Join(m.state.Path(n), " › "))
	if n.ID == m.state.Root {
		// Only the run itself failed: no command did.
		title = "❌ Run failed: " + m.safe(n.Label)
	}

	if n.ExitCode != 0 {
		title += fmt.Sprintf(" (exit code %d)", n.ExitCode)
	}

	head := []string{m.styles.Failed.Bold(true).Render(title)}
	head = append(head, prefixed("cwd", m.mask(m.failureCwd(n, pn)), 1, field, m.styles.Output)...)

	command := ""

	if inPlan {
		if parent, ok := m.state.plan.Node(pn.Parent); ok {
			diff := m.state.plan.EnvDiff(pn, parent, m.maskEnv...)
			head = append(head, field("env", envDiffText(diff, m.mask), m.styles.Output))
		}

		command = m.mask(pn.Command())
	}

	// The output: the end of stderr, which says last what went wrong, or else the error.
	output := func(limit int) []string {
		// Masked and cut to its last lines once, by showSummary.
		if stderr := tailLines(m.summary.stderr, limit); stderr != "" {
			return prefixed("stderr", stderr, limit, field, m.styles.Error)
		}

		return prefixed("error", m.mask(n.Message), limit, field, m.styles.Error)
	}

	hint := "y copy the command and stderr"
	if m.summary.notice != "" {
		hint += " · " + m.safe(m.summary.notice)
	}

	// Fit the command and the output into the room the rest leaves: shorten the command first, then
	// the output, which keeps its last lines.
	cmdLimit, outLimit := summaryCommandLines, summaryStderrLines
	body := func() []string {
		return append(prefixed("command", command, cmdLimit, field, m.styles.Output), output(outLimit)...)
	}

	for len(head)+len(body())+1 > room && (cmdLimit > 1 || outLimit > 1) {
		if cmdLimit > 1 {
			cmdLimit--
		} else {
			outLimit--
		}
	}

	lines := append(append(head, body()...), m.styles.Help.Render(hint))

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

		// A script written with CRLF line ends keeps a carriage return at the end of each line.
		out = append(out, field(name, strings.TrimSuffix(l, "\r"), style))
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
		value := "=" + mask(oneLine(mask(c.Value)))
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

	// Each part is masked whole before it is trimmed, so a masked value at its start or end that
	// has white space in it is still found. The command is copied as written; OSC 52 carries it
	// encoded, so its escape sequences reach the clipboard, not the terminal.
	if pn, ok := m.state.plan.Node(n.PlanID); ok {
		// Verbatim: trimming could change what the shell runs (a trailing "\ " escapes the space).
		if c := m.mask(pn.Command()); strings.TrimSpace(c) != "" {
			parts = append(parts, c)
		}
	}

	// Masked again once escape sequences are stripped, which can join the parts of a masked value.
	switch stderr := strings.TrimSpace(m.mask(ansi.Strip(m.mask(n.Stderr)))); {
	case stderr != "":
		parts = append(parts, stderr)
	case strings.TrimSpace(n.Message) != "":
		parts = append(parts, strings.TrimSpace(m.mask(n.Message)))
	}

	return strings.Join(parts, "\n\n")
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
