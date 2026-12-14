// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

const (
	// maxLogLines bounds the lines the log pane keeps of the selected node's output. The store
	// keeps a bounded tail too, and the log file has all of it.
	maxLogLines = 10000
	// logRenderInterval is how often, at most, the log pane is redrawn for new output.
	logRenderInterval = 50 * time.Millisecond
	tabWidth          = 4
	esc               = 0x1b
	bel               = 0x07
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

// logRenderMsg redraws the log pane with the output that arrived since it was last drawn.
type logRenderMsg struct{}

// logLine is a line of output, cleaned up to be drawn (see cleanLine).
type logLine struct {
	// raw is the line as it was written, from its last carriage return. Lines are masked again
	// from it, as a value masked during the run can hold what cleaning changes, such as a tab. It
	// is a second copy of each line next to masked; a line is bounded by the output's chunks and
	// maxPartialLine, and the buffer by 2*maxLogLines lines.
	raw string
	// masked is raw masked and cleaned up, as it is drawn; lower is masked without escape sequences, in lower
	// case, as searches see it. Both are kept so a redraw need not mask every line again.
	masked, lower string
	ready         bool // masked and lower are set.
	// drawn is masked as the pane draws it, styled for stderr; "" until it is first drawn.
	drawn  string
	stderr bool
}

// newLogLine returns a line of output, cleaned up and masked with mask.
func newLogLine(text string, stderr bool, mask func(string) string) logLine {
	l := logLine{raw: lastRedraw(text), stderr: stderr}
	l.remask(mask)

	return l
}

// remask masks the line again with mask, and reports whether that changed it. The line as written
// is masked, then cleaned up, then masked again, as cleaning can join the parts of a masked value.
func (l *logLine) remask(mask func(string) string) bool {
	masked := maskANSI(sanitize(mask(l.raw), true), mask)
	if l.ready && masked == l.masked {
		return false
	}

	l.masked = masked
	l.lower = strings.ToLower(ansi.Strip(masked))
	l.drawn = ""
	l.ready = true

	return true
}

// maskANSI masks text that can hold escape sequences. A masked value split by one, as in
// "hunt\x1b[31mer22", would not match the mask but would show whole: then the text is masked without
// its escape sequences, so it loses its colours.
func maskANSI(text string, mask func(string) string) string {
	masked := mask(text)
	if !strings.ContainsRune(text, esc) {
		return masked
	}

	if plain := mask(ansi.Strip(text)); plain != ansi.Strip(masked) {
		return plain
	}

	return masked
}

// logBuffer is the output of the node the log pane shows, as lines.
type logBuffer struct {
	lines []logLine
	// first is the number of lines dropped from the start, so first+i numbers lines[i] for as long
	// as the buffer shows the node.
	first int
	// partial is the unfinished last line of each stream, by progress.Stream.
	partial [2]string
	// dropped is true when older output was dropped, by the store or to keep within maxLogLines.
	dropped bool
	mask    func(string) string
}

// reset empties the buffer, for output masked with mask.
func (b *logBuffer) reset(mask func(string) string) {
	*b = logBuffer{mask: mask}
}

// empty reports whether the buffer has no output.
func (b *logBuffer) empty() bool {
	return len(b.lines) == 0 && b.partial[0] == "" && b.partial[1] == ""
}

// remask masks every line again, as masks can be added during the run, and reports whether that
// changed any.
func (b *logBuffer) remask() bool {
	// Unfinished lines are masked each time they are drawn, so they are drawn again too.
	changed := b.partial[0] != "" || b.partial[1] != ""

	for i := range b.lines {
		changed = b.lines[i].remask(b.maskFunc()) || changed
	}

	return changed
}

// maskFunc returns the buffer's mask, or one that changes nothing.
func (b *logBuffer) maskFunc() func(string) string {
	if b.mask == nil {
		return func(s string) string { return s }
	}

	return b.mask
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
		b.lines = append(b.lines, newLogLine(p, s == progress.Stderr, b.maskFunc()))
	}

	rest := parts[len(parts)-1]
	if len(rest) > maxPartialLine {
		rest = rest[len(rest)-maxPartialLine:]

		for rest != "" && !utf8.RuneStart(rest[0]) {
			rest = rest[1:]
		}
	}

	b.partial[s] = rest

	// Keep the last maxLogLines, but only trim once there are twice as many, in place, so trimming
	// costs a copy per maxLogLines lines rather than one per chunk.
	if len(b.lines) >= 2*maxLogLines {
		n := len(b.lines) - maxLogLines
		copy(b.lines, b.lines[n:])
		clear(b.lines[maxLogLines:])
		b.lines = b.lines[:maxLogLines]
		b.first += n
		b.dropped = true
	}
}

// partials returns the unfinished line of each stream that has one, to show after the lines.
func (b *logBuffer) partials() []logLine {
	var out []logLine

	for s, p := range b.partial {
		if p != "" {
			out = append(out, newLogLine(p, s == int(progress.Stderr), b.maskFunc()))
		}
	}

	return out
}

// all returns the lines of the buffer, with the unfinished line of each stream last.
func (b *logBuffer) all() []logLine {
	return append(b.lines[:len(b.lines):len(b.lines)], b.partials()...)
}

// cleanLine makes a line of output safe to draw in a pane: only the text after its last carriage
// return is kept, as a terminal would show a line that redraws itself, and the rest is sanitized
// (see sanitize), keeping colours.
func cleanLine(line string) string {
	return sanitize(lastRedraw(line), true)
}

// lastRedraw returns what a terminal shows of a line that redraws itself with carriage returns: the
// text after the last one that has text after it.
func lastRedraw(line string) string {
	line = strings.TrimRight(line, "\r")
	if i := strings.LastIndexByte(line, '\r'); i >= 0 {
		line = line[i+1:]
	}

	return line
}

// sanitize removes from text what would make a terminal do something other than show it: escape
// sequences and control characters, in their 7-bit (ESC [) and 8-bit (C1, as a byte or a UTF-8
// rune) forms, and bytes that are not UTF-8. Tabs become spaces. With keepSGR, sequences that only
// set colours are kept, and the text ends by resetting them.
func sanitize(text string, keepSGR bool) string {
	var (
		b      strings.Builder
		styled bool
	)

	for i := 0; i < len(text); {
		c := text[i]

		if code, size, ok := c1At(text, i); ok {
			i += c1Sequence(text[i:], code, size)

			continue
		}

		switch {
		case c == esc:
			seq, n := escapeSequence(text[i:])
			if seq != "" && keepSGR {
				b.WriteString(seq)

				styled = true
			}

			i += n
		case c == '\t':
			b.WriteString(strings.Repeat(" ", tabWidth))

			i++
		case c < ' ' || c == 0x7f:
			i++
		case c < utf8.RuneSelf:
			b.WriteByte(c)

			i++
		default:
			r, n := utf8.DecodeRuneInString(text[i:])
			if r != utf8.RuneError || n > 1 {
				b.WriteString(text[i : i+n])
			}

			i += n
		}
	}

	if styled {
		b.WriteString(ansi.ResetStyle)
	}

	return b.String()
}

// C1 control codes that begin a sequence.
const (
	c1DCS = 0x90 // Device control string.
	c1SOS = 0x98 // Start of string.
	c1CSI = 0x9b // Control sequence introducer.
	c1ST  = 0x9c // String terminator.
	c1OSC = 0x9d // Operating system command.
	c1PM  = 0x9e // Privacy message.
	c1APC = 0x9f // Application program command.

	c1First, c1Last = 0x80, 0x9f
	utf8C1Lead      = 0xc2 // The first byte of U+0080 to U+009F in UTF-8.
)

// c1At reports whether text has a C1 control at i, as the byte itself (which UTF-8 never starts a
// rune with) or as its UTF-8 rune, U+0080 to U+009F, and returns its code and size.
func c1At(text string, i int) (byte, int, bool) {
	switch c := text[i]; {
	case c >= c1First && c <= c1Last:
		return c, 1, true
	case c == utf8C1Lead && i+1 < len(text) && text[i+1] >= c1First && text[i+1] <= c1Last:
		return text[i+1], 2, true //nolint:mnd // The two bytes of the rune.
	default:
		return 0, 0, false
	}
}

// c1Sequence returns the number of bytes the C1 control code at the start of text takes, with the
// sequence it begins: the parameters of a CSI, or the string of an OSC, DCS, SOS, PM or APC up to its
// terminator (ST, BEL or ESC \).
func c1Sequence(text string, code byte, size int) int {
	switch code {
	case c1CSI:
		for i := size; i < len(text); i++ {
			switch c := text[i]; {
			case c >= '@' && c <= '~':
				return i + 1
			case c < ' ' || c > '?':
				// Not a control sequence: only the CSI is dropped.
				return i
			}
		}

		return len(text)
	case c1OSC, c1DCS, c1SOS, c1PM, c1APC:
		return size + stringLength(text[size:])
	default:
		return size
	}
}

// stringLength returns the length of a control string up to and with its terminator: BEL, ST as
// a byte or a rune, or ESC \; or the length of s if it has none.
func stringLength(s string) int {
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == bel:
			return i + 1
		case s[i] == esc && i+1 < len(s) && s[i+1] == '\\':
			return i + 2 //nolint:mnd // ESC \.
		}

		if code, size, ok := c1At(s, i); ok && code == c1ST {
			return i + size
		}
	}

	return len(s)
}

// escapeSequence reads the escape sequence at the start of s and returns it if it only sets colours
// or text attributes (SGR), or "" if it does something else, with the number of bytes it takes.
func escapeSequence(s string) (string, int) {
	if len(s) < 2 { //nolint:mnd // ESC and the byte after it.
		return "", len(s)
	}

	switch s[1] {
	case '[':
		// A control sequence: parameter and intermediate bytes, then a final byte from @ to ~. Only
		// SGR is kept: final byte m, with parameters of digits, ';' and ':'. A private marker (as in
		// ESC [>4;2m, which sets the keyboard mode), an intermediate byte or a control character
		// makes it something else.
		valid := true

		for i := 2; i < len(s); i++ {
			switch c := s[i]; {
			case c >= '@' && c <= '~':
				if c == 'm' && valid {
					return s[:i+1], i + 1
				}

				return "", i + 1
			case c >= '0' && c <= '9' || c == ';' || c == ':':
			default:
				valid = false
			}
		}

		return "", len(s)
	case ']', 'P', '_', '^', 'X':
		// An operating system command or a string, ended by BEL or ST.
		return "", 2 + stringLength(s[2:]) //nolint:mnd // ESC and the byte after it.
	default:
		return "", 2 //nolint:mnd // ESC and the byte after it.
	}
}

// loadLog shows the output of the selected node in the log pane: what the store kept of it, up to
// the events the model has received, as later ones are on their way to Update.
func (m *Model) loadLog() {
	m.logNode = m.selected
	m.log.reset(m.mask)
	m.logFirst = 0
	m.follow = true
	// SetContent keeps the horizontal scroll, which could leave a short output out of view.
	m.logView.SetXOffset(0)
	m.match = 0
	m.resetMatches()

	if m.output != nil && m.selected != "" {
		events, dropped := m.output(m.selected)

		// The store has the events the model has not received yet too.
		if ahead := dropped + len(events) - m.seen[m.selected]; ahead > 0 {
			events = events[:max(len(events)-ahead, 0)]
		}

		for _, e := range events {
			m.log.append(e.Stream, e.Chunk)
		}

		// Keep the flag the buffer set if it trimmed the output itself.
		m.log.dropped = m.log.dropped || dropped > 0
	}

	m.logDirty = true
}

// receiveOutput takes an output event: the log pane shows it if it is the selected node's.
func (m *Model) receiveOutput(e progress.Event) {
	m.seen[e.NodeID]++

	if e.NodeID == m.logNode {
		m.log.append(e.Stream, e.Chunk)
		// Output can arrive in many small chunks: draw it at most once per logRenderInterval.
		m.logPending = true
	}
}

// scheduleLogRender returns a command that redraws the log pane after logRenderInterval if output
// is waiting to be drawn and no redraw is due yet, or nil.
func (m *Model) scheduleLogRender() tea.Cmd {
	if !m.logPending || m.renderDue {
		return nil
	}

	m.renderDue = true

	return tea.Tick(logRenderInterval, func(time.Time) tea.Msg { return logRenderMsg{} })
}

// resetMatches forgets the matches found, so the next redraw looks for them in every line.
func (m *Model) resetMatches() {
	m.lineMatches = m.lineMatches[:0]
	m.scanned = 0
}

// updateMatches finds the lines that hold the search query, ignoring case, among the lines added
// since it last looked, and sets matches to their indexes in what the pane shows, partial lines
// last.
func (m *Model) updateMatches(partials []logLine) {
	m.matches = m.matches[:0]

	if m.query == "" {
		m.resetMatches()

		return
	}

	q := strings.ToLower(m.query)
	b := &m.log

	// Forget the matches in lines the buffer dropped.
	k := 0
	for k < len(m.lineMatches) && m.lineMatches[k] < b.first {
		k++
	}

	m.lineMatches = m.lineMatches[k:]

	for i := max(m.scanned-b.first, 0); i < len(b.lines); i++ {
		if strings.Contains(b.lines[i].lower, q) {
			m.lineMatches = append(m.lineMatches, b.first+i)
		}
	}

	m.scanned = b.first + len(b.lines)

	for _, n := range m.lineMatches {
		m.matches = append(m.matches, n-b.first)
	}

	for j, l := range partials {
		if strings.Contains(l.lower, q) {
			m.matches = append(m.matches, len(b.lines)+j)
		}
	}
}

// renderLog sets the content of the log pane, and keeps the end in view while it follows the output.
func (m *Model) renderLog() {
	m.logDirty, m.logPending = false, false

	partials := m.log.partials()
	m.updateMatches(partials)

	if m.log.empty() {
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

	write := func(i int, l logLine) {
		if i > 0 {
			b.WriteString("\n")
		}

		if i == current {
			b.WriteString(m.styles.Match.Render(ansi.Strip(l.masked)))

			return
		}

		b.WriteString(m.drawLine(l))
	}

	for i := range m.log.lines {
		// Keep how the line is drawn, so the next redraw need not style it again.
		l := &m.log.lines[i]
		l.drawn = m.drawLine(*l)
		write(i, *l)
	}

	for j, l := range partials {
		write(len(m.log.lines)+j, l)
	}

	// Lines dropped from the start since the pane was last set move every line up: keep a paused
	// pane on the lines it shows.
	offset := m.logView.YOffset - (m.log.first - m.logFirst)
	m.logFirst = m.log.first

	m.logView.SetContent(b.String())

	if m.follow {
		m.logView.GotoBottom()
	} else {
		m.logView.SetYOffset(max(offset, 0))
	}
}

// drawLine returns a line as the pane draws it: what it wrote to stderr in the stderr style, unless
// the command coloured the line itself.
func (m *Model) drawLine(l logLine) string {
	switch {
	case l.drawn != "":
		return l.drawn
	case l.stderr && !strings.ContainsRune(l.masked, esc):
		return m.styles.Stderr.Render(l.masked)
	default:
		return l.masked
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
		return m.safe(text)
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

// jumpToMatch selects the match delta matches away from the current one, round the ends, and
// scrolls the log pane to it. The pane stops following the output.
func (m *Model) jumpToMatch(delta int) {
	if m.logDirty || m.logPending {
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
	m.resetMatches()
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

	parts := []string{m.styles.Title.Render(m.safe(n.Label)), n.Status.String()}

	if m.query != "" {
		parts = append(parts, fmt.Sprintf("/%s %d/%d", oneLine(m.query), min(m.match+1, len(m.matches)), len(m.matches)))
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
