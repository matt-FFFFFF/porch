// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import (
	"io"
	"os"
	"time"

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
	state    *State
	name     string
	mask     func(string) string
	styles   *Styles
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
	m := &Model{
		state:    NewState(p, start),
		name:     p.Name,
		mask:     func(s string) string { return s },
		styles:   NewStyles(),
		viewport: viewport.New(defaultWidth, defaultHeight),
		now:      time.Now,
	}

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
		m.state.Apply(msg.event)
	case runDoneMsg:
		m.done = true
		m.showSummary()
	case copiedMsg:
		m.copied(msg)
	case tickMsg:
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
		if cmd, handled := m.handleKey(msg); handled {
			return m, cmd
		}

		var cmd tea.Cmd

		m.viewport, cmd = m.viewport.Update(msg)

		return m, cmd
	case tea.MouseMsg:
		var cmd tea.Cmd

		m.viewport, cmd = m.viewport.Update(msg)

		return m, cmd
	}

	m.refresh()

	return m, nil
}

// handleKey handles the keys the viewport does not.
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+c":
		if m.static {
			// Nothing runs: close the plan preview as q does.
			m.quitting = true

			return tea.Quit, true
		}

		// Interrupt porch as the terminal would, so the run stops as it does without the TUI.
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Signal(os.Interrupt)
		}

		return nil, true
	case "q":
		m.quitting = true

		return tea.Quit, true
	case "y":
		if m.summary.id != "" {
			return m.copyFailure(), true
		}
	}

	return nil, false
}

// resize sets the size of the terminal and fits the viewport into what the header and footer leave.
func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	m.viewport.Width = max(width-borderSize, 1)
	m.viewport.Height = max(height-m.chromeHeight(), 1)
	m.refresh()
}

// refresh renders the tree into the viewport.
func (m *Model) refresh() {
	m.viewport.SetContent(m.renderTree())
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
	}
}
