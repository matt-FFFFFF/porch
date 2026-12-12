// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"slices"
	"strings"
	"sync"
)

// MaskReplacement replaces every masked value in the output.
const MaskReplacement = "***"

// MaskRegistry holds the secret values to mask. It is shared by every command in a run,
// so a value registered by one command is masked in the output of all of them from then on.
// It is safe for concurrent use. A nil *MaskRegistry masks nothing.
type MaskRegistry struct {
	mu     sync.RWMutex
	values map[string]struct{}
	set    *valueSet
}

// valueSet is an immutable snapshot of the registered values, indexed by first byte.
type valueSet struct {
	byFirst map[byte][]string // longest first
	maxLen  int
}

// NewMaskRegistry returns an empty registry.
func NewMaskRegistry() *MaskRegistry {
	return &MaskRegistry{values: make(map[string]struct{})}
}

// Add registers a value to mask. Empty and whitespace-only values are ignored.
// A value with several lines also registers each of its lines, because output is often
// processed or printed one line at a time.
func (r *MaskRegistry) Add(value string) {
	if r == nil {
		return
	}

	candidates := []string{value}

	if strings.ContainsAny(value, "\r\n") {
		for line := range strings.Lines(value) {
			candidates = append(candidates, strings.TrimRight(line, "\r\n"))
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	changed := false

	for _, v := range candidates {
		if strings.TrimSpace(v) == "" {
			continue
		}

		if _, ok := r.values[v]; ok {
			continue
		}

		r.values[v] = struct{}{}
		changed = true
	}

	if changed {
		r.set = newValueSet(r.values)
	}
}

func newValueSet(values map[string]struct{}) *valueSet {
	s := &valueSet{byFirst: make(map[byte][]string)}

	for v := range values {
		s.byFirst[v[0]] = append(s.byFirst[v[0]], v)
		s.maxLen = max(s.maxLen, len(v))
	}

	for _, vs := range s.byFirst {
		slices.SortFunc(vs, func(a, b string) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}

			return strings.Compare(a, b)
		})
	}

	return s
}

// snapshot returns the current values, or nil when nothing is registered.
func (r *MaskRegistry) snapshot() *valueSet {
	if r == nil {
		return nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.set
}

// Mask returns s with every registered value replaced by MaskReplacement.
func (r *MaskRegistry) Mask(s string) string {
	set := r.snapshot()
	if set == nil {
		return s
	}

	var sb strings.Builder

	set.mask(&sb, s, true)

	return sb.String()
}

// mask scans s from the left and writes it to sb with values replaced. At each position the
// longest value that matches is replaced. When final is false, the scan stops at the first
// position where more input could still change the outcome (s ends with the start of a value
// that is longer than what is left), and mask returns how many bytes it consumed; the rest
// must be passed again with more input. Because the scan is the same whether or not the input
// is split, streaming output masks exactly as masking it all at once.
func (s *valueSet) mask(sb *strings.Builder, in string, final bool) int {
	start := 0 // start of the bytes not yet written

	for i := 0; i < len(in); {
		vs := s.byFirst[in[i]]
		if len(vs) == 0 {
			i++

			continue
		}

		rest := in[i:]

		if !final && len(rest) < s.maxLen && couldGrow(rest, vs) {
			sb.WriteString(in[start:i])

			return i
		}

		matched := 0

		for _, v := range vs {
			if strings.HasPrefix(rest, v) {
				matched = len(v)

				break
			}
		}

		if matched == 0 {
			i++

			continue
		}

		sb.WriteString(in[start:i])
		sb.WriteString(MaskReplacement)

		i += matched
		start = i
	}

	sb.WriteString(in[start:])

	return len(in)
}

// couldGrow reports whether rest is a proper prefix of one of vs, so a longer match may
// still appear once more output arrives.
func couldGrow(rest string, vs []string) bool {
	for _, v := range vs {
		if len(v) > len(rest) && strings.HasPrefix(v, rest) {
			return true
		}
	}

	return false
}
