// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"bytes"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskRegistry_Add(t *testing.T) {
	r := NewMaskRegistry()
	r.Add("")
	r.Add("   ")
	assert.Equal(t, "a   b", r.Mask("a   b"), "empty and whitespace-only values are ignored")

	r.Add("hunter2")
	r.Add("hunter2")
	assert.Equal(t, "pw=*** ok", r.Mask("pw=hunter2 ok"))

	r.Add("line one\r\nline two\n")
	assert.Equal(t, "*** / ***", r.Mask("line one / line two"))

	var nilReg *MaskRegistry
	nilReg.Add("x")
	assert.Equal(t, "x", nilReg.Mask("x"))
}

func TestMaskRegistry_LongestWins(t *testing.T) {
	r := NewMaskRegistry()
	r.Add("abc")
	r.Add("abcdef")
	assert.Equal(t, "*** and ***", r.Mask("abcdef and abc"))
}

func TestMasker_SplitAtEveryOffset(t *testing.T) {
	const secret = "s3cr3t-value"

	input := "before " + secret + " middle " + secret + " after\n"

	for i := 0; i <= len(input); i++ {
		for j := i; j <= len(input); j++ {
			reg := NewMaskRegistry()
			reg.Add(secret)

			var out bytes.Buffer

			m := NewMasker(reg, &out)
			_, _ = m.Write([]byte(input[:i]))
			_, _ = m.Write([]byte(input[i:j]))
			_, _ = m.Write([]byte(input[j:]))
			require.NoError(t, m.Close())

			require.Equal(t, "before *** middle *** after\n", out.String(), "split at %d,%d", i, j)
		}
	}
}

func TestMasker_ByteAtATime(t *testing.T) {
	reg := NewMaskRegistry()
	reg.Add("password")

	var out bytes.Buffer

	m := NewMasker(reg, &out)
	for _, c := range []byte("my password is password!") {
		_, _ = m.Write([]byte{c})
	}

	require.NoError(t, m.Close())
	assert.Equal(t, "my *** is ***!", out.String())
}

func TestMasker_ValueAddedWhileHeldBack(t *testing.T) {
	reg := NewMaskRegistry()
	reg.Add("tok-placeholder") // makes the masker hold back "tok"

	var out bytes.Buffer

	m := NewMasker(reg, &out)
	_, _ = m.Write([]byte("tok"))

	reg.Add("token")

	_, _ = m.Write([]byte("en\n"))
	require.NoError(t, m.Close())

	assert.Equal(t, "***\n", out.String())
}

func TestMasker_HoldsBackOnlyPossibleStartOfValue(t *testing.T) {
	reg := NewMaskRegistry()
	reg.Add("a-long-secret-value")

	var out bytes.Buffer

	m := NewMasker(reg, &out)
	_, _ = m.Write([]byte("line one\n"))

	assert.Equal(t, "line one\n", out.String(), "output that can't be part of a value is not delayed")

	_, _ = m.Write([]byte("x a-long"))

	assert.Equal(t, "line one\nx ", out.String())

	_, _ = m.Write([]byte("ish\n"))

	assert.Equal(t, "line one\nx a-longish\n", out.String())
	require.NoError(t, m.Close())
}

func TestMasker_SplitWritesMatchSingleWrite(t *testing.T) {
	valueSets := [][]string{
		{"abc", "abcdef"},  // a value that is the start of a longer one
		{"xab", "abcdef"},  // overlapping values
		{"aaa"},            // self-overlapping value
		{"secret", "cret"}, // a value inside another
	}
	inputs := []string{
		"abc then abcdef then abcde\n",
		"xabcdef xab abcdef\n",
		"aaaaaaa a aa aaa\n",
		"my secret is cret, secretsecret\n",
	}

	for _, values := range valueSets {
		for _, input := range inputs {
			reg := NewMaskRegistry()
			for _, v := range values {
				reg.Add(v)
			}

			want := reg.Mask(input)

			for i := 0; i <= len(input); i++ {
				for j := i; j <= len(input); j++ {
					var out bytes.Buffer

					m := NewMasker(reg, &out)
					_, _ = m.Write([]byte(input[:i]))
					_, _ = m.Write([]byte(input[i:j]))
					_, _ = m.Write([]byte(input[j:]))
					require.NoError(t, m.Close())

					require.Equal(t, want, out.String(), "values %q, split at %d,%d", values, i, j)
				}
			}
		}
	}
}

func TestMasker_LongerValueNotExposedByShorterPrefix(t *testing.T) {
	reg := NewMaskRegistry()
	reg.Add("abc")
	reg.Add("abcdef")

	var out bytes.Buffer

	m := NewMasker(reg, &out)
	_, _ = m.Write([]byte("abc"))
	_, _ = m.Write([]byte("def\n"))
	require.NoError(t, m.Close())

	assert.Equal(t, "***\n", out.String())
}

func TestMasker_SelfOverlappingValueHoldsBackLittle(t *testing.T) {
	reg := NewMaskRegistry()
	reg.Add("aaa")

	var out bytes.Buffer

	m := NewMasker(reg, &out)
	chunk := bytes.Repeat([]byte("a"), 2048)

	for range 8 {
		_, _ = m.Write(chunk)
		assert.LessOrEqual(t, len(m.pending), 2, "only bytes that may still become a value are held")
	}

	require.NoError(t, m.Close())
	assert.Equal(t, strings.Repeat("***", 16384/3)+strings.Repeat("a", 16384%3), out.String())
}

func TestMasker_NoValuesPassesThrough(t *testing.T) {
	var out bytes.Buffer

	m := NewMasker(NewMaskRegistry(), &out)
	_, _ = m.Write([]byte("abc"))

	assert.Equal(t, "abc", out.String(), "nothing is held back when there is nothing to mask")
	require.NoError(t, m.Close())
}

func TestAddMaskScanner(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{
			name:   "directive removed and value masked",
			writes: []string{"start\n::add-mask::topsecret\nvalue is topsecret\n"},
			want:   "start\nvalue is ***\n",
		},
		{
			name:   "directive split across writes",
			writes: []string{"::ad", "d-mask::tops", "ecret\r", "\ntopsecret\n"},
			want:   "***\n",
		},
		{
			name:   "directive without trailing newline at end",
			writes: []string{"x\n::add-mask::topsecret"},
			want:   "x\n",
		},
		{
			name:   "prefix in the middle of a line is not a directive",
			writes: []string{"say ::add-mask::topsecret\n"},
			want:   "say ::add-mask::topsecret\n",
		},
		{
			name:   "line that starts like a directive but isn't",
			writes: []string{"::ad", "vice\n"},
			want:   "::advice\n",
		},
		{
			name:   "partial line at end is flushed",
			writes: []string{"::"},
			want:   "::",
		},
		{
			name:   "blank lines kept",
			writes: []string{"a\n\nb\n", "\n"},
			want:   "a\n\nb\n\n",
		},
		{
			name:   "complete line that is only the start of the prefix",
			writes: []string{"::ad\n::\nx\n"},
			want:   "::ad\n::\nx\n",
		},
		{
			name:   "empty value ignored",
			writes: []string{"::add-mask::\nok\n"},
			want:   "ok\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := NewMaskRegistry()

			var out bytes.Buffer

			p := New(reg, &out)
			for _, s := range tt.writes {
				n, err := p.Write([]byte(s))
				require.NoError(t, err)
				assert.Equal(t, len(s), n)
			}

			require.NoError(t, p.Close())
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestAddMaskScanner_PassesOrdinaryOutputImmediately(t *testing.T) {
	var out bytes.Buffer

	s := NewAddMaskScanner(NewMaskRegistry(), &out)
	_, _ = s.Write([]byte("progress 10%"))

	assert.Equal(t, "progress 10%", out.String())

	_, _ = s.Write([]byte("\r progress 20%"))

	assert.Equal(t, "progress 10%\r progress 20%", out.String())
}

func TestAddMaskScanner_OverlongDirectiveDropped(t *testing.T) {
	long := AddMaskPrefix + strings.Repeat("a", maxDirectiveLength) + "bbb\nnext\n"

	// The outcome must not depend on where the writes are split.
	for _, split := range []int{len(long) - 8, maxDirectiveLength + 1, 5, len(long)} {
		var out bytes.Buffer

		p := New(NewMaskRegistry(), &out)
		_, _ = p.Write([]byte(long[:split]))
		_, _ = p.Write([]byte(long[split:]))
		require.NoError(t, p.Close())

		assert.Equal(t, "next\n", out.String(), "split at %d", split)
		require.ErrorIs(t, p.Err(), ErrMaskValueTooLong, "split at %d", split)
	}
}

func TestAddMaskScanner_SharedRegistryAcrossStreams(t *testing.T) {
	reg := NewMaskRegistry()

	var a, b bytes.Buffer

	pa := New(reg, &a)
	pb := New(reg, &b)

	_, _ = pa.Write([]byte("::add-mask::shared-secret\n"))
	_, _ = pb.Write([]byte("leak? shared-secret\n"))

	require.NoError(t, pa.Close())
	require.NoError(t, pb.Close())

	assert.Empty(t, a.String())
	assert.Equal(t, "leak? ***\n", b.String())
}

func TestHeadTailBuffer(t *testing.T) {
	t.Run("under limit", func(t *testing.T) {
		b := NewHeadTailBuffer(4, 4)
		_, _ = b.Write([]byte("abc"))
		_, _ = b.Write([]byte("defgh"))
		assert.False(t, b.Truncated())
		assert.Equal(t, "abcdefgh", string(b.Bytes()))
	})

	t.Run("over limit", func(t *testing.T) {
		b := NewHeadTailBuffer(3, 3)
		for _, c := range "0123456789" {
			_, _ = b.Write([]byte(string(c)))
		}

		assert.True(t, b.Truncated())
		assert.Equal(t, int64(10), b.Total())
		assert.Equal(t, "012\n... [4 bytes truncated] ...\n789", string(b.Bytes()))
	})

	t.Run("tail only", func(t *testing.T) {
		b := NewHeadTailBuffer(0, 3)
		_, _ = b.Write([]byte("0123456789"))
		assert.Equal(t, "[7 bytes truncated] ...\n789", string(b.Bytes()))
	})

	t.Run("tail only, not truncated", func(t *testing.T) {
		b := NewHeadTailBuffer(0, 30)
		_, _ = b.Write([]byte("0123456789"))
		assert.Equal(t, "0123456789", string(b.Bytes()))
	})

	t.Run("utf8 boundaries", func(t *testing.T) {
		b := NewHeadTailBuffer(4, 4)
		_, _ = b.Write([]byte("aé€xyz€é")) // é=2 bytes, €=3 bytes
		assert.Equal(t, "aé\n... [9 bytes truncated] ...\né", string(b.Bytes()))
	})

	t.Run("tail holding only part of a rune", func(t *testing.T) {
		b := NewHeadTailBuffer(0, 1)
		_, _ = b.Write([]byte("é"))
		assert.Equal(t, "[2 bytes truncated] ...\n", string(b.Bytes()))
	})

	t.Run("huge tail does not overflow", func(t *testing.T) {
		b := NewHeadTailBuffer(0, math.MaxInt)
		_, _ = b.Write([]byte("abc"))
		_, _ = b.Write([]byte("def"))
		assert.Equal(t, "abcdef", string(b.Bytes()))
	})

	t.Run("concurrent writes", func(t *testing.T) {
		b := NewHeadTailBuffer(10, 10)

		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 1000 {
					_, _ = b.Write([]byte("xyz"))
				}
			})
		}

		wg.Wait()
		assert.Equal(t, int64(24000), b.Total())
	})
}

func TestSyncWriter_RecordsFirstError(t *testing.T) {
	w := NewSyncWriter(failingWriter{})
	n, err := w.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	require.Error(t, w.Err())
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, assert.AnError }
