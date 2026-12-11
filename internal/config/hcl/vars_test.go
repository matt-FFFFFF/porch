// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"path/filepath"
	"testing"

	"github.com/Azure/golden"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseVarFlags(t *testing.T) {
	t.Parallel()

	got, err := ParseVarFlags([]string{"a=1", "b=x=y", "c="}, []string{"vars.tfvars", ""})
	require.NoError(t, err)

	absVarFile, err := filepath.Abs("vars.tfvars")
	require.NoError(t, err)

	assert.Equal(t, []golden.CliFlagAssignedVariables{
		golden.NewCliFlagAssignedVariableFile(absVarFile),
		golden.NewCliFlagAssignedVariable("a", "1"),
		golden.NewCliFlagAssignedVariable("b", "x=y"),
		golden.NewCliFlagAssignedVariable("c", ""),
	}, got)

	for _, bad := range []string{"novalue", "=1", " =1"} {
		_, err := ParseVarFlags([]string{bad}, nil)
		require.ErrorIs(t, err, ErrInvalidVarFlag, bad)
	}
}
