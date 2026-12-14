// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	borderSize     = 2   // A pane's border takes a column or row on each side.
	headerLines    = 2   // The title and the progress line.
	statusLines    = 1   // The run's status, above the help.
	progressWidth  = 24  // The width of the progress bar.
	leftShare      = 0.6 // The share of the tree pane the tree takes; the detail column has the rest.
	treeShare      = 0.5 // The share of the width the tree pane takes when the panes are side by side.
	splitMinWidth  = 90  // The narrowest terminal that shows the panes side by side.
	columnGap      = " │ "
	cursorMark     = "› "
	durationRound  = 100 * time.Millisecond
	minDetailWidth = 10
)

// chromeHeight returns the number of lines around the panes.
func (m *Model) chromeHeight() int {
	return m.baseChromeHeight() + m.summaryHeight()
}

// baseChromeHeight returns the number of lines around the panes, without the failure summary.
func (m *Model) baseChromeHeight() int {
	h := headerLines + statusLines + lipgloss.Height(m.renderFooter())
	if m.signalCount > 0 {
		h++
	}

	return h
}

// split reports whether the panes are side by side. On a narrower terminal only the pane with the
// focus is shown, and tab switches between them.
func (m *Model) split() bool {
	return m.width >= splitMinWidth && !m.static
}

// paneWidths returns the widths of the tree pane and the log pane, borders included.
func (m *Model) paneWidths() (tree, log int) {
	if !m.split() {
		return m.width, m.width
	}

	tree = int(float64(m.width) * treeShare)

	return tree, m.width - tree
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.quitting {
		return "Shutting down...\n"
	}

	var b strings.Builder

	// A line wider than the terminal would wrap onto another row: the lines of text are cut to fit.
	b.WriteString(m.fit(m.renderTitle()))
	b.WriteString("\n")
	b.WriteString(m.fit(m.renderProgress()))
	b.WriteString("\n")

	if m.signalCount > 0 {
		msg := fmt.Sprintf("⚠️  Signal received: %s (count: %d, first at %s)",
			m.lastSignal, m.signalCount, m.signalTime.Format("15:04:05"))
		b.WriteString(m.fit(m.styles.Failed.Render(msg)))
		b.WriteString("\n")
	}

	b.WriteString(m.renderPanes())
	b.WriteString("\n")

	if s := m.renderSummary(); s != "" {
		b.WriteString(s)
		b.WriteString("\n")
	}

	b.WriteString(m.fit(m.renderStatus()))
	b.WriteString("\n")
	b.WriteString(m.renderFooter())

	return b.String()
}

// fit cuts a line of text to the width of the terminal.
func (m *Model) fit(line string) string {
	return ansi.Truncate(line, max(m.width, 1), "…")
}

// renderPanes renders the tree and the log pane side by side, or the one with the focus on a
// narrow terminal.
func (m *Model) renderPanes() string {
	tree := m.box(m.viewport.View(), m.focus == paneTree)

	title := pad(m.logTitle(), m.logView.Width)
	logPane := m.box(title+"\n"+m.logView.View(), m.focus == paneLog)

	switch {
	case m.split():
		return lipgloss.JoinHorizontal(lipgloss.Top, tree, logPane)
	case m.focus == paneLog:
		return logPane
	default:
		return tree
	}
}

// box draws a border round a pane, brighter for the pane with the focus when both are shown.
func (m *Model) box(content string, focused bool) string {
	if focused && m.split() {
		return m.styles.Focus.Render(content)
	}

	return m.styles.Border.Render(content)
}

// renderFooter renders the search being typed, or the help.
func (m *Model) renderFooter() string {
	if m.searching {
		return m.search.View()
	}

	return m.help.View(m.keys)
}

// renderTitle renders the title line: porch and the name of the configuration.
func (m *Model) renderTitle() string {
	title := "🏗️  Porch"
	if m.name != "" {
		title += " · " + m.safe(m.name)
	}

	return m.styles.Title.Render(title)
}

// renderProgress renders the progress bar over the commands, the counts, the elapsed time and the ETA.
func (m *Model) renderProgress() string {
	if m.static {
		return m.renderPlanHeader()
	}

	c := m.state.Counts()

	filled := 0
	if c.Total > 0 {
		filled = c.Done() * progressWidth / c.Total
	}

	bar := strings.Repeat("█", filled) + strings.Repeat("░", progressWidth-filled)

	end := m.now()
	if !m.state.Finished.IsZero() {
		end = m.state.Finished
	}

	parts := []string{
		fmt.Sprintf("%s %d/%d", bar, c.Done(), c.Total),
		fmt.Sprintf("⚡ %d  ✅ %d  ❌ %d  ⏩ %d", c.Running, c.Success, c.Failed+c.Cancelled, c.Skipped),
		formatClock(end.Sub(m.state.Started)),
	}

	if eta, ok := m.state.ETA(m.now()); ok {
		parts = append(parts, "ETA "+formatClock(eta))
	}

	return strings.Join(parts, " · ")
}

// renderStatus renders the line that says how the run is going.
func (m *Model) renderStatus() string {
	var status string

	switch {
	case m.static:
		status = m.styles.Pending.Render("📋  Plan preview, nothing runs; press q to exit")
	case !m.done:
		status = m.styles.Pending.Render("⏳  Running, please wait...")
	case m.state.Failed() && !m.failureShown() && m.summaryHeight() > 0:
		// Only the run itself failed, and the summary says why: point to it rather than repeat it.
		status = m.styles.Failed.Render("⚠️  Run failed, see below; press y to copy the error, q to see full details")
	case m.state.Failed() && !m.failureShown():
		// Only the run itself failed, as when a foreach at the root cannot list its items: the tree
		// has no row for it, and the summary no room, so say why here.
		status = m.styles.Failed.Render(ansi.Truncate("⚠️  Run failed: "+m.safe(m.rootMessage())+
			", press q to see full details", max(m.width, 1), "…"))
	case m.state.Failed():
		status = m.styles.Failed.Render("⚠️  Finished with errors, press e for the failures, q to see full details")
	default:
		status = m.styles.Success.Render("✅  Finished successfully, press q to exit")
	}

	if m.filter != filterAll {
		status += m.styles.Help.Render(" · showing " + m.filter.String() + " (F to change)")
	}

	return status
}

// renderTree renders a line for every row of the tree, with the tree on the left and the node's
// detail on the right: its output while it runs, why it failed or was skipped, or what it waits for.
func (m *Model) renderTree() string {
	if len(m.rows) == 0 {
		return m.styles.Pending.Render("No " + m.filter.String() + " commands (F to change the filter)")
	}

	lines := make([]string, len(m.rows))
	widest := 0

	for i, r := range m.rows {
		lines[i] = m.treeLine(r)
		widest = max(widest, lipgloss.Width(lines[i]))
	}

	// The tree takes its share of the pane, or more to show the labels whole; the detail column
	// has the rest, if it is wide enough.
	width := m.viewport.Width
	left := min(max(int(float64(width)*leftShare), widest, 1), width)
	right := width - left - lipgloss.Width(columnGap)

	var b strings.Builder

	for i, r := range m.rows {
		line := pad(lines[i], left)

		if right >= minDetailWidth {
			if detail := m.detail(r.node); detail != "" {
				line += m.styles.TreeBranch.Render(columnGap) + ansi.Truncate(detail, right, "…")
			}
		}

		b.WriteString(strings.TrimRight(line, " "))
		b.WriteString("\n")
	}

	return strings.TrimSuffix(b.String(), "\n")
}

// treeLine renders the tree part of a row: the cursor, the branches, the node's icon, label and
// duration, and how many nodes a collapsed batch hides.
func (m *Model) treeLine(r row) string {
	n := r.node
	icon, style := m.look(n)

	mark := strings.Repeat(" ", lipgloss.Width(cursorMark))
	label := style.Render(m.safe(n.Label))

	if n.ID == m.selected {
		mark = cursorMark
		label = m.styles.Selected.Inherit(style).Render(m.safe(n.Label))
	}

	line := mark + m.styles.TreeBranch.Render(r.prefix) + icon + " " + label
	if d := m.duration(n); d != "" {
		line += m.styles.Output.Render(" (" + d + ")")
	}

	if m.collapse[n.ID] {
		line += m.styles.Pending.Render(fmt.Sprintf(" [+%d]", len(n.Children)))
	}

	return line
}

// look returns the icon and the label style of a node.
func (m *Model) look(n *Node) (string, lipgloss.Style) {
	if m.static {
		return m.planLook(n)
	}

	switch n.Status {
	case StatusRunning:
		if n.Ready {
			return "⚑", m.styles.Running
		}

		return "⚡", m.styles.Running
	case StatusSuccess:
		return "✅", m.styles.Success
	case StatusFailed:
		return "❌", m.styles.Failed
	case StatusSkipped:
		return "⏩", m.styles.Skipped
	case StatusCancelled:
		return "⊘", m.styles.Skipped
	default:
		return "⏳", m.styles.Pending
	}
}

// duration returns how long the node ran, or has been running, or "" if it has not started.
func (m *Model) duration(n *Node) string {
	if n.Started.IsZero() {
		return ""
	}

	end := n.Finished
	if end.IsZero() {
		end = m.now()
	}

	return end.Sub(n.Started).Round(durationRound).String()
}

// detail returns the styled text of the node's detail column, or "" if it has none.
func (m *Model) detail(n *Node) string {
	text, style := m.detailText(n)
	if text == "" {
		return ""
	}

	// Output can hold escape sequences, which could split a masked value or move the cursor: the
	// column shows the text without them (safe strips them, then masks again), in its own style.
	return style.Render(m.safe(text))
}

// detailText returns the text of the node's detail column and its style.
func (m *Model) detailText(n *Node) (string, lipgloss.Style) {
	if m.static {
		return m.planDetail(n)
	}

	switch n.Status {
	case StatusFailed, StatusCancelled:
		return n.Message, m.styles.Error
	case StatusSkipped:
		return n.Message, m.styles.Skipped
	case StatusRunning:
		if n.Ready && n.LastLine == "" {
			return "ready", m.styles.Output
		}

		return n.LastLine, m.styles.Output
	case StatusPending:
		switch waits := m.state.WaitingOn(n); {
		case m.done || !m.state.Finished.IsZero():
			return "not run", m.styles.Pending
		case len(waits) > 0:
			return "waiting on " + strings.Join(waits, ", "), m.styles.Pending
		case n.Template:
			return "runs for each item", m.styles.Pending
		}
	case StatusSuccess:
	}

	return "", m.styles.Output
}

// safe returns text from the configuration or the run, masked and made safe to draw on one row:
// masked whole first (a masked value can span lines), then without controls (oneLine), then masked
// again, as removing a control or an escape sequence can join the parts of a masked value.
func (m *Model) safe(s string) string {
	return m.mask(oneLine(m.mask(s)))
}

// lineBreaks escapes line breaks as \n and \r (see oneLine).
var lineBreaks = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", strings.Repeat(" ", tabWidth))

// oneLine makes text from the configuration or the run safe to draw on one row: a label, a detail,
// a command or a value. Escape sequences (which could set the clipboard or move the cursor) and
// other control characters are removed, line breaks are shown as \n and \r, and tabs become
// spaces. Mask the text first: a masked value can span lines, or hold what is removed here.
//
// Removing controls can join the parts of a secret ("hunt\aer22"): use Model.safe, which masks the
// text again afterwards.
func oneLine(s string) string {
	// The output pane's sanitizer, without colours: escape sequences and controls in their 7-bit
	// and 8-bit (C1) forms, and bytes that are not UTF-8, are removed whole.
	return sanitize(lineBreaks.Replace(s), false)
}

// pad truncates or pads a styled string to the given width.
func pad(s string, width int) string {
	s = ansi.Truncate(s, width, "…")

	return s + strings.Repeat(" ", max(width-lipgloss.Width(s), 0))
}

// formatClock formats a duration as MM:SS, or HH:MM:SS from an hour.
func formatClock(d time.Duration) string {
	d = d.Round(time.Second)
	h, mnt, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60 //nolint:mnd

	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, mnt, s)
	}

	return fmt.Sprintf("%02d:%02d", mnt, s)
}

// lastNonEmptyLine returns the last line of chunk with something in it other than white space,
// trimmed, or "" if there is none. A line redrawn with carriage returns (a progress bar) counts
// from its last carriage return, as a terminal would show it.
func lastNonEmptyLine(chunk string) string {
	for rest := chunk; rest != ""; {
		i := strings.LastIndexByte(rest, '\n')
		line := rest[i+1:]
		rest = rest[:max(i, 0)]

		// A redraw can end in a carriage return (as in "50%\r100%\r\n"), so trailing white space goes
		// first; what follows the last carriage return then has text in it.
		line = strings.TrimRight(line, " \t\r")
		if j := strings.LastIndexByte(line, '\r'); j >= 0 {
			line = line[j+1:]
		}

		if line = strings.TrimSpace(line); line != "" {
			return line
		}

		if i < 0 {
			break
		}
	}

	return ""
}
