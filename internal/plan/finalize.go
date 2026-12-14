// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var (
	// ErrDuplicateID is returned when two commands in the same batch have the same id.
	ErrDuplicateID = errors.New("duplicate command id")
	// ErrUnknownDependency is returned when depends_on names an id that is not a command in the same graph batch.
	ErrUnknownDependency = errors.New("unknown dependency")
	// ErrDependencyCycle is returned when the depends_on relationships in a graph batch form a cycle.
	ErrDependencyCycle = errors.New("dependency cycle")
	// ErrInvalidID is returned when a command id cannot be used as part of a node ID.
	ErrInvalidID = errors.New("invalid command id")
	// ErrNoRoot is returned when a plan has no root node.
	ErrNoRoot = errors.New("plan has no root node")
)

// Finalize turns the tree under root, built with AddChild, into a plan. It assigns the node IDs,
// label paths and edges, and validates the ids and dependencies of every batch.
// The tree must not be used afterwards.
func Finalize(name string, maskEnv []string, root *Node) (*Plan, error) {
	if root == nil {
		return nil, ErrNoRoot
	}

	p := &Plan{
		FormatVersion: FormatVersion,
		Name:          name,
		MaskEnv:       sortedUnique(maskEnv),
		Root:          RootID,
	}

	// Before anything else, so that no other diagnostic quotes a secret-bearing id.
	if err := checkIDSecrets(p.MaskEnv, treeNodes(root)); err != nil {
		return nil, err
	}

	root.ID = RootID
	root.Parent = ""
	root.LabelPath = []string{root.EffectiveLabel()}

	if err := p.add(root); err != nil {
		return nil, err
	}

	p.lookup()

	// Again with the IDs assigned: a secret can span the ids of a batch and its command.
	if err := p.CheckIDs(p.MaskEnv); err != nil {
		return nil, err
	}

	return p, nil
}

// treeNodes returns root and every node under it in the tree built with AddChild.
func treeNodes(root *Node) []*Node {
	out := []*Node{root}
	for i := 0; i < len(out); i++ {
		out = append(out, out[i].kids...)
	}

	return out
}

// CheckIDs returns ErrSecretInPlan when a command's id contains the value of a variable named by
// mask, for example the effective set of masked variables when the plan runs, which --mask-env adds to.
func (p *Plan) CheckIDs(mask []string) error {
	nodes := make([]*Node, len(p.Nodes))
	for i := range p.Nodes {
		nodes[i] = &p.Nodes[i]
	}

	return checkIDSecrets(mask, nodes)
}

// checkIDSecrets returns ErrSecretInPlan when the id of one of nodes contains the value of a
// variable named by mask. IDs are not masked where they appear, such as the nodeId of --events.
func checkIDSecrets(mask []string, nodes []*Node) error {
	envs := make([]map[string]string, len(nodes))
	for i, n := range nodes {
		envs[i] = n.Env
	}

	values := maskedValuesIn(mask, envs)
	if len(values) == 0 {
		return nil
	}

	all := allValues(values)

	for _, n := range nodes {
		for _, name := range slices.Sorted(maps.Keys(values)) {
			for _, v := range values[name] {
				if strings.Contains(n.LocalID, v) || strings.Contains(n.ID, v) {
					return fmt.Errorf("%w: the id of command %q contains the value of masked variable %s; use another id",
						ErrSecretInPlan, hideSecrets(n.EffectiveLabel(), all), name)
				}
			}
		}
	}

	return nil
}

// add appends n and, depth first, its children to the plan. n's ID and label path are set.
func (p *Plan) add(n *Node) error {
	kids := n.kids
	n.kids = nil
	n.Children = nil

	if n.Spec == nil {
		n.Spec = newSpec(n.Type)
		if n.Spec == nil {
			n.Spec = &RawSpec{}
		}
	}

	if err := checkSiblingIDs(n, kids); err != nil {
		return err
	}

	for i, k := range kids {
		seg := k.LocalID
		if seg == "" {
			seg = strconv.Itoa(i)
		}

		k.ID = childID(n.ID, seg)
		k.Parent = n.ID
		k.LabelPath = append(slices.Clone(n.LabelPath), k.EffectiveLabel())
		k.Needs = nil
		n.Children = append(n.Children, k.ID)
	}

	if err := setNeeds(n, kids); err != nil {
		return err
	}

	p.Nodes = append(p.Nodes, *n)

	for _, k := range kids {
		if err := p.add(k); err != nil {
			return err
		}
	}

	return nil
}

// checkSiblingIDs checks that the ids of the children of n can be used as node ID segments and
// are unique. A graph's ids are checked with its dependencies, see CheckGraph.
func checkSiblingIDs(n *Node, kids []*Node) error {
	seen := map[string]*Node{}

	for _, k := range kids {
		id := k.LocalID
		if id == "" {
			continue
		}

		if strings.Contains(id, "/") || isAllDigits(id) || id == RootID {
			return fmt.Errorf("%w %q on command %q: an id must not contain '/', be all digits or be %q",
				ErrInvalidID, id, k.EffectiveLabel(), RootID)
		}

		if other, ok := seen[id]; ok {
			return fmt.Errorf("%w: %q is used by both %q and %q in %s %q",
				ErrDuplicateID, id, other.EffectiveLabel(), k.EffectiveLabel(), batchNoun(n.Type), n.EffectiveLabel())
		}

		seen[id] = k
	}

	return nil
}

func batchNoun(typ string) string {
	switch typ {
	case TypeGraph:
		return "graph"
	case TypeParallel:
		return "parallel batch"
	case TypeForEachDirectory:
		return "foreachdirectory"
	default:
		return "batch"
	}
}

// setNeeds sets the edges of the children of n.
func setNeeds(n *Node, kids []*Node) error {
	switch n.Type {
	case TypeGraph:
		ids := make([]string, len(kids))
		deps := make([][]string, len(kids))
		labels := make([]string, len(kids))

		for i, k := range kids {
			ids[i], deps[i], labels[i] = k.LocalID, k.DependsOn, k.EffectiveLabel()
		}

		idx, err := CheckGraph(n.EffectiveLabel(), ids, deps, labels)
		if err != nil {
			return err
		}

		for i, ds := range idx {
			for _, d := range ds {
				kids[i].Needs = append(kids[i].Needs, kids[d].ID)
			}
		}
	case TypeParallel:
	default:
		// serial batches and the per-item batches of a foreachdirectory run their children in order.
		for i := 1; i < len(kids); i++ {
			kids[i].Needs = []string{kids[i-1].ID}
		}
	}

	return nil
}

// CheckGraph checks the ids and dependencies of the children of a graph batch: ids must be unique,
// every dependency must name a sibling, and there must be no cycles. ids, dependsOn and labels
// describe the children in order; an empty id means the child has none. It returns, for each
// child, the indices of the children it depends on.
func CheckGraph(graphLabel string, ids []string, dependsOn [][]string, labels []string) ([][]int, error) {
	index := make(map[string]int, len(ids))

	for i, id := range ids {
		if id == "" {
			continue
		}

		if j, ok := index[id]; ok {
			return nil, fmt.Errorf("%w: %q is used by both %q and %q in graph %q",
				ErrDuplicateID, id, labels[j], labels[i], graphLabel)
		}

		index[id] = i
	}

	deps := make([][]int, len(ids))

	for i := range ids {
		for _, d := range dependsOn[i] {
			j, ok := index[d]
			if !ok {
				return nil, fmt.Errorf("%w: %q depends on %q, which is not the id of a command in graph %q",
					ErrUnknownDependency, labels[i], d, graphLabel)
			}

			if !slices.Contains(deps[i], j) {
				deps[i] = append(deps[i], j)
			}
		}
	}

	if cycle := FindCycle(deps); cycle != nil {
		names := make([]string, len(cycle))
		for k, n := range cycle {
			names[k] = ids[n]
		}

		return nil, fmt.Errorf("%w in graph %q: %s (each command depends on the next)",
			ErrDependencyCycle, graphLabel, strings.Join(names, " → "))
	}

	return deps, nil
}

// FindCycle returns the nodes of a cycle in the graph, with the first node repeated at the end,
// or nil if there is none. deps[i] lists the nodes that node i depends on.
func FindCycle(deps [][]int) []int {
	const (
		white = iota
		grey
		black
	)

	colour := make([]int, len(deps))
	path := make([]int, 0, len(deps))

	var visit func(n int) []int

	visit = func(n int) []int {
		colour[n] = grey
		path = append(path, n)

		for _, d := range deps[n] {
			switch colour[d] {
			case grey:
				start := slices.Index(path, d)

				return append(slices.Clone(path[start:]), d)
			case white:
				if c := visit(d); c != nil {
					return c
				}
			}
		}

		path = path[:len(path)-1]
		colour[n] = black

		return nil
	}

	for n := range deps {
		if colour[n] == white {
			if c := visit(n); c != nil {
				return c
			}
		}
	}

	return nil
}

// Combine returns one plan for several: a single plan as it is, or several under a serial batch
// with the given label, run in order.
func Combine(label string, plans ...*Plan) (*Plan, error) {
	switch len(plans) {
	case 0:
		return nil, ErrNoRoot
	case 1:
		return plans[0], nil
	}

	root := &Node{Type: TypeSerial, Label: label, Cwd: ".", RunsOn: "always", Spec: &BatchSpec{}}

	var mask []string

	for _, p := range plans {
		t := p.Tree()
		if t == nil {
			return nil, ErrNoRoot
		}

		t.LocalID = ""
		root.AddChild(t)

		mask = append(mask, p.MaskEnv...)
	}

	return Finalize(label, mask, root)
}

func sortedUnique(s []string) []string {
	if len(s) == 0 {
		return nil
	}

	out := slices.Clone(s)
	slices.Sort(out)

	return slices.Compact(out)
}
