// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"io"
	"os"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/progress"
)

const (
	tickInterval = time.Second // How often durations and the ETA are redrawn.

	defaultWidth  = 80
	defaultHeight = 24
)

// eventMsg carries an event of the run to the model.
type eventMsg struct{ event progress.Event }

// runDoneMsg says the run is over and every event has been delivered.
type runDoneMsg struct{}

// tickMsg redraws what changes with time.
type tickMsg time.Time

// signalMsg says porch received a signal.
type signalMsg struct{ signal os.Signal }

// Model is the Bubble Tea model of the TUI. Update is the only code that changes it.
type Model struct {
	state  *State
	name   string
	mask   func(string) string
	styles *Styles
	// viewport shows the tree.
	viewport viewport.Model
	width    int
	height   int
	now      func() time.Time
	done     bool
	quitting bool

	// static is true for a plan shown without running it (see NewPlanModel).
	static bool
	// summary is about the first failure, once a run has finished with one (see summary.go).
	summary summary
	// clipboard is where y writes the OSC 52 sequence that copies to the clipboard, nil for nowhere.
	clipboard io.Writer
	// maskEnv names variables masked beyond the plan's, whose values the summary hides.
	maskEnv []string

	keys     keyMap
	help     help.Model
	focus    pane
	filter   filter
	rows     []row           // The rows of the tree as shown.
	selected string          // The ID of the selected node.
	cursorAt int             // The row of the selected node when the tree was last scrolled to it.
	collapse map[string]bool // The batches the user collapsed.
	// autoSelect selects each command as it starts, until the user moves the selection.
	autoSelect bool

	logView  viewport.Model // The output of the selected node.
	log      logBuffer
	logNode  string // The ID of the node whose output log holds.
	logDirty bool   // log has changed since logView was last set: draw it now.
	// logPending is true when output arrived since logView was last set; renderDue is true while a
	// logRenderMsg is on its way to draw it.
	logPending, renderDue bool
	logFirst              int  // log.first when logView was last set.
	follow                bool // The log pane keeps the end of the output in view.
	output                OutputFunc
	seen                  map[string]int // The number of output events received for each node.

	search    textinput.Model
	searching bool   // The user is typing a search.
	query     string // The search in the output.
	matches   []int  // The lines of the output that hold the query.
	// lineMatches are the matches among the buffer's whole lines, numbered from the start of the
	// node's output (see logBuffer.first), and scanned is how many of those lines were searched.
	lineMatches []int
	scanned     int
	match       int // The index in matches of the current match.

	signals     <-chan os.Signal
	signalCount int
	lastSignal  os.Signal
	signalTime  time.Time
}

// Option configures a Model.
type Option func(*Model)

// WithMask masks the text the model draws with mask, as the run's masks stand when it is drawn:
// the labels from the plan are not masked, and values can be masked during the run.
func WithMask(mask func(string) string) Option {
	return func(m *Model) {
		if mask != nil {
			m.mask = mask
		}
	}
}

// NewModel returns the model of a run of the plan that started at start, showing every node pending.
func NewModel(p *plan.Plan, start time.Time, opts ...Option) *Model {
	search := textinput.New()
	search.Prompt = "/"
	search.Placeholder = "search the output"
	search.Cursor.SetMode(cursor.CursorStatic)

	m := &Model{
		state:      NewState(p, start),
		name:       p.Name,
		mask:       func(s string) string { return s },
		styles:     NewStyles(),
		viewport:   viewport.New(defaultWidth, defaultHeight),
		now:        time.Now,
		keys:       defaultKeys(),
		help:       help.New(),
		collapse:   make(map[string]bool),
		autoSelect: true,
		cursorAt:   -1,
		logView:    viewport.New(defaultWidth, defaultHeight),
		follow:     true,
		seen:       make(map[string]int),
		search:     search,
	}

	// The keys are the model's own: the viewports only scroll with the mouse.
	m.viewport.KeyMap = viewport.KeyMap{}
	m.logView.KeyMap = viewport.KeyMap{}

	for _, o := range opts {
		o(m)
	}

	// Draw the first frame now: Bubble Tea shows it before any message arrives.
	m.resize(defaultWidth, defaultHeight)

	return m
}

// State returns the state of the run.
func (m *Model) State() *State {
	return m.state
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	if m.static {
		return nil
	}

	return tea.Batch(tick(), m.listenForSignals())
}

// tick returns a command that sends a tickMsg after tickInterval.
func tick() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// listenForSignals returns a command that waits for the next signal, or nil without a channel.
func (m *Model) listenForSignals() tea.Cmd {
	if m.signals == nil {
		return nil
	}

	ch := m.signals

	return func() tea.Msg {
		sig, ok := <-ch
		if !ok {
			return nil
		}

		return signalMsg{signal: sig}
	}
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case eventMsg:
		m.apply(msg.event)
		m.refresh()

		return m, m.scheduleLogRender()
	case logRenderMsg:
		m.renderDue = false

		if m.logPending {
			m.renderLog()
		}

		return m, nil
	case runDoneMsg:
		m.done = true
		m.showSummary()
	case copiedMsg:
		m.copied(msg)
	case tickMsg:
		// A value can be masked during the run: mask the output shown again.
		if m.log.remask() {
			m.resetMatches()
			m.logDirty = true
		}

		m.refresh()

		return m, tick()
	case signalMsg:
		if m.signalCount == 0 {
			m.signalTime = m.now()
		}

		m.signalCount++
		m.lastSignal = msg.signal
		m.resize(m.width, m.height)

		return m, m.listenForSignals()
	case tea.WindowSizeMsg:
		if msg.Width <= 0 || msg.Height <= 0 {
			// The terminal did not say how big it is.
			msg.Width, msg.Height = defaultWidth, defaultHeight
		}

		m.resize(msg.Width, msg.Height)
	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		m.refresh()

		return m, cmd
	case tea.MouseMsg:
		m.handleMouse(msg)

		return m, nil
	default:
		if m.searching {
			// The search input's own messages, such as the clipboard's text after ctrl+v.
			var cmd tea.Cmd

			m.search, cmd = m.search.Update(msg)
			m.refresh()

			return m, cmd
		}
	}

	m.refresh()

	return m, nil
}

// apply applies an event of the run.
func (m *Model) apply(e progress.Event) {
	if e.Kind == progress.KindExpanded && m.under(m.selected, e.NodeID) {
		// The commands under the foreach are replaced: select the foreach rather than lose the place.
		m.selected = e.NodeID
	}

	m.state.Apply(e)

	switch e.Kind {
	case progress.KindOutput:
		m.receiveOutput(e)
	case progress.KindStarted:
		// Show the output of the command that started last, until the user picks a node.
		if n, ok := m.state.Node(e.NodeID); ok && m.autoSelect && n.Leaf() && m.filter == filterAll {
			m.selected = n.ID
		}
	case progress.KindReady, progress.KindSkipped, progress.KindFinished, progress.KindExpanded:
	}
}

// handleKey handles a key and returns the command it needs, if any.
func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.searching {
		return m.handleSearchKey(msg)
	}

	k := m.keys

	switch {
	case m.static && key.Matches(msg, k.Interrupt):
		// Nothing runs: close the plan preview as q does.
		m.quitting = true

		return tea.Quit
	case key.Matches(msg, k.Interrupt):
		// Interrupt porch as the terminal would, so the run stops as it does without the TUI.
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Signal(os.Interrupt)
		}
	case key.Matches(msg, k.Quit):
		m.quitting = true

		return tea.Quit
	case key.Matches(msg, k.Copy):
		return m.copyFailure()
	case key.Matches(msg, k.Help):
		m.help.ShowAll = !m.help.ShowAll
		m.resize(m.width, m.height)
	case key.Matches(msg, k.SwitchPane):
		m.focus = 1 - m.focus
	case key.Matches(msg, k.ShowOutput):
		m.focus = paneLog
	case key.Matches(msg, k.NextFailure):
		m.nextFailure()
	case key.Matches(msg, k.Filter):
		m.filter = m.filter.next()
		m.autoSelect = false
	case key.Matches(msg, k.Follow):
		m.follow = !m.follow
		if m.follow {
			m.logView.GotoBottom()
		}
	case key.Matches(msg, k.Search):
		return m.startSearch(m.query)
	case k.Search.Enabled() && msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && msg.Runes[0] == '/':
		// Text pasted, or typed faster than it is read, arrives as one key: "/abc" searches for abc.
		return m.startSearch(string(msg.Runes[1:]))
	case key.Matches(msg, k.NextMatch):
		m.jumpToMatch(1)
	case key.Matches(msg, k.PrevMatch):
		m.jumpToMatch(-1)
	case m.focus == paneLog:
		m.handleLogKey(msg)
	default:
		m.handleTreeKey(msg)
	}

	return nil
}

// startSearch opens the search input, holding text, and gives the output pane the focus.
func (m *Model) startSearch(text string) tea.Cmd {
	m.searching = true
	m.focus = paneLog
	m.search.SetValue(text)
	m.search.CursorEnd()
	// The search input takes the help's place, which can be taller.
	m.resize(m.width, m.height)

	return m.search.Focus()
}

// stopSearch closes the search input and fits the panes to the help that takes its place again.
func (m *Model) stopSearch() {
	m.searching = false
	m.search.Blur()
	m.resize(m.width, m.height)
}

// handleSearchKey handles a key while the user types a search: enter searches, esc cancels.
func (m *Model) handleSearchKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEnter:
		m.query = m.search.Value()
		m.stopSearch()
		m.firstMatch()
	case tea.KeyEsc:
		m.stopSearch()
	case tea.KeyCtrlC:
		m.stopSearch()

		return m.handleKey(msg)
	default:
		var cmd tea.Cmd

		m.search, cmd = m.search.Update(msg)

		return cmd
	}

	return nil
}

// handleTreeKey handles a key that moves in the tree.
func (m *Model) handleTreeKey(msg tea.KeyMsg) {
	k := m.keys
	page := max(m.viewport.Height-1, 1)

	switch {
	case key.Matches(msg, k.Up):
		m.moveCursor(-1)
	case key.Matches(msg, k.Down):
		m.moveCursor(1)
	case key.Matches(msg, k.PageUp):
		m.moveCursor(-page)
	case key.Matches(msg, k.PageDown):
		m.moveCursor(page)
	case key.Matches(msg, k.Top):
		m.moveCursor(-len(m.rows))
	case key.Matches(msg, k.Bottom):
		m.moveCursor(len(m.rows))
	case key.Matches(msg, k.Collapse):
		m.collapseSelected()
	case key.Matches(msg, k.Expand):
		m.expandSelected()
	case key.Matches(msg, k.Toggle):
		m.toggleSelected()
	}
}

// handleLogKey handles a key that scrolls the log pane.
func (m *Model) handleLogKey(msg tea.KeyMsg) {
	k := m.keys
	v := &m.logView

	switch {
	case key.Matches(msg, k.Up):
		v.ScrollUp(1)
	case key.Matches(msg, k.Down):
		v.ScrollDown(1)
	case key.Matches(msg, k.PageUp):
		v.PageUp()
	case key.Matches(msg, k.PageDown, k.Toggle):
		v.PageDown()
	case key.Matches(msg, k.Top):
		v.GotoTop()
	case key.Matches(msg, k.Bottom):
		v.GotoBottom()
	case key.Matches(msg, k.Collapse):
		v.ScrollLeft(tabWidth)
	case key.Matches(msg, k.Expand):
		v.ScrollRight(tabWidth)
	default:
		return
	}

	m.updateFollow()
}

// handleMouse scrolls the pane under the mouse.
func (m *Model) handleMouse(msg tea.MouseMsg) {
	treeWidth, _ := m.paneWidths()

	if m.split() && msg.X >= treeWidth || !m.split() && m.focus == paneLog {
		m.logView, _ = m.logView.Update(msg)

		// Only scrolling changes whether the pane follows the output; a click does not.
		if tea.MouseEvent(msg).IsWheel() {
			m.updateFollow()
		}

		return
	}

	m.viewport, _ = m.viewport.Update(msg)
}

// resize sets the size of the terminal and fits the panes into what the header and footer leave.
func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	m.help.Width = width
	m.search.Width = max(width-lipgloss.Width(m.search.Prompt)-1, 1)

	paneHeight := max(height-m.chromeHeight(), borderSize+2) //nolint:mnd // A title and a line.
	treeWidth, logWidth := m.paneWidths()

	m.viewport.Width = max(treeWidth-borderSize, 1)
	m.viewport.Height = max(paneHeight-borderSize, 1)
	m.logView.Width = max(logWidth-borderSize, 1)
	m.logView.Height = max(paneHeight-borderSize-1, 1) // The title takes a line.
	m.logDirty = true
	m.cursorAt = -1
	m.refresh()
}

// refresh renders the tree and the output of the selected node into their panes.
func (m *Model) refresh() {
	m.rows = m.visibleRows()
	m.fixSelection()
	m.viewport.SetContent(m.renderTree())

	if i := m.cursor(); i != m.cursorAt {
		m.cursorAt = i
		m.scrollToCursor()
	}

	if m.selected != m.logNode {
		m.loadLog()
	}

	// The placeholder of a node with no output shows its detail, which events change.
	if m.logDirty || m.log.empty() {
		m.renderLog()
	}
}

// Styles holds the styles of the TUI.
type Styles struct {
	Title      lipgloss.Style
	Pending    lipgloss.Style
	Running    lipgloss.Style
	Success    lipgloss.Style
	Skipped    lipgloss.Style
	Failed     lipgloss.Style
	Output     lipgloss.Style
	Error      lipgloss.Style
	Help       lipgloss.Style
	TreeBranch lipgloss.Style
	Border     lipgloss.Style
	// Focus is the border of the pane that has the focus.
	Focus lipgloss.Style
	// Selected is the label of the selected node.
	Selected lipgloss.Style
	// Match is the current search match in the output.
	Match lipgloss.Style
	// Stderr is the output a command wrote to stderr.
	Stderr lipgloss.Style
}

// NewStyles returns the default styles.
func NewStyles() *Styles {
	return &Styles{
		Title:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")),
		Pending:    lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Running:    lipgloss.NewStyle().Foreground(lipgloss.Color("11")).Bold(true),
		Success:    lipgloss.NewStyle().Foreground(lipgloss.Color("10")),
		Skipped:    lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Italic(true),
		Failed:     lipgloss.NewStyle().Foreground(lipgloss.Color("9")),
		Output:     lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Italic(true),
		Error:      lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Italic(true),
		Help:       lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		TreeBranch: lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Border:     lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")),
		Focus:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("12")),
		Selected:   lipgloss.NewStyle().Reverse(true),
		Match:      lipgloss.NewStyle().Reverse(true),
		Stderr:     lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Faint(true),
	}
}
