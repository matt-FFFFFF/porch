// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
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

func TestCleanLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, in, want string
	}{
		{name: "plain", in: "hello", want: "hello"},
		{name: "carriage return redraws", in: "10%\r50%\r100%", want: "100%"},
		{name: "trailing carriage return", in: "done\r", want: "done"},
		{name: "tabs", in: "a\tb", want: "a    b"},
		{name: "colours are kept and reset", in: "\x1b[31mred\x1b[0m", want: "\x1b[31mred\x1b[0m" + ansi.ResetStyle},
		{name: "cursor movement is removed", in: "\x1b[2Kline\x1b[1A", want: "line"},
		{name: "titles are removed", in: "\x1b]0;title\x07text", want: "text"},
		{name: "strings ended by ST are removed", in: "\x1b]8;;url\x1b\\link", want: "link"},
		{name: "other escapes are removed", in: "\x1b7saved", want: "saved"},
		{name: "control characters are removed", in: "bell\x07\x08", want: "bell"},
		{name: "unfinished sequence", in: "text\x1b[3", want: "text"},
		{name: "colours with control characters in them are removed", in: "\x1b[1\x08\x08\x0bmbold", want: "bold"},
		{name: "colours with other bytes in them are removed", in: "\x1b[1Xmx", want: "mx"},
		{name: "intermediate bytes are not colours", in: "\x1b[1 mx", want: "x"},
		{name: "keyboard modes are not colours", in: "\x1b[>4;2mx", want: "x"},
		{name: "private markers are not colours", in: "\x1b[?1m\x1b[<1m\x1b[=1mx", want: "x"},
		{name: "colon parameters are colours", in: "\x1b[38:5:1mx", want: "\x1b[38:5:1mx" + ansi.ResetStyle},
		{name: "lone escape", in: "text\x1b", want: "text"},
		{name: "unicode", in: "✅ ok", want: "✅ ok"},
		{name: "8-bit CSI byte", in: "\x9b31mred\x9b2J", want: "red"},
		{name: "8-bit CSI rune", in: "\xc2\x9b31mred", want: "red"},
		{name: "8-bit CSI that is not a sequence", in: "a\x9b\x07b", want: "ab"},
		{name: "8-bit OSC ended by BEL", in: "\x9d0;title\x07text", want: "text"},
		{name: "8-bit OSC ended by ST", in: "\x9d52;c;eA==\x9ctext", want: "text"},
		{name: "8-bit DCS ended by an ST rune", in: "\x90q#0\xc2\x9ctext", want: "text"},
		{name: "8-bit APC, PM and SOS", in: "\x9fa\x9c\x9eb\x9c\x98c\x9ctext", want: "text"},
		{name: "8-bit OSC with no end", in: "text\x9d0;title", want: "text"},
		{name: "7-bit OSC ended by an 8-bit ST", in: "\x1b]0;t\x9ctext", want: "text"},
		{name: "7-bit SOS", in: "\x1bXs\x1b\\text", want: "text"},
		{name: "other C1 controls", in: "a\x85b\xc2\x84c", want: "abc"},
		{name: "invalid UTF-8", in: "a\xffb\xc3", want: "ab"},
		{name: "runes made of C1-range bytes are kept", in: "é ü \xc2\xa0 ✅", want: "é ü \xc2\xa0 ✅"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, cleanLine(tt.in))
		})
	}
}

func texts(lines []logLine) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.masked)
	}

	return out
}

func TestLogBuffer_Append(t *testing.T) {
	t.Parallel()

	var b logBuffer

	b.append(progress.Stdout, "one\ntw")
	b.append(progress.Stderr, "oops")
	assert.Equal(t, []string{"one", "tw", "oops"}, texts(b.all()), "unfinished lines come last")

	b.append(progress.Stdout, "o\n")
	b.append(progress.Stderr, "!\n")
	assert.Equal(t, []string{"one", "two", "oops!"}, texts(b.all()))
	assert.Equal(t, []bool{false, false, true}, []bool{b.lines[0].stderr, b.lines[1].stderr, b.lines[2].stderr})
	assert.False(t, b.dropped)
}

func TestLogBuffer_KeepsTheEnd(t *testing.T) {
	t.Parallel()

	var b logBuffer

	b.append(progress.Stdout, strings.Repeat("line\n", maxLogLines)+"last\n")
	assert.Len(t, b.lines, maxLogLines+1, "the buffer trims only once it holds twice the limit")
	assert.False(t, b.dropped)

	b.append(progress.Stdout, strings.Repeat("more\n", maxLogLines-2)+"end\n")
	assert.Len(t, b.lines, maxLogLines)
	assert.Equal(t, maxLogLines, b.first)
	assert.Equal(t, "end", b.lines[maxLogLines-1].masked)
	assert.True(t, b.dropped)

	b.append(progress.Stdout, strings.Repeat("x", 2*maxPartialLine))
	assert.Len(t, b.partial[progress.Stdout], maxPartialLine)
}

func out(id string, stream progress.Stream, chunk string) progress.Event {
	return progress.Event{Kind: progress.KindOutput, NodeID: id, Stream: stream, Chunk: chunk}
}

// fakeStore keeps output events like eventstore.Store, for WithOutput.
type fakeStore struct {
	events  map[string][]progress.Event
	dropped int
}

func (s *fakeStore) add(events ...progress.Event) {
	if s.events == nil {
		s.events = make(map[string][]progress.Event)
	}

	for _, e := range events {
		s.events[e.NodeID] = append(s.events[e.NodeID], e)
	}
}

func (s *fakeStore) output(id string) ([]progress.Event, int) {
	return s.events[id], s.dropped
}

func logText(m *Model) []string {
	return texts(m.log.all())
}

func TestModel_LogShowsStoredOutput(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))

	// build ran and wrote two chunks while another node was selected.
	written := []progress.Event{out("0", progress.Stdout, "compiling\n"), out("0", progress.Stdout, "linking\n")}
	store.add(written...)
	press(m, "j")
	send(m, written...)

	press(m, "k")
	assert.Equal(t, "0", m.logNode)
	assert.Equal(t, []string{"compiling", "linking"}, logText(m))
}

func TestModel_LogDoesNotRepeatOutputOnItsWay(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	press(m, "j")

	// The store has three chunks of build's output, but the model has only received the first:
	// the others are still on their way to it.
	chunks := []progress.Event{
		out("0", progress.Stdout, "one\n"), out("0", progress.Stdout, "two\n"), out("0", progress.Stdout, "three\n"),
	}
	store.add(chunks...)
	send(m, chunks[0])

	press(m, "k")
	assert.Equal(t, []string{"one"}, logText(m))

	send(m, chunks[1:]...)
	assert.Equal(t, []string{"one", "two", "three"}, logText(m))
}

func TestModel_LogWithDroppedOutput(t *testing.T) {
	t.Parallel()

	store := &fakeStore{dropped: 5}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	press(m, "j")

	store.add(out("0", progress.Stdout, "tail\n"))

	m.seen["0"] = 6
	press(m, "k")

	assert.Equal(t, []string{"tail"}, logText(m))
	assert.Contains(t, m.View(), "older output dropped")
}

func TestModel_LogWithoutStore(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)

	send(m, out("1/0", progress.Stdout, "not shown\n"), out("0", progress.Stderr, "shown\n"))
	assert.Equal(t, []string{"shown"}, logText(m), "only the selected node's output arrives without a store")
}

// longRun returns a model whose selected command, build, has written n numbered lines.
func longRun(t *testing.T, n int) *Model {
	t.Helper()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}

	send(m, ev(progress.KindStarted, "0", 0), out("0", progress.Stdout, b.String()))

	return m
}

func TestModel_Follow(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)
	require.True(t, m.follow)
	assert.True(t, m.logView.AtBottom(), "following shows the end")

	press(m, "tab", "k")
	assert.False(t, m.follow, "scrolling up stops following")

	send(m, out("0", progress.Stdout, "more\n"))
	assert.False(t, m.logView.AtBottom(), "new output does not move the pane")

	press(m, "f")
	assert.True(t, m.follow)
	assert.True(t, m.logView.AtBottom())

	press(m, "f")
	assert.False(t, m.follow, "f toggles")

	press(m, "G")
	assert.True(t, m.follow, "scrolling to the end follows again")
}

func TestModel_Search(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)

	press(m, "/")
	require.True(t, m.searching)
	assert.Equal(t, paneLog, m.focus)

	press(m, "l", "i", "n", "e", " ", "2")
	assert.Contains(t, m.View(), "/line 2", "the search shows as it is typed")

	press(m, "enter")
	require.False(t, m.searching)
	assert.Equal(t, "line 2", m.query)
	// line 2, then line 20 to line 29.
	require.Len(t, m.matches, 11)
	assert.False(t, m.follow)

	press(m, "n")
	first := m.match

	press(m, "N")
	assert.Equal(t, (first+len(m.matches)-1)%len(m.matches), m.match)

	line := m.matches[m.match]
	assert.GreaterOrEqual(t, line, m.logView.YOffset)
	assert.Less(t, line, m.logView.YOffset+m.logView.Height, "the match is in view")
	assert.Contains(t, m.logTitle(), fmt.Sprintf("/line 2 %d/11", m.match+1))
}

func TestModel_SearchWraps(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)
	m.query = "line 1"

	m.firstMatch()
	require.Len(t, m.matches, 11) // line 1, and line 10 to line 19.

	m.match = len(m.matches) - 1
	press(m, "n")
	assert.Equal(t, 0, m.match)

	press(m, "N")
	assert.Equal(t, len(m.matches)-1, m.match)
}

func TestModel_SearchCancel(t *testing.T) {
	t.Parallel()

	m := longRun(t, 5)

	press(m, "/", "x", "esc")
	assert.False(t, m.searching)
	assert.Empty(t, m.query)

	press(m, "q")
	assert.True(t, m.quitting, "keys are the model's again")
}

func TestModel_LogMasksOutput(t *testing.T) {
	t.Parallel()

	p := testPlan(t)
	for i := range p.Nodes {
		if p.Nodes[i].Label == "build" {
			p.Nodes[i].Label = "build secret"
		}
	}

	m := NewModel(p, t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "secret", "***") }))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	send(m,
		ev(progress.KindStarted, plan.RootID, 0),
		ev(progress.KindStarted, "0", time.Second),
		out("0", progress.Stdout, "token=secret\n"),
	)

	view := m.View()
	assert.NotContains(t, view, "secret")
	assert.Contains(t, view, "token=***")
	assert.Contains(t, ansi.Strip(m.logTitle()), "build ***")

	m.query = "secret"
	m.firstMatch()
	assert.Empty(t, m.matches, "searches see the masked output")
}

func TestModel_OutputIsDrawnOncePerFrame(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.Update(eventMsg{event: ev(progress.KindStarted, "0", 0)})

	_, cmd := m.Update(eventMsg{event: out("0", progress.Stdout, "one\n")})
	require.NotNil(t, cmd, "output asks for a redraw")

	_, again := m.Update(eventMsg{event: out("0", progress.Stdout, "two\n")})
	assert.Nil(t, again, "a redraw is already on its way")
	assert.NotContains(t, m.logView.View(), "one", "output is not drawn as it arrives")

	m.Update(logRenderMsg{})
	assert.Contains(t, m.logView.View(), "one")
	assert.Contains(t, m.logView.View(), "two")

	_, cmd = m.Update(eventMsg{event: out("0", progress.Stdout, "three\n")})
	assert.NotNil(t, cmd, "the next output asks for the next redraw")

	_, cmd = m.Update(eventMsg{event: out("1/0", progress.Stdout, "elsewhere\n")})
	assert.Nil(t, cmd, "output of another node is not drawn")
}

func TestModel_SearchFindsNewOutput(t *testing.T) {
	t.Parallel()

	m := longRun(t, 5)
	m.query = "needle"
	m.firstMatch()
	assert.Empty(t, m.matches)

	send(m, out("0", progress.Stdout, "a needle\nhay\nNEEDLE again\npartial needle"))
	assert.Equal(t, []int{5, 7, 8}, m.matches, "new lines and the unfinished one are searched")

	m.query = "hay"
	m.firstMatch()
	assert.Equal(t, []int{6}, m.matches)
}

func TestModel_SearchAfterTrimming(t *testing.T) {
	t.Parallel()

	m := longRun(t, 0)
	m.query = "x"
	m.firstMatch()

	send(m, out("0", progress.Stdout, "x\n"+strings.Repeat("y\n", maxLogLines)))
	assert.Equal(t, []int{0}, m.matches)

	send(m, out("0", progress.Stdout, strings.Repeat("y\n", maxLogLines-2)+"x\n"))
	assert.Equal(t, []int{maxLogLines - 1}, m.matches, "the match in the dropped lines is gone")
	assert.True(t, m.log.dropped)
}

func TestModel_OutputIsMaskedAgain(t *testing.T) {
	t.Parallel()

	secret := ""
	mask := func(s string) string {
		if secret == "" {
			return s
		}

		return strings.ReplaceAll(s, secret, "***")
	}

	m := NewModel(testPlan(t), t0, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	send(m,
		ev(progress.KindStarted, "0", 0),
		out("0", progress.Stdout, "token=abc\n"),
		out("0", progress.Stderr, "key=abc"),
	)
	require.Contains(t, m.logView.View(), "token=abc")
	require.Contains(t, m.logView.View(), "key=abc", "a line with no newline yet")

	secret = "abc" // Masked during the run.

	m.Update(tickMsg(t0))
	assert.NotContains(t, m.logView.View(), "abc")
	assert.Contains(t, m.logView.View(), "token=***")
	assert.Contains(t, m.logView.View(), "key=***")
}

func TestModel_UnfinishedLineIsMaskedAgain(t *testing.T) {
	t.Parallel()

	secret := ""
	mask := func(s string) string {
		if secret == "" {
			return s
		}

		return strings.ReplaceAll(s, secret, "***")
	}

	m := NewModel(testPlan(t), t0, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	send(m, ev(progress.KindStarted, "0", 0), out("0", progress.Stdout, "plain\ntoken=abc"))
	require.Contains(t, m.logView.View(), "token=abc")

	secret = "abc" // Masked during the run, while only the unfinished line holds it.

	m.Update(tickMsg(t0))
	assert.NotContains(t, m.logView.View(), "abc")
	assert.Contains(t, m.logView.View(), "token=***")
}

func TestModel_OtherNodeStartsUnscrolled(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	long := out("0", progress.Stdout, strings.Repeat("x", 300)+"\n")
	short := out("2/0", progress.Stdout, "short\n")
	store.add(long, short)
	send(m, long, short)

	press(m, "tab", "l", "l", "l")
	require.Positive(t, m.logView.HorizontalScrollPercent())

	press(m, "tab")
	m.selected = "2/0"
	m.refresh()

	assert.Equal(t, "2/0", m.logNode)
	assert.Contains(t, m.logView.View(), "short")
}

func TestModel_SearchKeepsTheViewHeight(t *testing.T) {
	t.Parallel()

	for _, end := range []string{"esc", "enter"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()

			m := longRun(t, 50)
			height := 20

			press(m, "?")
			require.Equal(t, height, lipgloss.Height(m.View()))

			press(m, "/")
			assert.Equal(t, height, lipgloss.Height(m.View()), "while searching")

			height = 24
			m.Update(tea.WindowSizeMsg{Width: 100, Height: height})

			press(m, "l", end)
			assert.False(t, m.searching)
			assert.Equal(t, height, lipgloss.Height(m.View()), "after the search")
		})
	}
}

func TestModel_LogKeepsDroppedFlag(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	store.add(out("0", progress.Stdout, strings.Repeat("line\n", 2*maxLogLines)))

	m := NewModel(testPlan(t), t0, WithOutput(store.output))
	m.seen["0"] = 1
	press(m, "j", "k")

	assert.True(t, m.log.dropped, "the store dropped nothing, but the buffer did")

	press(m, "j")
	assert.False(t, m.log.dropped, "another node starts afresh")
}

func TestModel_ClickDoesNotFollow(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)

	press(m, "f")
	require.False(t, m.follow)
	require.True(t, m.logView.AtBottom())

	click := tea.MouseMsg{X: 80, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	m.Update(click)
	assert.False(t, m.follow, "a click leaves following off")

	m.Update(tea.MouseMsg{X: 80, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	assert.False(t, m.follow)

	m.Update(tea.MouseMsg{X: 80, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	assert.True(t, m.follow, "scrolling the wheel to the end follows again")
}

func TestModel_PastedTextOpensSearch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		msg       tea.KeyMsg
		searching bool
		value     string
	}{
		{name: "typed fast", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/abc")}, searching: true, value: "abc"},
		{
			name: "pasted", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/a b"), Paste: true},
			searching: true, value: "a b",
		},
		{name: "a slash", msg: keyMsg("/"), searching: true},
		{name: "no slash", msg: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("abc"), Paste: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := longRun(t, 5)
			m.Update(tt.msg)

			assert.Equal(t, tt.searching, m.searching)
			assert.Equal(t, tt.value, m.search.Value())

			if tt.searching {
				assert.Equal(t, paneLog, m.focus)
			}
		})
	}
}

func TestModel_PasteIntoSearch(t *testing.T) {
	t.Parallel()

	m := longRun(t, 50)

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/line")})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" 4"), Paste: true})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/x"), Paste: true})
	assert.Equal(t, "line 4/x", m.search.Value(), "while searching, pasted text goes into the search")

	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	press(m, "enter")
	assert.Equal(t, "line 4", m.query)
	assert.Len(t, m.matches, 11) // line 4, and line 40 to line 49.
}

func TestModel_StderrIsStyled(t *testing.T) {
	t.Parallel()

	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.ANSI)
	stderr := r.NewStyle().Foreground(lipgloss.Color("1"))

	m := NewModel(testPlan(t), t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "secret", "***") }))
	m.styles.Stderr = stderr
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

	send(m,
		ev(progress.KindStarted, "0", 0),
		out("0", progress.Stdout, "plain\n"),
		out("0", progress.Stderr, "oops\n"),
		out("0", progress.Stderr, "\x1b[32mgreen\x1b[0m\n"),
		out("0", progress.Stderr, "token=secret\x1b[2K\n"),
		out("0", progress.Stderr, "partial"),
	)

	lines := strings.Split(m.logView.View(), "\n")
	require.GreaterOrEqual(t, len(lines), 5)

	assert.True(t, strings.HasPrefix(lines[0], "plain"), "stdout is not styled: %q", lines[0])
	assert.True(t, strings.HasPrefix(lines[1], stderr.Render("oops")), "stderr is styled: %q", lines[1])
	assert.True(t, strings.HasPrefix(lines[2], "\x1b[32mgreen"), "a line coloured by the command keeps it: %q", lines[2])
	assert.True(t, strings.HasPrefix(lines[3], stderr.Render("token=***")), "cleaned, masked, styled: %q", lines[3])
	assert.Contains(t, lines[4], stderr.Render("partial"), "an unfinished stderr line is styled too")

	m.query = "oops"
	m.firstMatch()
	lines = strings.Split(m.logView.View(), "\n")
	assert.True(t, strings.HasPrefix(lines[1], m.styles.Match.Render("oops")), "the match is highlighted: %q", lines[1])
}

func TestModel_PausedPaneStaysOnItsLinesWhenTrimmed(t *testing.T) {
	t.Parallel()

	m := longRun(t, maxLogLines+maxLogLines/2)

	press(m, "tab", "k")
	require.False(t, m.follow)
	m.logView.SetYOffset(12000)
	require.Contains(t, m.logView.View(), "line 12001")

	var b strings.Builder
	for i := maxLogLines + maxLogLines/2 + 1; i <= 2*maxLogLines; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}

	send(m, out("0", progress.Stdout, b.String()))
	require.Equal(t, maxLogLines, m.log.first, "the buffer was trimmed")

	assert.Equal(t, 2000, m.logView.YOffset)
	assert.True(t, strings.HasPrefix(m.logView.View(), "line 12001 "), "the pane shows the same lines")
}

func TestModel_SearchTakesItsOwnMessages(t *testing.T) {
	t.Parallel()

	m := longRun(t, 5)
	m.search.Cursor.SetMode(cursor.CursorBlink)
	press(m, "/")
	require.True(t, m.searching)

	// A message of the search input's own, not a key: a focused input with a blinking cursor
	// answers it with the command that blinks the cursor.
	want := textinput.New()
	want.Cursor.SetMode(cursor.CursorBlink)
	want.Focus()
	_, wantCmd := want.Update(textinput.Blink())
	require.NotNil(t, wantCmd)

	_, cmd := m.Update(textinput.Blink())
	assert.NotNil(t, cmd, "the search input received the message")

	press(m, "esc")

	_, cmd = m.Update(textinput.Blink())
	assert.Nil(t, cmd, "once the search is closed, the message is not passed on")
}

func TestModel_OtherMessagesWhileNotSearching(t *testing.T) {
	t.Parallel()

	type unknown struct{}

	m := longRun(t, 5)

	_, cmd := m.Update(unknown{})
	assert.Nil(t, cmd)
	assert.False(t, m.searching)
}

func TestMaskANSI(t *testing.T) {
	t.Parallel()

	mask := func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }

	tests := []struct {
		name, in, want string
	}{
		{name: "no escapes", in: "pw=hunter22", want: "pw=***"},
		{name: "a secret split by a colour", in: "pw=hunt\x1b[31mer22\x1b[0m", want: "pw=***"},
		{name: "a whole secret keeps the colours", in: "\x1b[31mpw=hunter22\x1b[0m", want: "\x1b[31mpw=***\x1b[0m"},
		{name: "colours without a secret are kept", in: "\x1b[31mred\x1b[0m", want: "\x1b[31mred\x1b[0m"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, maskANSI(tt.in, mask))
		})
	}
}

func TestModel_DetailMasksSecretsSplitByColours(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }))
	send(m, ev(progress.KindStarted, "0", 0), out("0", progress.Stdout, "pw=hunt\x1b[31mer22\x1b[2K\n"))

	n, ok := m.state.Node("0")
	require.True(t, ok)

	detail := m.detail(n)
	assert.Equal(t, "pw=***", ansi.Strip(detail))
	assert.NotContains(t, detail, "\x1b[2K", "the column shows no escape sequences of the output")
}

func TestModel_SecretsSplitByColoursAreMasked(t *testing.T) {
	t.Parallel()

	for _, stream := range []progress.Stream{progress.Stdout, progress.Stderr} {
		t.Run(stream.String(), func(t *testing.T) {
			t.Parallel()

			secret := ""
			mask := func(s string) string {
				if secret == "" {
					return s
				}

				return strings.ReplaceAll(s, secret, "***")
			}

			m := NewModel(testPlan(t), t0, WithMask(mask))
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})

			split := "pw=hunt\x1b[31mer22\x1b[0m"
			send(m,
				ev(progress.KindStarted, "0", 0),
				out("0", stream, "early "+split+"\n"), // Before the value is masked.
			)
			require.Contains(t, ansi.Strip(m.logView.View()), "hunter22")

			secret = "hunter22"

			send(m,
				out("0", stream, "line "+split+"\n"),
				out("0", stream, "partial "+split),
			)
			m.Update(tickMsg(t0))

			view := ansi.Strip(m.View())
			assert.NotContains(t, view, "hunter22")
			assert.Contains(t, view, "early pw=***", "masked again on the tick")
			assert.Contains(t, view, "line pw=***")
			assert.Contains(t, view, "partial pw=***")

			m.query = "hunter"
			m.firstMatch()
			assert.Empty(t, m.matches, "searches see the masked text")

			m.query = "pw=***"
			m.firstMatch()
			assert.Len(t, m.matches, 3)
		})
	}
}

func TestModel_NoOutputFallbackIsSafe(t *testing.T) {
	t.Parallel()

	m := NewModel(testPlan(t), t0, WithMask(func(s string) string { return strings.ReplaceAll(s, "hunter22", "***") }))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})

	failed := fin("0", time.Second, runbatch.ResultStatusError)
	failed.Diagnostic = "pw=hunt\x1b[31mer22\x1b[2K\x07 bad"
	send(m, ev(progress.KindStarted, "0", 0), failed)

	require.Equal(t, "0", m.logNode)
	require.True(t, m.log.empty(), "the pane shows the node's detail in place of output")

	pane := m.logView.View()
	assert.Contains(t, ansi.Strip(pane), "pw=*** bad")
	assert.NotContains(t, ansi.Strip(pane), "hunter22")
	assert.NotContains(t, pane, "\x1b[2K")
	assert.NotContains(t, pane, "\x07")
}

func TestModel_MaskedAgainFromWhatWasWritten(t *testing.T) {
	t.Parallel()

	secret := ""
	mask := func(s string) string {
		if secret == "" {
			return s
		}

		return strings.ReplaceAll(s, secret, "***")
	}

	m := NewModel(testPlan(t), t0, WithMask(mask))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	send(m,
		ev(progress.KindStarted, "0", 0),
		out("0", progress.Stdout, "token=abc\tdef\n"),
		out("0", progress.Stderr, "key=abc\tdef"),
	)
	require.Contains(t, m.logView.View(), "token=abc    def", "the tab is drawn as spaces")

	secret = "abc\tdef" // Masked during the run, with what cleaning changes.

	m.Update(tickMsg(t0))

	view := ansi.Strip(m.logView.View())
	assert.NotContains(t, view, "abc")
	assert.Contains(t, view, "token=***")
	assert.Contains(t, view, "key=***")
}
