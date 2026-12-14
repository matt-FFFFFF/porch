// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"maps"
	"slices"
	"strings"
)

// FormatVersion is the version of the plan file format this package reads and writes.
const FormatVersion = 1

// RootID is the ID of the root node of every plan. The IDs of its children are not prefixed with it.
const RootID = "."

// Command types the plan knows the spec of.
const (
	TypeShell            = "shell"
	TypePwsh             = "pwsh"
	TypeService          = "service"
	TypeSerial           = "serial"
	TypeParallel         = "parallel"
	TypeGraph            = "graph"
	TypeForEachDirectory = "foreachdirectory"
	TypeCopyCwdToTemp    = "copycwdtotemp"
)

// DefaultLabel is the label of a command that has no name.
const DefaultLabel = "Command"

// Plan is a compiled configuration. Nodes are listed in definition order (depth first) and refer to
// each other by ID. Treat a Plan as read-only once Finalize has returned it: the accessors return copies.
type Plan struct {
	// FormatVersion is the version of the plan file format, see FormatVersion.
	FormatVersion int `json:"format_version"`
	// PorchVersion is the version of porch that made the plan.
	PorchVersion string `json:"porch_version"`
	// Name is the name of the configuration.
	Name string `json:"name"`
	// MaskEnv names the environment variables whose values are masked in all output.
	MaskEnv []string `json:"mask_env,omitempty"`
	// Root is the ID of the root node.
	Root string `json:"root"`
	// Nodes are the nodes of the plan, in definition order.
	Nodes []Node `json:"nodes"`
	// Checksum is "sha256:<hex>" of the document with an empty checksum. It is set by Write.
	Checksum string `json:"checksum"`

	index map[string]int
}

// Node is one command or batch of a plan.
type Node struct {
	// ID identifies the node in the plan: its parent's ID and its own segment, joined by "/".
	// The segment is the user id when the command has one, otherwise its index in its parent.
	ID string `json:"id"`
	// Type is the command type, e.g. "shell" or "serial".
	Type string `json:"type"`
	// Label is the name of the command, as written in the configuration.
	Label string `json:"label,omitempty"`
	// LabelPath is the label of every node from the root down to this one.
	LabelPath []string `json:"label_path"`
	// Parent is the ID of the batch the node is in; empty for the root.
	Parent string `json:"parent,omitempty"`
	// Children are the IDs of the nodes in this batch, in definition order. They group the plan for display.
	Children []string `json:"children,omitempty"`
	// Needs are the IDs of the nodes that finish before this one starts: the previous sibling in a
	// serial batch, the depends_on siblings in a graph.
	Needs []string `json:"needs,omitempty"`
	// LocalID is the id the configuration gives the command, if any.
	LocalID string `json:"local_id,omitempty"`
	// DependsOn lists the ids, as written in the configuration, of the siblings this command depends on.
	DependsOn []string `json:"depends_on,omitempty"`
	// Cwd is the working directory, resolved against the batches above it when the plan was made.
	Cwd string `json:"cwd"`
	// CwdRel is the working directory as written for this command, relative to its batch's when not absolute.
	CwdRel string `json:"cwd_rel,omitempty"`
	// CwdKnownAfterApply is true when the working directory is only known when the plan runs:
	// after a copycwdtotemp, or under a foreachdirectory with item_relative.
	CwdKnownAfterApply bool `json:"cwd_known_after_apply,omitempty"`
	// Env is the environment of the command, merged with that of its batches; its own values win.
	Env map[string]string `json:"env,omitempty"`
	// EnvRefs names masked environment variables whose values were withheld from the plan file.
	// They are read from porch's environment when the plan is applied.
	EnvRefs []string `json:"env_refs,omitempty"`
	// If is the if expression, if any.
	If string `json:"if,omitempty"`
	// IfStatic is the value of the if expression when it reads nothing that is only known at run time.
	IfStatic *bool `json:"if_static,omitempty"`
	// RunsOn is the runs_on_condition.
	RunsOn string `json:"runs_on"`
	// RunsOnExitCodes are the exit codes for runs_on_condition exit-codes.
	RunsOnExitCodes []int `json:"runs_on_exit_codes,omitempty"`
	// Timeout is the timeout as a Go duration, empty for none.
	Timeout string `json:"timeout,omitempty"`
	// Template is true for nodes under a foreachdirectory: they run once per item, with IDs made at run time.
	Template bool `json:"template,omitempty"`
	// Spec holds the settings of the command type.
	Spec Spec `json:"spec"`

	// kids is the tree the compiler builds; Finalize turns it into Children.
	kids []*Node
}

// AddChild appends a child to the node, while the plan is being compiled.
func (n *Node) AddChild(c *Node) {
	n.kids = append(n.kids, c)
}

// Kids returns the children added with AddChild.
func (n *Node) Kids() []*Node {
	return n.kids
}

// EffectiveLabel returns the label, or DefaultLabel when it is empty.
func (n *Node) EffectiveLabel() string {
	if n.Label == "" {
		return DefaultLabel
	}

	return n.Label
}

// clone returns a deep copy of the node, without kids.
func (n Node) clone() Node {
	c := n
	c.LabelPath = slices.Clone(n.LabelPath)
	c.Children = slices.Clone(n.Children)
	c.Needs = slices.Clone(n.Needs)
	c.DependsOn = slices.Clone(n.DependsOn)
	c.Env = maps.Clone(n.Env)
	c.EnvRefs = slices.Clone(n.EnvRefs)
	c.RunsOnExitCodes = slices.Clone(n.RunsOnExitCodes)

	if n.IfStatic != nil {
		b := *n.IfStatic
		c.IfStatic = &b
	}

	if n.Spec != nil {
		c.Spec = n.Spec.clone()
	}

	c.kids = nil

	return c
}

// Node returns a copy of the node with the given ID.
func (p *Plan) Node(id string) (Node, bool) {
	i, ok := p.lookup()[id]
	if !ok {
		return Node{}, false
	}

	return p.Nodes[i].clone(), true
}

// Children returns copies of the children of the node with the given ID.
func (p *Plan) Children(id string) []Node {
	n, ok := p.Node(id)
	if !ok {
		return nil
	}

	out := make([]Node, 0, len(n.Children))

	for _, c := range n.Children {
		if cn, ok := p.Node(c); ok {
			out = append(out, cn)
		}
	}

	return out
}

func (p *Plan) lookup() map[string]int {
	if p.index == nil || len(p.index) != len(p.Nodes) {
		p.index = make(map[string]int, len(p.Nodes))
		for i, n := range p.Nodes {
			p.index[n.ID] = i
		}
	}

	return p.index
}

// Tree returns a copy of the plan as a tree of nodes linked by AddChild, rooted at the root node,
// so it can be finalized again (see Combine).
func (p *Plan) Tree() *Node {
	idx := p.lookup()

	var build func(id string) *Node

	build = func(id string) *Node {
		i, ok := idx[id]
		if !ok {
			return nil
		}

		n := p.Nodes[i].clone()

		for _, c := range p.Nodes[i].Children {
			if k := build(c); k != nil {
				n.AddChild(k)
			}
		}

		return &n
	}

	return build(p.Root)
}

// Clone returns a deep copy of the plan.
func (p *Plan) Clone() *Plan {
	c := *p
	c.MaskEnv = slices.Clone(p.MaskEnv)
	c.Nodes = make([]Node, len(p.Nodes))

	for i, n := range p.Nodes {
		c.Nodes[i] = n.clone()
	}

	c.index = nil

	return &c
}

// childID returns the ID of a child with the given segment.
func childID(parent, segment string) string {
	if parent == RootID {
		return segment
	}

	return parent + "/" + segment
}

// isAllDigits reports whether s is non-empty and only digits.
func isAllDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
