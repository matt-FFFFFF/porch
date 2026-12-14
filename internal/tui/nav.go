// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package tui

import "strings"

// filter limits the tree to some of the nodes.
type filter int

const (
	// filterAll shows every node.
	filterAll filter = iota
	// filterFailed shows the nodes that failed or were cancelled, and the batches above them.
	filterFailed
	// filterRunning shows the nodes that are running, and the batches above them.
	filterRunning
)

// String returns the name of the filter.
func (f filter) String() string {
	switch f {
	case filterFailed:
		return "failed"
	case filterRunning:
		return "running"
	case filterAll:
		return "all"
	default:
		return "all"
	}
}

// next returns the filter after f: all, failed, running, then all again.
func (f filter) next() filter {
	return (f + 1) % (filterRunning + 1)
}

// matches reports whether the filter keeps the node for itself, not for a node under it.
func (f filter) matches(n *Node) bool {
	switch f {
	case filterFailed:
		return failed(n)
	case filterRunning:
		return n.Status == StatusRunning
	case filterAll:
		return true
	default:
		return true
	}
}

// failed reports whether the node failed or was cancelled.
func failed(n *Node) bool {
	return n.Status == StatusFailed || n.Status == StatusCancelled
}

// pane is a pane of the TUI.
type pane int

const (
	// paneTree is the tree of the run.
	paneTree pane = iota
	// paneLog is the output of the selected node.
	paneLog
)

// row is a line of the tree as shown: a node that the filter keeps and no collapsed batch hides.
type row struct {
	node *Node
	// prefix is the tree's branches in front of the node.
	prefix string
}

// visibleRows returns the rows of the tree, in plan order.
func (m *Model) visibleRows() []row {
	root, ok := m.state.Node(m.state.Root)
	if !ok {
		return nil
	}

	keep := make(map[string]bool)
	m.markKept(root, keep)

	var (
		rows []row
		walk func(n *Node, indent string)
	)

	walk = func(n *Node, indent string) {
		var kids []*Node

		for _, id := range n.Children {
			if c, ok := m.state.Node(id); ok && keep[id] {
				kids = append(kids, c)
			}
		}

		for i, c := range kids {
			branch, next := "├── ", "│   "
			if i == len(kids)-1 {
				branch, next = "└── ", "    "
			}

			rows = append(rows, row{node: c, prefix: indent + branch})

			if !m.collapse[c.ID] {
				walk(c, indent+next)
			}
		}
	}

	walk(root, "")

	return rows
}

// markKept marks in keep the nodes under n that the filter keeps, for themselves or for a node under
// them, and reports whether it kept any, or n itself.
func (m *Model) markKept(n *Node, keep map[string]bool) bool {
	kept := m.filter.matches(n)

	for _, id := range n.Children {
		if c, ok := m.state.Node(id); ok && m.markKept(c, keep) {
			kept = true
		}
	}

	keep[n.ID] = kept

	return kept
}

// cursor returns the index of the selected node's row, or -1 if it has none.
func (m *Model) cursor() int {
	for i, r := range m.rows {
		if r.node.ID == m.selected {
			return i
		}
	}

	return -1
}

// fixSelection selects a visible node when the selected one is hidden: the nearest batch above it
// that is shown, or else the first row.
func (m *Model) fixSelection() {
	if len(m.rows) == 0 || m.cursor() >= 0 {
		return
	}

	for n, ok := m.state.Node(m.selected); ok; n, ok = m.state.Node(n.Parent) {
		for _, r := range m.rows {
			if r.node.ID == n.ID {
				m.selected = n.ID

				return
			}
		}
	}

	// The node is gone: node IDs are paths, so select the nearest batch above it that is shown.
	for id := m.selected; ; {
		i := strings.LastIndexByte(id, '/')
		if i < 0 {
			break
		}

		id = id[:i]

		for _, r := range m.rows {
			if r.node.ID == id {
				m.selected = id

				return
			}
		}
	}

	m.selected = m.rows[0].node.ID
}

// under reports whether the node id is the node batch or one under it.
func (m *Model) under(id, batch string) bool {
	for n, ok := m.state.Node(id); ok; n, ok = m.state.Node(n.Parent) {
		if n.ID == batch {
			return true
		}
	}

	return false
}

// moveCursor moves the selection by delta rows, within the tree.
func (m *Model) moveCursor(delta int) {
	if len(m.rows) == 0 {
		return
	}

	i := min(max(m.cursor()+delta, 0), len(m.rows)-1)
	m.selected = m.rows[i].node.ID
	m.autoSelect = false
	// Scroll the selection back into view even if it did not move, as the wheel can scroll it out.
	m.cursorAt = -1
}

// collapseSelected collapses the selected batch, or selects its batch if it is a command or collapsed.
func (m *Model) collapseSelected() {
	n, ok := m.state.Node(m.selected)
	if !ok {
		return
	}

	m.autoSelect = false

	if n.Batch && len(n.Children) > 0 && !m.collapse[n.ID] {
		m.collapse[n.ID] = true

		return
	}

	if n.Parent != "" && n.Parent != m.state.Root {
		m.selected = n.Parent
	}
}

// expandSelected expands the selected batch, or selects its first node if it is expanded already.
func (m *Model) expandSelected() {
	n, ok := m.state.Node(m.selected)
	if !ok || !n.Batch {
		return
	}

	m.autoSelect = false

	if m.collapse[n.ID] {
		delete(m.collapse, n.ID)

		return
	}

	if i := m.cursor(); i >= 0 && i+1 < len(m.rows) && m.rows[i+1].node.Parent == n.ID {
		m.selected = m.rows[i+1].node.ID
	}
}

// toggleSelected collapses or expands the selected batch.
func (m *Model) toggleSelected() {
	n, ok := m.state.Node(m.selected)
	if !ok || !n.Batch || len(n.Children) == 0 {
		return
	}

	m.autoSelect = false

	if m.collapse[n.ID] {
		delete(m.collapse, n.ID)
	} else {
		m.collapse[n.ID] = true
	}
}

// nextFailure selects the next node after the selected one, in plan order and round to the start,
// that failed or was cancelled while none of the nodes under it did: where the failure began. It
// shows the node: the batches above it are expanded, and a filter that hides it is cleared.
func (m *Model) nextFailure() {
	var (
		order []*Node
		after = -1
	)

	m.state.Walk(func(n *Node, _ int, _ bool) {
		if n.ID == m.selected {
			after = len(order)
		}

		if failed(n) && !m.failedUnder(n) {
			order = append(order, n)
		}
	})

	if len(order) == 0 {
		return
	}

	// after is the number of failures before the selected node, so order[after] comes after it,
	// unless the selected node is itself a failure.
	i := 0
	if after >= 0 {
		i = after
		if i < len(order) && order[i].ID == m.selected {
			i++
		}
	}

	n := order[i%len(order)]
	m.selected = n.ID
	m.autoSelect = false
	m.cursorAt = -1
	m.reveal(n)
}

// reveal shows the node in the tree: the batches above it are expanded, and a filter that hides it
// is cleared.
func (m *Model) reveal(n *Node) {
	if !m.filter.matches(n) {
		m.filter = filterAll
	}

	for p, ok := m.state.Node(n.Parent); ok; p, ok = m.state.Node(p.Parent) {
		delete(m.collapse, p.ID)
	}
}

// failureShown reports whether a node of the tree failed or was cancelled, so e has one to select.
// The root has no row: when only it failed, the status line says why.
func (m *Model) failureShown() bool {
	shown := false

	m.state.Walk(func(n *Node, _ int, _ bool) {
		shown = shown || failed(n)
	})

	return shown
}

// rootMessage returns why the run failed, from its root node.
func (m *Model) rootMessage() string {
	if root, ok := m.state.Node(m.state.Root); ok && root.Message != "" {
		return root.Message
	}

	return "the run did not finish"
}

// failedUnder reports whether a node under n failed or was cancelled.
func (m *Model) failedUnder(n *Node) bool {
	for _, id := range n.Children {
		if c, ok := m.state.Node(id); ok && (failed(c) || m.failedUnder(c)) {
			return true
		}
	}

	return false
}

// scrollToCursor scrolls the tree so the selected row is in view.
func (m *Model) scrollToCursor() {
	i := m.cursor()
	if i < 0 {
		return
	}

	switch {
	case i < m.viewport.YOffset:
		m.viewport.SetYOffset(i)
	case i >= m.viewport.YOffset+m.viewport.Height:
		m.viewport.SetYOffset(i - m.viewport.Height + 1)
	}
}
