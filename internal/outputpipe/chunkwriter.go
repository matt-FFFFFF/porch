// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"bytes"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultChunkSize is how many bytes a ChunkWriter buffers before it passes them on, even
	// in the middle of a line, so a command that never ends a line does not grow memory.
	DefaultChunkSize = 16 * 1024
	// DefaultChunkInterval is how long a ChunkWriter holds a partial line before it passes it
	// on, so a prompt or a progress bar without a newline still shows up promptly.
	DefaultChunkInterval = 100 * time.Millisecond
)

// ChunkWriter is an io.WriteCloser that groups output into chunks and passes each to a callback,
// for consumers that follow output live. A chunk is passed on when a line ends (the complete
// lines buffered so far go in one chunk), when DefaultChunkSize bytes are buffered, or when a
// partial line has been held for DefaultChunkInterval. Close passes on what is left. No chunk is
// larger than DefaultChunkSize.
// Chunks are the bytes as written, ANSI sequences included, and are never empty. A multi-byte
// UTF-8 character is not split across chunks, except by Close or a chunk of invalid text.
// The callback is called with a lock held, one chunk at a time, in the order written; it must
// not write to the ChunkWriter. It is safe for concurrent use.
type ChunkWriter struct {
	mu       sync.Mutex
	emit     func(chunk string)
	buf      []byte
	size     int
	interval time.Duration
	timer    *time.Timer
	timerGen uint64 // changes whenever the timer is started or stopped, see onTimer
	closed   bool
}

// NewChunkWriter returns a ChunkWriter that passes chunks to emit.
func NewChunkWriter(emit func(chunk string)) *ChunkWriter {
	return newChunkWriter(emit, DefaultChunkSize, DefaultChunkInterval)
}

func newChunkWriter(emit func(chunk string), size int, interval time.Duration) *ChunkWriter {
	return &ChunkWriter{emit: emit, size: size, interval: interval}
}

// Write implements io.Writer. It never fails; bytes written after Close are dropped.
func (w *ChunkWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed || len(p) == 0 {
		return len(p), nil
	}

	w.buf = append(w.buf, p...)

	// Complete lines go now, in one chunk when they fit in size bytes. Lines longer than that, and
	// a long partial line, go in pieces of at most size bytes, so no chunk is ever larger.
	lines := bytes.LastIndexByte(w.buf, '\n') + 1 // the bytes of complete lines

	for lines > 0 || len(w.buf) >= w.size {
		n := lines
		if n == 0 || n > w.size {
			n = runeBoundary(w.buf[:w.size])
			if n == 0 {
				n = w.size // only possible with a size smaller than a character
			}
		}

		w.flush(n)
		lines = max(lines-n, 0)
	}

	// What is left is a partial line, passed on after interval unless the line ends first.
	if len(w.buf) > 0 && w.timer == nil {
		w.timerGen++
		gen := w.timerGen
		w.timer = time.AfterFunc(w.interval, func() { w.onTimer(gen) })
	}

	return len(p), nil
}

// Close passes on what is still buffered and stops the timer. Later writes are dropped.
// It is safe to call more than once.
func (w *ChunkWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}

	w.closed = true
	w.stopTimer()
	w.flush(len(w.buf))

	return nil
}

// onTimer passes on the partial line held for interval, for the timer of generation gen.
// A timer can fire while a write holds the lock and stops it, and that write (or a later one) can
// start a new timer; the old callback then runs late and must leave the new timer and its partial
// line alone, so a callback whose generation is no longer current does nothing.
func (w *ChunkWriter) onTimer(gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if gen != w.timerGen || w.closed {
		return
	}

	w.timer = nil

	// The start of a character cut off here waits for the rest of it: the next write starts a
	// new timer, and Close passes on whatever is left.
	w.flush(runeBoundary(w.buf))
}

// flush passes on the first n buffered bytes, if n > 0, and keeps the rest. The caller holds the lock.
func (w *ChunkWriter) flush(n int) {
	if n <= 0 {
		return
	}

	chunk := string(w.buf[:n])
	w.buf = append(w.buf[:0], w.buf[n:]...)

	// Nothing partial is left to time out.
	if len(w.buf) == 0 {
		w.stopTimer()
	}

	w.emit(chunk)
}

// stopTimer stops the partial-line timer, if it runs. The caller holds the lock.
func (w *ChunkWriter) stopTimer() {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
		w.timerGen++ // a callback already waiting for the lock is now stale
	}
}

// runeBoundary returns how many bytes of b can be passed on without splitting a UTF-8 character
// at its end. It only holds back the start of a character that may still be completed, so text
// that is not UTF-8 is passed on in full.
func runeBoundary(b []byte) int {
	// A character is at most utf8.UTFMax bytes, so only its last few bytes can be incomplete.
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if !utf8.RuneStart(b[i]) {
			continue
		}

		if utf8.FullRune(b[i:]) {
			return len(b)
		}

		return i
	}

	return len(b)
}
