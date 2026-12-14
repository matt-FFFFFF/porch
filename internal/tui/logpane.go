// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

const (
	// maxLogLines bounds the lines the log pane keeps of the selected node's output. The store
	// keeps a bounded tail too, and the log file has all of it.
	maxLogLines = 10000
	tabWidth    = 4
	esc         = 0x1b
	bel         = 0x07
)

// OutputFunc returns the output events kept for a node, oldest first, and how many older ones were
// dropped. eventstore.Store.Output is one.
type OutputFunc func(nodeID string) (events []progress.Event, dropped int)

// WithOutput lets the log pane show the output a node wrote before it was selected, read with
// output. Without it the pane only shows the output written while the node is selected.
func WithOutput(output OutputFunc) Option {
	return func(m *Model) {
		m.output = output
	}
}

// logLine is a line of output, cleaned up to be drawn (see cleanLine).
type logLine struct {
	text   string
	stderr bool
}

// logBuffer is the output of the node the log pane shows, as lines.
type logBuffer struct {
	lines []logLine
	// partial is the unfinished last line of each stream, by progress.Stream.
	partial [2]string
	// dropped is true when older output was dropped, by the store or to keep within maxLogLines.
	dropped bool
}

// reset empties the buffer.
func (b *logBuffer) reset() {
	*b = logBuffer{}
}

// append adds a chunk of a stream's output. A chunk can end in the middle of a line that the next
// chunk of the stream continues.
func (b *logBuffer) append(stream progress.Stream, chunk string) {
	s := progress.Stdout
	if stream == progress.Stderr {
		s = progress.Stderr
	}

	text := b.partial[s] + chunk
	parts := strings.Split(text, "\n")

	for _, p := range parts[:len(parts)-1] {
		b.lines = append(b.lines, logLine{text: cleanLine(p), stderr: s == progress.Stderr})
	}

	rest := parts[len(parts)-1]
	if len(rest) > maxPartialLine {
		rest = rest[len(rest)-maxPartialLine:]

		for rest != "" && !utf8.RuneStart(rest[0]) {
			rest = rest[1:]
		}
	}

	b.partial[s] = rest

	if len(b.lines) > maxLogLines {
		b.lines = append([]logLine(nil), b.lines[len(b.lines)-maxLogLines:]...)
		b.dropped = true
	}
}

// all returns the lines of the buffer, with the unfinished line of each stream last.
func (b *logBuffer) all() []logLine {
	out := b.lines

	for s, p := range b.partial {
		if p != "" {
			out = append(out[:len(out):len(out)], logLine{text: cleanLine(p), stderr: s == int(progress.Stderr)})
		}
	}

	return out
}

// cleanLine makes a line of output safe to draw in a pane: only the text after its last carriage
// return is kept, as a terminal would show a line that redraws itself, tabs become spaces, and
// escape sequences other than colours and other control characters are removed, as they would move
// the cursor out of the pane. A line that sets colours ends by resetting them.
func cleanLine(line string) string {
	line = strings.TrimRight(line, "\r")
	if i := strings.LastIndexByte(line, '\r'); i >= 0 {
		line = line[i+1:]
	}

	var (
		b      strings.Builder
		styled bool
	)

	for i := 0; i < len(line); {
		c := line[i]

		switch {
		case c == esc:
			seq, n := escapeSequence(line[i:])
			if seq != "" {
				b.WriteString(seq)

				styled = true
			}

			i += n
		case c == '\t':
			b.WriteString(strings.Repeat(" ", tabWidth))

			i++
		case c < ' ' || c == 0x7f:
			i++
		default:
			b.WriteByte(c)

			i++
		}
	}

	if styled {
		b.WriteString(ansi.ResetStyle)
	}

	return b.String()
}

// escapeSequence reads the escape sequence at the start of s and returns it if it only sets colours
// or text attributes (SGR), or "" if it does something else, with the number of bytes it takes.
func escapeSequence(s string) (string, int) {
	if len(s) < 2 { //nolint:mnd // ESC and the byte after it.
		return "", len(s)
	}

	switch s[1] {
	case '[':
		// A control sequence: parameter and intermediate bytes, then a final byte from @ to ~.
		for i := 2; i < len(s); i++ {
			if s[i] >= '@' && s[i] <= '~' {
				if s[i] == 'm' {
					return s[:i+1], i + 1
				}

				return "", i + 1
			}
		}

		return "", len(s)
	case ']', 'P', '_', '^':
		// An operating system command or a string, ended by BEL or ESC \.
		for i := 2; i < len(s); i++ {
			if s[i] == bel {
				return "", i + 1
			}

			if s[i] == esc && i+1 < len(s) && s[i+1] == '\\' {
				return "", i + 2 //nolint:mnd // ESC \.
			}
		}

		return "", len(s)
	default:
		return "", 2 //nolint:mnd // ESC and the byte after it.
	}
}

// loadLog shows the output of the selected node in the log pane: what the store kept of it, up to
// the events the model has received, as later ones are on their way to Update.
func (m *Model) loadLog() {
	m.logNode = m.selected
	m.log.reset()
	m.follow = true
	m.match = 0

	if m.output != nil && m.selected != "" {
		events, dropped := m.output(m.selected)

		// The store has the events the model has not received yet too.
		if ahead := dropped + len(events) - m.seen[m.selected]; ahead > 0 {
			events = events[:max(len(events)-ahead, 0)]
		}

		for _, e := range events {
			m.log.append(e.Stream, e.Chunk)
		}

		m.log.dropped = dropped > 0
	}

	m.logDirty = true
}

// receiveOutput takes an output event: the log pane shows it if it is the selected node's.
func (m *Model) receiveOutput(e progress.Event) {
	m.seen[e.NodeID]++

	if e.NodeID == m.logNode {
		m.log.append(e.Stream, e.Chunk)
		m.logDirty = true
	}
}

// renderLog sets the content of the log pane, and keeps the end in view while it follows the output.
func (m *Model) renderLog() {
	m.logDirty = false

	lines := m.log.all()
	m.matches = m.findMatches(lines)

	if len(lines) == 0 {
		m.logView.SetContent(m.styles.Pending.Render(m.logPlaceholder()))
		m.logView.GotoTop()

		return
	}

	current := -1

	if len(m.matches) > 0 {
		m.match = min(m.match, len(m.matches)-1)
		current = m.matches[m.match]
	}

	var b strings.Builder

	for i, l := range lines {
		text := m.mask(l.text)
		if i == current {
			text = m.styles.Match.Render(ansi.Strip(text))
		}

		b.WriteString(text)
		b.WriteString("\n")
	}

	m.logView.SetContent(strings.TrimSuffix(b.String(), "\n"))

	if m.follow {
		m.logView.GotoBottom()
	}
}

// logPlaceholder returns what the log pane says when the node has no output to show: its detail,
// such as why it was skipped, if it has one.
func (m *Model) logPlaceholder() string {
	n, ok := m.state.Node(m.logNode)
	if !ok {
		return "Nothing selected"
	}

	if text, _ := m.detailText(n); text != "" {
		return m.mask(text)
	}

	switch {
	case n.Batch:
		return "Select a command to see its output"
	case n.Status == StatusPending:
		return "Not started"
	default:
		return "No output"
	}
}

// findMatches returns the indexes of the lines that hold the search query, ignoring case.
func (m *Model) findMatches(lines []logLine) []int {
	if m.query == "" {
		return nil
	}

	q := strings.ToLower(m.query)

	var out []int

	for i, l := range lines {
		if strings.Contains(strings.ToLower(ansi.Strip(m.mask(l.text))), q) {
			out = append(out, i)
		}
	}

	return out
}

// jumpToMatch selects the match delta matches away from the current one, round the ends, and
// scrolls the log pane to it. The pane stops following the output.
func (m *Model) jumpToMatch(delta int) {
	if m.logDirty {
		m.renderLog()
	}

	if len(m.matches) == 0 {
		return
	}

	m.match = ((m.match+delta)%len(m.matches) + len(m.matches)) % len(m.matches)
	m.follow = false
	m.renderLog()
	m.scrollToLine(m.matches[m.match])
}

// firstMatch selects the first match at or below the top of the log pane, round to the start.
func (m *Model) firstMatch() {
	m.renderLog()

	if len(m.matches) == 0 {
		return
	}

	m.match = 0

	for i, line := range m.matches {
		if line >= m.logView.YOffset {
			m.match = i

			break
		}
	}

	m.jumpToMatch(0)
}

// scrollToLine scrolls the log pane so the line is in view, a third of the way down if it moves.
func (m *Model) scrollToLine(line int) {
	if line >= m.logView.YOffset && line < m.logView.YOffset+m.logView.Height {
		return
	}

	m.logView.SetYOffset(line - m.logView.Height/3) //nolint:mnd // A third of the way down.
}

// updateFollow follows the output once the user scrolls to its end, and stops when they scroll up.
func (m *Model) updateFollow() {
	m.follow = m.logView.AtBottom()
}

// logTitle returns the title line of the log pane: the node, and how the pane shows its output.
func (m *Model) logTitle() string {
	n, ok := m.state.Node(m.logNode)
	if !ok {
		return m.styles.Title.Render("Output")
	}

	parts := []string{m.styles.Title.Render(m.mask(n.Label)), n.Status.String()}

	if m.query != "" {
		parts = append(parts, fmt.Sprintf("/%s %d/%d", m.query, min(m.match+1, len(m.matches)), len(m.matches)))
	}

	if m.log.dropped {
		parts = append(parts, "older output dropped")
	}

	switch {
	case n.Batch || n.Status == StatusPending:
	case m.follow:
		parts = append(parts, "following")
	default:
		parts = append(parts, "paused (f to follow)")
	}

	return strings.Join(parts, " · ")
}
