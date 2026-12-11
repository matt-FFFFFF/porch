// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bytes"
	"sync"
)

// cappedBuffer is an io.Writer that keeps at most limit bytes and discards the rest,
// recording that it overflowed. Writes never fail, so the writer on the other end of
// a pipe is never blocked. It is safe for concurrent use.
type cappedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

// Write implements io.Writer.
func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	room := c.limit - c.buf.Len()
	if room < len(p) {
		c.overflow = true

		if room > 0 {
			c.buf.Write(p[:room])
		}

		return len(p), nil
	}

	c.buf.Write(p)

	return len(p), nil
}

// Result returns a copy of the bytes kept, and ErrBufferOverflow if any bytes were discarded.
func (c *cappedBuffer) Result() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := bytes.Clone(c.buf.Bytes())
	if c.overflow {
		return out, ErrBufferOverflow
	}

	return out, nil
}
