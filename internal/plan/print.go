// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/expression"
)

// KnownAfterApply is shown for a value that is only known when the plan runs.
const KnownAfterApply = "(known after apply)"

// Masked is shown instead of the value of a masked variable.
const Masked = "(masked)"

// secretMask replaces the value of a masked variable wherever else it appears in the text output.
const secretMask = "***"

// WriteText writes the plan as a tree, grouped by batch. Each node shows its ID, type and label,
// then what it needs, its working directory, its environment, its command and whether it will run.
func (p *Plan) WriteText(w io.Writer) error {
	tw := &textWriter{w: w, mask: p.MaskEnv, secrets: p.secretValues()}

	tw.printf("Plan: %s (%d nodes)\n\n", orDash(p.Name), len(p.Nodes))

	root, ok := p.Node(p.Root)
	if !ok {
		return ErrNoRoot
	}

	p.writeNode(tw, root, 0)

	return tw.err
}

type textWriter struct {
	w    io.Writer
	mask []string
	// secrets are the values of masked variables, hidden wherever they appear.
	secrets []string
	err     error
}

func (t *textWriter) printf(format string, args ...any) {
	if t.err != nil {
		return
	}

	_, t.err = io.WriteString(t.w, t.hide(fmt.Sprintf(format, args...)))
}

// hide replaces the value of every masked variable in s.
func (t *textWriter) hide(s string) string {
	return hideSecrets(s, t.secrets)
}

func (p *Plan) writeNode(tw *textWriter, n Node, depth int) {
	indent := strings.Repeat("  ", depth)
	detail := indent + "    "

	tw.printf("%s%s  %s  %s\n", indent, n.ID, n.Type, n.EffectiveLabel())

	if len(n.Needs) > 0 {
		tw.printf("%sneeds: %s\n", detail, strings.Join(n.Needs, ", "))
	}

	if n.Template {
		tw.printf("%sruns once per item %s\n", detail, KnownAfterApply)
	}

	cwd := n.Cwd
	if n.CwdKnownAfterApply {
		cwd = KnownAfterApply
	}

	tw.printf("%scwd: %s\n", detail, cwd)

	if env := envText(n, tw.mask); env != "" {
		tw.printf("%senv: %s\n", detail, env)
	}

	for _, cmd := range commandText(n) {
		// A multi-line command is printed as a block, indented under its label.
		// Secrets are hidden before indenting, which would change a multi-line value.
		tw.printf("%s%s\n", detail, strings.ReplaceAll(tw.hide(cmd), "\n", "\n"+detail+"  "))
	}

	if n.If != "" {
		tw.printf("%sif: %s → %s\n", detail, n.If, ifText(n))
	}

	for _, c := range p.Children(n.ID) {
		p.writeNode(tw, c, depth+1)
	}
}

func envText(n Node, mask []string) string {
	keys := slices.Sorted(maps.Keys(n.Env))
	for _, r := range n.EnvRefs {
		if !slices.Contains(keys, r) {
			keys = append(keys, r)
		}
	}

	slices.Sort(keys)

	parts := make([]string, 0, len(keys))

	for _, k := range keys {
		v, ok := n.Env[k]

		switch {
		case !ok || isMasked(mask, k):
			v = Masked
		case expression.HasPlaceholder(v):
			v = KnownAfterApply
		}

		parts = append(parts, k+"="+v)
	}

	return strings.Join(parts, ", ")
}

// commandText returns the lines that show what a node runs: its command line, script or loop.
func commandText(n Node) []string {
	line := func(label, s string) string {
		s = strings.TrimSpace(s)
		if s == "" {
			return ""
		}

		// Only env values are interpolated, so command lines and scripts are shown as they are.
		if strings.Contains(s, "\n") {
			return label + ":\n" + s
		}

		return label + ": " + s
	}

	switch s := n.Spec.(type) {
	case *ShellSpec:
		return nonEmpty(line("command", s.CommandLine))
	case *ServiceSpec:
		out := nonEmpty(line("command", s.CommandLine))
		if s.Ready != nil {
			out = append(out, nonEmpty(line("ready", s.Ready.CommandLine))...)
		}

		return out
	case *PwshSpec:
		if s.ScriptFile != "" {
			return nonEmpty(line("script_file", s.ScriptFile))
		}

		return nonEmpty(line("script", s.Script))
	case *ForEachSpec:
		return []string{fmt.Sprintf("foreach: mode=%s depth=%d cwd_strategy=%s", s.Mode, s.Depth, orDash(s.CwdStrategy))}
	}

	return nil
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}

	return []string{s}
}

func ifText(n Node) string {
	switch {
	case n.IfStatic == nil:
		return KnownAfterApply
	case *n.IfStatic:
		return "will run"
	default:
		return "will skip"
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}
