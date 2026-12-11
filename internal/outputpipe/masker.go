// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"io"
	"strings"
	"sync"
)

// Masker is an io.WriteCloser that replaces every value in its registry with MaskReplacement
// before writing to the writer underneath. A value can be split across writes, so output that
// ends with the start of a value is held back, unmasked, until the next write or Close; so is
// a complete value that is also the start of a longer one. The result is the same however the
// output is split into writes, and other output is passed on straight away, so live progress
// is not delayed.
// The registry is read on every write, so values added while output is streaming apply to
// the bytes still held back. It is safe for concurrent use.
type Masker struct {
	mu      sync.Mutex
	reg     *MaskRegistry
	dst     io.Writer
	pending []byte
}

// NewMasker returns a Masker writing masked output to dst.
func NewMasker(reg *MaskRegistry, dst io.Writer) *Masker {
	return &Masker{reg: reg, dst: dst}
}

// Write implements io.Writer. It always reports the full length written, so a command
// writing to the other end of a pipe is never blocked by a failing sink.
func (m *Masker) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	set := m.reg.snapshot()

	if set == nil && len(m.pending) == 0 {
		_, _ = m.dst.Write(p)

		return len(p), nil
	}

	m.pending = append(m.pending, p...)
	raw := string(m.pending)

	if set == nil {
		_, _ = io.WriteString(m.dst, raw)
		m.pending = m.pending[:0]

		return len(p), nil
	}

	// Only bytes that may still become part of a value are kept, so at most the length of
	// the longest value minus one is held back.
	var sb strings.Builder

	consumed := set.mask(&sb, raw, false)
	if sb.Len() > 0 {
		_, _ = io.WriteString(m.dst, sb.String())
	}

	m.pending = append(m.pending[:0], raw[consumed:]...)

	return len(p), nil
}

// Close masks and writes the bytes still held back, then closes the writer underneath
// if it is an io.Closer.
func (m *Masker) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.pending) > 0 {
		_, _ = io.WriteString(m.dst, m.reg.Mask(string(m.pending)))
		m.pending = nil
	}

	if c, ok := m.dst.(io.Closer); ok {
		return c.Close() //nolint:wrapcheck
	}

	return nil
}
