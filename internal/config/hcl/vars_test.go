// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Azure/golden"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseVarFlags(t *testing.T) {
	t.Parallel()

	varFile := filepath.Join(t.TempDir(), "vars.tfvars")
	require.NoError(t, os.WriteFile(varFile, []byte(`a = "1"`), 0o600))

	got, err := ParseVarFlags([]string{"a=1", "b=x=y", "c="}, []string{varFile, ""})
	require.NoError(t, err)

	assert.Equal(t, []golden.CliFlagAssignedVariables{
		golden.NewCliFlagAssignedVariableFile(varFile),
		golden.NewCliFlagAssignedVariable("a", "1"),
		golden.NewCliFlagAssignedVariable("b", "x=y"),
		golden.NewCliFlagAssignedVariable("c", ""),
	}, got)

	for _, bad := range []string{"novalue", "=1", " =1"} {
		_, err := ParseVarFlags([]string{bad}, nil)
		require.ErrorIs(t, err, ErrInvalidVarFlag, bad)
	}
}

func TestParseVarFlags_MissingVarFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, bad := range []string{filepath.Join(dir, "missing.tfvars"), "does-not-exist.tfvars", dir} {
		_, err := ParseVarFlags(nil, []string{bad})
		require.ErrorIs(t, err, ErrVarFileNotFound, bad)
	}
}
