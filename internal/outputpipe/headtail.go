// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"fmt"
	"sync"
	"unicode/utf8"
)

// HeadTailBuffer is an io.Writer that keeps the first head bytes and the last tail bytes
// written and discards the middle. Writes never fail, so the writer on the other end of a
// pipe is never blocked. It is safe for concurrent use.
type HeadTailBuffer struct {
	mu    sync.Mutex
	head  int
	tail  int
	hbuf  []byte
	tbuf  []byte
	total int64
}

// NewHeadTailBuffer returns a buffer keeping at most head bytes from the start and tail bytes from the end.
func NewHeadTailBuffer(head, tail int) *HeadTailBuffer {
	return &HeadTailBuffer{head: max(head, 0), tail: max(tail, 0)}
}

// Write implements io.Writer.
func (b *HeadTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	n := len(p)
	b.total += int64(n)

	if room := b.head - len(b.hbuf); room > 0 {
		k := min(room, len(p))
		b.hbuf = append(b.hbuf, p[:k]...)
		p = p[k:]
	}

	if len(p) == 0 || b.tail == 0 {
		return n, nil
	}

	if len(p) >= b.tail {
		b.tbuf = append(b.tbuf[:0], p[len(p)-b.tail:]...)

		return n, nil
	}

	b.tbuf = append(b.tbuf, p...)

	// Compact once the buffer holds twice what is kept, so appends stay amortised O(1).
	if len(b.tbuf)-b.tail > b.tail { // len > 2*tail, written so it can't overflow
		b.tbuf = append(b.tbuf[:0], b.tbuf[len(b.tbuf)-b.tail:]...)
	}

	return n, nil
}

// Total returns the number of bytes written.
func (b *HeadTailBuffer) Total() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.total
}

// Truncated reports whether any bytes were discarded.
func (b *HeadTailBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.truncated()
}

func (b *HeadTailBuffer) truncated() bool {
	return b.total > int64(len(b.hbuf)+min(len(b.tbuf), b.tail))
}

// Bytes returns a copy of the bytes kept. When bytes were discarded, the head and tail are
// joined by a marker saying how many bytes are missing, and both are cut on UTF-8 boundaries.
func (b *HeadTailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()

	tail := b.tbuf
	if len(tail) > b.tail {
		tail = tail[len(tail)-b.tail:]
	}

	if !b.truncated() {
		out := make([]byte, 0, len(b.hbuf)+len(tail))
		out = append(out, b.hbuf...)

		return append(out, tail...)
	}

	head := trimIncompleteRuneEnd(b.hbuf)
	tail = trimIncompleteRuneStart(tail)
	dropped := b.total - int64(len(head)+len(tail))

	marker := fmt.Sprintf("\n... [%d bytes truncated] ...\n", dropped)
	if len(head) == 0 {
		marker = fmt.Sprintf("[%d bytes truncated] ...\n", dropped)
	}

	out := make([]byte, 0, len(head)+len(marker)+len(tail))
	out = append(out, head...)
	out = append(out, marker...)

	return append(out, tail...)
}

// trimIncompleteRuneEnd removes a UTF-8 sequence cut short at the end of b.
func trimIncompleteRuneEnd(b []byte) []byte {
	for i := 1; i <= utf8.UTFMax && i <= len(b); i++ {
		c := b[len(b)-i]
		if utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}

			return b
		}
	}

	return b
}

// trimIncompleteRuneStart removes continuation bytes at the start of b left from a cut sequence.
func trimIncompleteRuneStart(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && i < len(b); i++ {
		if utf8.RuneStart(b[i]) {
			return b[i:]
		}
	}

	// A cut sequence leaves at most UTFMax-1 continuation bytes. If that is all there is,
	// drop it; more than that is not valid UTF-8 and is kept as it is.
	if len(b) < utf8.UTFMax {
		return b[len(b):]
	}

	return b
}
