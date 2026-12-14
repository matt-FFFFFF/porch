// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import "github.com/charmbracelet/bubbles/key"

// keyMap holds the TUI's key bindings. It implements help.KeyMap, so the help shows them.
type keyMap struct {
	Move, Fold                              key.Binding // Only shown in the short help.
	Up, Down, PageUp, PageDown, Top, Bottom key.Binding
	Collapse, Expand, Toggle                key.Binding
	SwitchPane, ShowOutput                  key.Binding
	NextFailure, Filter, Copy               key.Binding
	Follow, Search, NextMatch, PrevMatch    key.Binding
	Help, Quit, Interrupt                   key.Binding
}

// defaultKeys returns the TUI's key bindings. Copy is enabled once the run has failed (see
// Model.showSummary).
func defaultKeys() keyMap {
	return keyMap{
		Move:        key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑/↓", "move")),
		Fold:        key.NewBinding(key.WithKeys("left", "right"), key.WithHelp("←/→", "fold")),
		Up:          key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:        key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		PageUp:      key.NewBinding(key.WithKeys("pgup", "ctrl+u"), key.WithHelp("pgup", "page up")),
		PageDown:    key.NewBinding(key.WithKeys("pgdown", "ctrl+d"), key.WithHelp("pgdn", "page down")),
		Top:         key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("g/home", "top")),
		Bottom:      key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("G/end", "bottom")),
		Collapse:    key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "collapse")),
		Expand:      key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "expand")),
		Toggle:      key.NewBinding(key.WithKeys(" "), key.WithHelp("space", "collapse/expand")),
		SwitchPane:  key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "switch pane")),
		ShowOutput:  key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "go to output")),
		NextFailure: key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "next failure")),
		Filter:      key.NewBinding(key.WithKeys("F"), key.WithHelp("F", "filter")),
		Copy:        key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "copy failure"), key.WithDisabled()),
		Follow:      key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "follow output")),
		Search:      key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
		NextMatch:   key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next match")),
		PrevMatch:   key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "previous match")),
		Help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Quit:        key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
		Interrupt:   key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "stop the run")),
	}
}

// ShortHelp implements help.KeyMap.
func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Move, k.Fold, k.SwitchPane, k.NextFailure, k.Copy, k.Filter, k.Search, k.Help, k.Quit}
}

// FullHelp implements help.KeyMap.
func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.PageUp, k.PageDown, k.Top, k.Bottom},
		{k.Collapse, k.Expand, k.Toggle, k.SwitchPane, k.ShowOutput},
		{k.NextFailure, k.Copy, k.Filter, k.Follow, k.Search, k.NextMatch, k.PrevMatch},
		{k.Help, k.Quit, k.Interrupt},
	}
}
