// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"errors"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResults_Mask(t *testing.T) {
	t.Parallel()

	reg := outputpipe.NewMaskRegistry()
	reg.Add("s3cret")

	cause := errors.New("cannot list /tmp/s3cret")
	res := Results{{
		Label: "deploy s3cret", Cwd: "/tmp/s3cret", newCwd: "/tmp/s3cret/copy", Error: cause,
		Children: Results{{Label: "child s3cret", Cwd: "/x/s3cret/y"}, nil},
	}}
	res.Mask(reg.Mask)

	assert.Equal(t, "deploy ***", res[0].Label)
	assert.Equal(t, "/tmp/***", res[0].Cwd)
	assert.Equal(t, "child ***", res[0].Children[0].Label)
	assert.Equal(t, "/x/***/y", res[0].Children[0].Cwd)
	assert.Equal(t, "/tmp/***/copy", res[0].newCwd)
	assert.Equal(t, "cannot list /tmp/***", res[0].Error.Error())
	require.ErrorIs(t, res[0].Error, cause)
}
