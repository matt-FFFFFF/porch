// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// euro is a character that takes three bytes in UTF-8.
const euro = "\xe2\x82\xac"

// chunks records the chunks a ChunkWriter passes on.
type chunks struct {
	mu  sync.Mutex
	got []string
}

func (c *chunks) add(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.got = append(c.got, s)
}

func (c *chunks) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]string(nil), c.got...)
}

// write writes s to w, failing the test on an error.
func write(t *testing.T, w *ChunkWriter, s string) {
	t.Helper()

	n, err := w.Write([]byte(s))
	require.NoError(t, err)
	assert.Equal(t, len(s), n)
}

func TestChunkWriter_LineFlush(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, DefaultChunkSize, time.Hour)

	write(t, w, "one\ntw")
	assert.Equal(t, []string{"one\n"}, c.all(), "a complete line goes straight away")

	write(t, w, "o\nthree\nfo")
	assert.Equal(t, []string{"one\n", "two\nthree\n"}, c.all(), "complete lines go together")

	require.NoError(t, w.Close())
	assert.Equal(t, []string{"one\n", "two\nthree\n", "fo"}, c.all())
}

func TestChunkWriter_SizeFlush(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, 8, time.Hour)

	write(t, w, "abcdefghijklmnopqrs")
	assert.Equal(t, []string{"abcdefgh", "ijklmnop"}, c.all(), "a long line goes in pieces")

	// A character is not split: the euro sign would cross the 8-byte mark.
	write(t, w, "tuvwx"+euro+"z")
	assert.Equal(t, []string{"abcdefgh", "ijklmnop", "qrstuvwx"}, c.all())

	write(t, w, "12345")
	assert.Equal(t, []string{"abcdefgh", "ijklmnop", "qrstuvwx", euro + "z1234"}, c.all())

	require.NoError(t, w.Close())
	assert.Equal(t, "abcdefghijklmnopqrstuvwx"+euro+"z12345", strings.Join(c.all(), ""))
}

func TestChunkWriter_SizeFlushCompleteLines(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, 8, time.Hour)

	// A line that crosses the limit and ends in this write still goes in pieces of at most 8 bytes,
	// split between characters.
	write(t, w, "abcd")
	write(t, w, "efg"+euro+"hij\nk")
	assert.Equal(t, []string{"abcdefg", euro + "hij\n"}, c.all())

	require.NoError(t, w.Close())
	assert.Equal(t, []string{"abcdefg", euro + "hij\n", "k"}, c.all())

	for _, chunk := range c.all() {
		assert.LessOrEqual(t, len(chunk), 8)
	}
}

func TestChunkWriter_DefaultSizeCompleteLine(t *testing.T) {
	t.Parallel()

	var c chunks

	w := NewChunkWriter(c.add)

	write(t, w, strings.Repeat("x", 8192))
	write(t, w, strings.Repeat("y", 12288)+"\n")
	require.NoError(t, w.Close())

	got := c.all()
	require.Len(t, got, 2)
	assert.Len(t, got[0], DefaultChunkSize)
	assert.Len(t, got[1], 8192+12288+1-DefaultChunkSize)
}

func TestChunkWriter_DefaultSize(t *testing.T) {
	t.Parallel()

	var c chunks

	w := NewChunkWriter(c.add)

	write(t, w, strings.Repeat("x", DefaultChunkSize+1))

	got := c.all()
	require.Len(t, got, 1)
	assert.Len(t, got[0], DefaultChunkSize)

	require.NoError(t, w.Close())
	assert.Len(t, c.all(), 2)
}

func TestChunkWriter_TimeFlush(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, DefaultChunkSize, 20*time.Millisecond)

	defer w.Close() //nolint:errcheck

	write(t, w, "Password: ")
	assert.Empty(t, c.all(), "a partial line is held for a while")

	require.Eventually(t, func() bool { return len(c.all()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"Password: "}, c.all())

	// More of the line arrives later and starts a new timer.
	write(t, w, "...")
	require.Eventually(t, func() bool { return len(c.all()) == 2 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"Password: ", "..."}, c.all())
}

func TestChunkWriter_TimeFlushKeepsCharacters(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, DefaultChunkSize, 10*time.Millisecond)

	write(t, w, "ab"+euro[:2])
	require.Eventually(t, func() bool { return len(c.all()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"ab"}, c.all(), "the start of a character waits for the rest of it")

	write(t, w, euro[2:]+"\n")
	require.NoError(t, w.Close())
	assert.Equal(t, []string{"ab", euro + "\n"}, c.all())
}

// TestChunkWriter_StaleTimer checks that a timer callback that fired but ran late, after a write
// stopped its timer and started a new one, leaves the new timer and its partial line alone.
func TestChunkWriter_StaleTimer(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, DefaultChunkSize, time.Hour)

	write(t, w, "a")

	w.mu.Lock()
	stale := w.timerGen
	w.mu.Unlock()

	write(t, w, "\n") // ends the line, which stops the timer
	write(t, w, "b")  // a new partial line, with a new timer

	// The first timer's callback, as if it had been waiting for the lock all along.
	w.onTimer(stale)

	assert.Equal(t, []string{"a\n"}, c.all(), "the new partial line is not passed on early")

	w.mu.Lock()
	assert.NotNil(t, w.timer, "the new timer is kept")
	w.mu.Unlock()

	require.NoError(t, w.Close())
	assert.Equal(t, []string{"a\n", "b"}, c.all())
}

func TestChunkWriter_CloseFlush(t *testing.T) {
	t.Parallel()

	var c chunks

	w := newChunkWriter(c.add, DefaultChunkSize, time.Hour)

	write(t, w, "\x1b[32mpartial")
	assert.Empty(t, c.all())

	require.NoError(t, w.Close())
	assert.Equal(t, []string{"\x1b[32mpartial"}, c.all(), "ANSI sequences are kept")

	write(t, w, "late\n")
	require.NoError(t, w.Close(), "Close can be called again")
	assert.Equal(t, []string{"\x1b[32mpartial"}, c.all(), "writes after Close are dropped")
}

func TestChunkWriter_CloseWithNothingBuffered(t *testing.T) {
	t.Parallel()

	var c chunks

	w := NewChunkWriter(c.add)
	require.NoError(t, w.Close())
	assert.Empty(t, c.all(), "no empty chunk")
}

// TestChunkWriter_StreamsSeparate checks that stdout and stderr, each with its own ChunkWriter behind
// its own pipeline, keep their own partial lines, and that output is masked before it is chunked.
func TestChunkWriter_StreamsSeparate(t *testing.T) {
	t.Parallel()

	reg := NewMaskRegistry()
	reg.Add("hunter2")

	var out, errs chunks

	outW := newChunkWriter(out.add, DefaultChunkSize, time.Hour)
	errW := newChunkWriter(errs.add, DefaultChunkSize, time.Hour)
	stdout := New(reg, outW)
	stderr := New(reg, errW)

	_, _ = stdout.Write([]byte("out hun"))
	_, _ = stderr.Write([]byte("err 1\nerr "))
	_, _ = stdout.Write([]byte("ter2 done\n"))
	_, _ = stderr.Write([]byte("2\n"))

	require.NoError(t, stdout.Close())
	require.NoError(t, stderr.Close())
	require.NoError(t, outW.Close())
	require.NoError(t, errW.Close())

	assert.Equal(t, []string{"out *** done\n"}, out.all())
	assert.Equal(t, []string{"err 1\n", "err 2\n"}, errs.all())
}
