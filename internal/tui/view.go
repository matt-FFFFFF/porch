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
	borderSize     = 2   // The viewport's border takes a column or row on each side.
	headerLines    = 2   // The title and the progress line.
	footerLines    = 2   // The run's status and the help.
	progressWidth  = 24  // The width of the progress bar.
	leftShare      = 0.6 // The share of the width the tree takes; the detail column has the rest.
	columnGap      = " │ "
	durationRound  = 100 * time.Millisecond
	minDetailWidth = 10
)

// chromeHeight returns the number of lines around the viewport.
func (m *Model) chromeHeight() int {
	h := headerLines + footerLines + borderSize + m.summaryHeight()
	if m.signalCount > 0 {
		h++
	}

	return h
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.quitting {
		return "Shutting down...\n"
	}

	var b strings.Builder

	b.WriteString(m.renderTitle())
	b.WriteString("\n")
	b.WriteString(m.renderProgress())
	b.WriteString("\n")

	if m.signalCount > 0 {
		msg := fmt.Sprintf("⚠️  Signal received: %s (count: %d, first at %s)",
			m.lastSignal, m.signalCount, m.signalTime.Format("15:04:05"))
		b.WriteString(m.styles.Failed.Render(msg))
		b.WriteString("\n")
	}

	b.WriteString(m.styles.Border.Render(m.viewport.View()))
	b.WriteString("\n")

	if s := m.renderSummary(); s != "" {
		b.WriteString(s)
		b.WriteString("\n")
	}

	b.WriteString(m.renderStatus())
	b.WriteString("\n")
	b.WriteString(m.styles.Help.Render("↑/↓ or j/k to scroll, PgUp/PgDn for pages, q to quit"))

	return b.String()
}

// renderTitle renders the title line: porch and the name of the configuration.
func (m *Model) renderTitle() string {
	title := "🏗️  Porch"
	if m.name != "" {
		title += " · " + m.mask(m.name)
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
	switch {
	case m.static:
		return m.styles.Pending.Render("📋  Plan preview, nothing runs; press q to exit")
	case !m.done:
		return m.styles.Pending.Render("⏳  Running, please wait...")
	case m.state.Failed():
		return m.styles.Failed.Render("⚠️  Finished with errors, press q to see full details")
	default:
		return m.styles.Success.Render("✅  Finished successfully, press q to exit")
	}
}

// renderTree renders a line for every node of the run, with a tree on the left and its detail on
// the right: its output while it runs, why it failed or was skipped, or what it waits for.
func (m *Model) renderTree() string {
	width := m.viewport.Width
	left := max(int(float64(width)*leftShare), 1)
	right := width - left - lipgloss.Width(columnGap)

	var (
		b    strings.Builder
		last []bool // Whether each batch above the node is the last in its own batch.
	)

	m.state.Walk(func(n *Node, depth int, isLast bool) {
		last = append(last[:depth-1], isLast)

		var prefix strings.Builder

		for _, l := range last[:depth-1] {
			if l {
				prefix.WriteString("    ")
			} else {
				prefix.WriteString("│   ")
			}
		}

		if isLast {
			prefix.WriteString("└── ")
		} else {
			prefix.WriteString("├── ")
		}

		icon, style := m.look(n)

		line := m.styles.TreeBranch.Render(prefix.String()) + icon + " " + style.Render(m.mask(n.Label))
		if d := m.duration(n); d != "" {
			line += m.styles.Output.Render(" (" + d + ")")
		}

		line = pad(line, left)

		if right >= minDetailWidth {
			if detail := m.detail(n); detail != "" {
				line += m.styles.TreeBranch.Render(columnGap) + ansi.Truncate(detail, right, "…")
			}
		}

		b.WriteString(strings.TrimRight(line, " "))
		b.WriteString("\n")
	})

	return strings.TrimSuffix(b.String(), "\n")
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

	return style.Render(m.mask(text))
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
