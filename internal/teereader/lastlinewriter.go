// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package teereader

import (
	"bytes"
	"sync"
)

// maxKeptLine bounds how much of a line LastLineWriter keeps. The progress display only shows
// the start of the last line, and a stream without newlines must not grow memory without limit.
const maxKeptLine = 4096

// LastLineWriter is an io.Writer that keeps only the last complete line written to it,
// for progress display. It is safe for concurrent use.
type LastLineWriter struct {
	mu       sync.RWMutex
	lastLine []byte
	partial  []byte
}

// NewLastLineWriter returns an empty LastLineWriter.
func NewLastLineWriter() *LastLineWriter {
	return &LastLineWriter{}
}

// Write implements io.Writer. It never fails.
func (w *LastLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	last := bytes.LastIndexByte(p, '\n')
	if last < 0 {
		w.partial = appendCapped(w.partial, p)

		return len(p), nil
	}

	// The last complete line ends at last. It starts after the newline before it, or, when
	// there is none in p, continues the partial line held from earlier writes.
	if prev := bytes.LastIndexByte(p[:last], '\n'); prev >= 0 {
		w.lastLine = appendCapped(w.lastLine[:0], p[prev+1:last])
	} else {
		w.lastLine = appendCapped(append(w.lastLine[:0], w.partial...), p[:last])
	}

	w.partial = appendCapped(w.partial[:0], p[last+1:])

	return len(p), nil
}

func appendCapped(dst, src []byte) []byte {
	if room := maxKeptLine - len(dst); room < len(src) {
		src = src[:max(room, 0)]
	}

	return append(dst, src...)
}

// GetLastLine returns the last complete line written, or "" if there is none yet.
// If maxLength > 0 and the line is longer, it is cut and "..." appended.
func (w *LastLineWriter) GetLastLine(maxLength int) string {
	w.mu.RLock()
	defer w.mu.RUnlock()

	result := string(w.lastLine)
	if maxLength > 3 && len(result) > maxLength { //nolint:mnd
		result = result[:maxLength-3] + "..."
	}

	return result
}
