// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package teereader

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLastLineWriter(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{name: "nothing", writes: nil, want: ""},
		{name: "partial only", writes: []string{"abc"}, want: ""},
		{name: "one line", writes: []string{"abc\n"}, want: "abc"},
		{name: "several lines in one write", writes: []string{"a\nb\nc\n"}, want: "c"},
		{name: "trailing partial", writes: []string{"a\nb\nc"}, want: "b"},
		{name: "line split across writes", writes: []string{"he", "llo", " world\nnext"}, want: "hello world"},
		{name: "newline alone completes partial", writes: []string{"abc", "\n"}, want: "abc"},
		{name: "empty line", writes: []string{"abc\n\n"}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewLastLineWriter()
			for _, s := range tt.writes {
				n, err := w.Write([]byte(s))
				require.NoError(t, err)
				assert.Equal(t, len(s), n)
			}

			assert.Equal(t, tt.want, w.GetLastLine(0))
		})
	}
}

func TestLastLineWriter_BoundedAndTruncated(t *testing.T) {
	w := NewLastLineWriter()
	_, _ = w.Write([]byte(strings.Repeat("x", 10*maxKeptLine)))
	_, _ = w.Write([]byte("\n"))

	assert.Len(t, w.GetLastLine(0), maxKeptLine)
	assert.Equal(t, "xxxxxxx...", w.GetLastLine(10))
}
