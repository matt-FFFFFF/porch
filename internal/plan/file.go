// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/expression"
)

const checksumPrefix = "sha256:"

var (
	// ErrPlanVersion is returned when a plan file has a format version this porch cannot read.
	ErrPlanVersion = errors.New("unsupported plan format version")
	// ErrPlanChecksum is returned when a plan file does not match its checksum.
	ErrPlanChecksum = errors.New("plan checksum mismatch, the file was changed after it was written")
	// ErrPlanInvalid is returned when a plan file cannot be decoded or is not a valid plan.
	ErrPlanInvalid = errors.New("invalid plan file")
	// ErrSecretInPlan is returned when the value of a masked variable appears in the plan.
	ErrSecretInPlan = errors.New("plan contains the value of a masked variable")
	// ErrEnvRefUnset is returned when a masked variable the plan refers to is not set.
	ErrEnvRefUnset = errors.New("masked variable referenced by the plan is not set")
)

// Redacted returns a copy of the plan with the values of masked variables withheld: each such
// env key is removed from Env and listed in EnvRefs.
func (p *Plan) Redacted() *Plan {
	c := p.Clone()

	for i := range c.Nodes {
		n := &c.Nodes[i]

		for k, v := range n.Env {
			// A value made only of placeholders that hold no literal secret is set when the command
			// runs, for example from another command's output, so it stays in the plan.
			if isMasked(c.MaskEnv, k) && !isRuntimeReference(v) {
				delete(n.Env, k)
				n.EnvRefs = append(n.EnvRefs, k)
			}
		}

		if len(n.Env) == 0 {
			n.Env = nil
		}

		n.EnvRefs = sortedUnique(n.EnvRefs)
	}

	return c
}

// minSecretLen is the length below which the value of a masked variable is not looked for in a
// plan: a value that short appears in almost any plan by chance, and is not a useful secret.
const minSecretLen = 4

// maskedValues returns the values of the masked variables when the plan is made: from porch's
// environment and from the env of the nodes. Values shorter than minSecretLen are left out.
func (p *Plan) maskedValues() map[string][]string {
	envs := make([]map[string]string, len(p.Nodes))
	for i := range p.Nodes {
		envs[i] = p.Nodes[i].Env
	}

	return maskedValuesIn(p.MaskEnv, envs)
}

// maskedValuesIn returns the values of the masked variables named by mask, from porch's
// environment and from envs, as maskedValues does.
func maskedValuesIn(mask []string, envs []map[string]string) map[string][]string {
	out := map[string][]string{}

	add := func(name string, parts []string) {
		for _, s := range parts {
			if !slices.Contains(out[name], s) {
				out[name] = append(out[name], s)
			}
		}
	}

	for _, name := range mask {
		// porch's own environment is not interpolated, so its value is looked for whole.
		if v := os.Getenv(name); len(v) >= minSecretLen {
			add(name, []string{v})
		}

		for _, env := range envs {
			for k, v := range env {
				if envNameEqual(k, name) {
					add(name, secretParts(v))
				}
			}
		}
	}

	return out
}

// MaskedValues returns the values to mask that the node's env gives the variables named in names:
// a value without placeholders whole, otherwise its literal parts (see secretParts), since the
// rest is only known when the command runs, which registers it then.
func (n *Node) MaskedValues(names []string) []string {
	var out []string

	for k, v := range n.Env {
		if !slices.ContainsFunc(names, func(name string) bool { return envNameEqual(k, name) }) {
			continue
		}

		if !expression.HasPlaceholder(v) {
			out = append(out, v)

			continue
		}

		out = append(out, secretParts(v)...)
	}

	return out
}

// secretParts returns the parts of a masked value to look for elsewhere: each literal segment
// and each string literal in its placeholders (see expression.Literals), trimmed, of at least
// minSecretLen characters. A value that cannot be split is looked for whole.
func secretParts(v string) []string {
	parts := []string{v}
	if expression.HasPlaceholder(v) {
		if lits, _, err := expression.Literals(v); err == nil {
			parts = lits
		}
	}

	var out []string

	for _, p := range parts {
		if p = strings.TrimSpace(p); len(p) >= minSecretLen && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}

	return out
}

// isRuntimeReference reports whether a masked value is only set when the command runs: it has
// placeholders, and no literal part that could be a secret.
func isRuntimeReference(v string) bool {
	if !expression.HasPlaceholder(v) {
		return false
	}

	// A placeholder that reads nothing from the run, such as ${{ 12345678 }}, is a literal.
	if _, dynamic, err := expression.Literals(v); err != nil || !dynamic {
		return false
	}

	return len(secretParts(v)) == 0
}

// literalEnvValue returns an env value that interpolates to v. Env values are interpolated when
// the command runs, but a value from porch's environment is literal, so one that looks like a
// placeholder is quoted as an expression string.
func literalEnvValue(v string) string {
	if !expression.HasPlaceholder(v) {
		return v
	}

	return "${{ " + strconv.Quote(v) + " }}"
}

// envNameEqual reports whether two environment variable names are the same variable:
// case-insensitively on Windows, as porch masks them at run time.
func envNameEqual(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}

	return a == b
}

// isMasked reports whether the environment variable name is one of mask.
func isMasked(mask []string, name string) bool {
	return slices.ContainsFunc(mask, func(m string) bool { return envNameEqual(m, name) })
}

// allValues returns the values of values, longest first, so that a value that contains another is
// replaced whole.
func allValues(values map[string][]string) []string {
	var out []string
	for _, vs := range values {
		out = append(out, vs...)
	}

	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })

	return slices.Compact(out)
}

// hideSecrets replaces each of secrets in s with secretMask. secrets should be longest first.
func hideSecrets(s string, secrets []string) string {
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, secretMask)
	}

	return s
}

// secretValues returns every value of a masked variable, longest first, for hiding them in text.
func (p *Plan) secretValues() []string {
	return allValues(p.maskedValues())
}

// checkSecrets returns ErrSecretInPlan if a string value in a node of the (redacted) plan contains
// one of values. Field names and env names are not values, so they are not checked.
func (p *Plan) checkSecrets(values map[string][]string) error {
	names := slices.Sorted(maps.Keys(values))

	for _, n := range p.Nodes {
		b, err := json.Marshal(n)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrPlanInvalid, err)
		}

		var doc any
		if err := json.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("%w: %w", ErrPlanInvalid, err)
		}

		for _, name := range names {
			for _, v := range values[name] {
				if containsString(doc, v) {
					// The ID can hold a secret too, for example one set from an HCL variable.
					return fmt.Errorf("%w: node %s contains the value of masked variable %s; reference $%s instead",
						ErrSecretInPlan, hideSecrets(n.ID, allValues(values)), name, name)
				}
			}
		}
	}

	return nil
}

func containsString(doc any, v string) bool {
	switch d := doc.(type) {
	case string:
		return strings.Contains(d, v)
	case []any:
		for _, e := range d {
			if containsString(e, v) {
				return true
			}
		}
	case map[string]any:
		for _, e := range d {
			if containsString(e, v) {
				return true
			}
		}
	}

	return false
}

// canonical returns the compact JSON of the plan with an empty checksum, which the checksum is computed over.
// encoding/json writes map keys sorted and struct fields in a fixed order, so it is the same every time.
func (p *Plan) canonical() ([]byte, error) {
	c := *p
	c.Checksum = ""

	b, err := json.Marshal(&c)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPlanInvalid, err)
	}

	return b, nil
}

func checksumOf(b []byte) string {
	sum := sha256.Sum256(b)

	return checksumPrefix + hex.EncodeToString(sum[:])
}

// Write writes the plan file: the plan with the values of masked variables withheld (see Redacted),
// its format version and its checksum. It refuses to write a plan in which the value of a masked
// variable appears anywhere else, for example interpolated into a command line.
func (p *Plan) Write(w io.Writer) error {
	r, err := p.Document()
	if err != nil {
		return err
	}

	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPlanInvalid, err)
	}

	b = append(b, '\n')

	if _, err := w.Write(b); err != nil {
		return fmt.Errorf("writing plan: %w", err)
	}

	return nil
}

// Document returns the plan as it is written to a file: redacted, with its format version and checksum.
func (p *Plan) Document() (*Plan, error) {
	r := p.Redacted()
	r.FormatVersion = FormatVersion

	if err := r.checkSecrets(p.maskedValues()); err != nil {
		return nil, err
	}

	b, err := r.canonical()
	if err != nil {
		return nil, err
	}

	r.Checksum = checksumOf(b)

	return r, nil
}

// Read reads a plan file written by Write. It checks the format version and the checksum.
func Read(r io.Reader) (*Plan, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading plan: %w", err)
	}

	var head struct {
		FormatVersion int `json:"format_version"`
	}

	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPlanInvalid, err)
	}

	if head.FormatVersion != FormatVersion {
		return nil, fmt.Errorf("%w %d: this porch reads version %d; make the plan again with this porch",
			ErrPlanVersion, head.FormatVersion, FormatVersion)
	}

	p := new(Plan)

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(p); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPlanInvalid, err)
	}

	b, err := p.canonical()
	if err != nil {
		return nil, err
	}

	if p.Checksum != checksumOf(b) {
		return nil, ErrPlanChecksum
	}

	if err := p.validate(); err != nil {
		return nil, err
	}

	return p, nil
}

// validate checks that the nodes of a plan read from a file refer to each other correctly.
func (p *Plan) validate() error {
	p.index = nil
	idx := p.lookup()

	if len(idx) != len(p.Nodes) {
		return fmt.Errorf("%w: duplicate node IDs", ErrPlanInvalid)
	}

	ri, ok := idx[p.Root]
	if !ok {
		return fmt.Errorf("%w: %w", ErrPlanInvalid, ErrNoRoot)
	}

	if p.Nodes[ri].Parent != "" {
		return fmt.Errorf("%w: the root node %s has a parent", ErrPlanInvalid, p.Root)
	}

	for _, n := range p.Nodes {
		for _, c := range n.Children {
			ci, ok := idx[c]
			if !ok || p.Nodes[ci].Parent != n.ID {
				return fmt.Errorf("%w: node %s lists child %s, which is not its child", ErrPlanInvalid, n.ID, c)
			}
		}

		for _, d := range n.Needs {
			if _, ok := idx[d]; !ok {
				return fmt.Errorf("%w: node %s needs unknown node %s", ErrPlanInvalid, n.ID, d)
			}
		}
	}

	return p.checkTree(idx)
}

// checkTree checks that the children links form a tree from the root that holds every node once,
// so that building the plan cannot loop.
func (p *Plan) checkTree(idx map[string]int) error {
	seen := make(map[string]bool, len(p.Nodes))
	stack := []string{p.Root}

	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if seen[id] {
			return fmt.Errorf("%w: node %s is reached twice from the root", ErrPlanInvalid, id)
		}

		seen[id] = true
		stack = append(stack, p.Nodes[idx[id]].Children...)
	}

	if len(seen) != len(p.Nodes) {
		return fmt.Errorf("%w: %d nodes are not under the root", ErrPlanInvalid, len(p.Nodes)-len(seen))
	}

	return nil
}

// ResolveEnvRefs sets the value of each masked variable a node refers to (see EnvRefs) from
// lookup, which is usually os.LookupEnv. It fails if a variable is not set.
func (p *Plan) ResolveEnvRefs(lookup func(string) (string, bool)) error {
	for i := range p.Nodes {
		n := &p.Nodes[i]

		for _, name := range n.EnvRefs {
			v, ok := lookup(name)
			if !ok {
				return fmt.Errorf("%w: node %s (%s) needs $%s; set it before running porch apply",
					ErrEnvRefUnset, n.ID, strings.Join(n.LabelPath, " > "), name)
			}

			if n.Env == nil {
				n.Env = map[string]string{}
			}

			n.Env[name] = literalEnvValue(v)
		}

		n.EnvRefs = nil
	}

	return nil
}
