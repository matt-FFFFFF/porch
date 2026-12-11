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
	mu       sync.RWMutex
	values   map[string]struct{}
	sorted   []string // longest first
	replacer *strings.Replacer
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
		r.rebuild()
	}
}

// rebuild recreates the replacer. Must be called with the write lock held.
func (r *MaskRegistry) rebuild() {
	values := make([]string, 0, len(r.values))
	for v := range r.values {
		values = append(values, v)
	}

	// strings.Replacer compares in argument order, so the longest value wins when several
	// values match at the same position.
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}

		return strings.Compare(a, b)
	})

	pairs := make([]string, 0, len(values)*2) //nolint:mnd
	for _, v := range values {
		pairs = append(pairs, v, MaskReplacement)
	}

	r.sorted = values

	r.replacer = strings.NewReplacer(pairs...)
}

// Mask returns s with every registered value replaced by MaskReplacement.
func (r *MaskRegistry) Mask(s string) string {
	replacer, _ := r.snapshot()
	if replacer == nil {
		return s
	}

	return replacer.Replace(s)
}

// snapshot returns the current replacer (nil when nothing is registered) and the values, longest first.
// The returned slice must not be modified.
func (r *MaskRegistry) snapshot() (*strings.Replacer, []string) {
	if r == nil {
		return nil, nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.replacer, r.sorted
}

// safeCut returns how much of raw can be masked and written now: everything before the
// start of a value that may still grow with more output (see partialSuffix), moved further
// back while an occurrence of a value spans the cut, so masking the two parts separately
// gives the same result as masking them together.
func safeCut(raw string, values []string) int {
	cut := len(raw) - partialSuffix(raw, values)

	for moved := true; moved; {
		moved = false

		for _, v := range values {
			if start, ok := spanningMatch(raw, v, cut); ok {
				cut = start
				moved = true
			}
		}
	}

	return cut
}

// spanningMatch returns the start of an occurrence of v in raw that begins before cut and ends after it.
func spanningMatch(raw, v string, cut int) (int, bool) {
	lo := max(cut-len(v)+1, 0)
	hi := min(cut+len(v)-1, len(raw))

	for off := lo; off < hi; {
		j := strings.Index(raw[off:hi], v)
		if j < 0 {
			return 0, false
		}

		start := off + j
		if start < cut && start+len(v) > cut {
			return start, true
		}

		off = start + 1
	}

	return 0, false
}

// partialSuffix returns the length of the longest suffix of s that is the start, but not
// the whole, of one of values: the bytes that may become a value once more output arrives.
func partialSuffix(s string, values []string) int {
	longest := 0

	for _, v := range values {
		for k := min(len(v)-1, len(s)); k > longest; k-- {
			if s[len(s)-k] == v[0] && strings.HasSuffix(s, v[:k]) {
				longest = k

				break
			}
		}
	}

	return longest
}
