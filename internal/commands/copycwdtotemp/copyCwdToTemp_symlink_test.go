// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package copycwdtotemp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCopyCwdToTemp_Symlinks checks that symlinks, including links to directories,
// are recreated as links in the copy rather than failing or being flattened.
func TestCopyCwdToTemp_Symlinks(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	require.NoError(t, os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(src, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("b"), 0o600))
	require.NoError(t, os.Symlink("sub", filepath.Join(src, "linkdir")))
	require.NoError(t, os.Symlink("a.txt", filepath.Join(src, "linkfile")))

	originalTempDirPath := TempDirPath
	TempDirPath = func() string { return dst }

	t.Cleanup(func() { TempDirPath = originalTempDirPath })

	cmd := New(runbatch.NewBaseCommand("copy", src, runbatch.RunOnAlways, nil, nil))
	ret := cmd.Func(context.Background(), src)
	require.NoError(t, ret.Err)
	require.NotEmpty(t, ret.NewCwd)

	for link, target := range map[string]string{"linkdir": "sub", "linkfile": "a.txt"} {
		p := filepath.Join(ret.NewCwd, link)

		fi, err := os.Lstat(p)
		require.NoError(t, err, link)
		assert.NotZero(t, fi.Mode()&os.ModeSymlink, "%s should be a symlink", link)

		got, err := os.Readlink(p)
		require.NoError(t, err, link)
		assert.Equal(t, target, got, link)
	}

	b, err := os.ReadFile(filepath.Join(ret.NewCwd, "linkdir", "b.txt"))
	require.NoError(t, err)
	assert.Equal(t, "b", string(b))
}
