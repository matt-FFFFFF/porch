// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/stretchr/testify/assert"
)

func TestResults_MaskLabels(t *testing.T) {
	t.Parallel()

	reg := outputpipe.NewMaskRegistry()
	reg.Add("s3cret")

	res := Results{{
		Label: "deploy s3cret", Cwd: "/tmp/s3cret",
		Children: Results{{Label: "child s3cret", Cwd: "/x/s3cret/y"}, nil},
	}}
	res.MaskLabels(reg.Mask)

	assert.Equal(t, "deploy ***", res[0].Label)
	assert.Equal(t, "/tmp/***", res[0].Cwd)
	assert.Equal(t, "child ***", res[0].Children[0].Label)
	assert.Equal(t, "/x/***/y", res[0].Children[0].Cwd)
}

func TestMaskedFullLabel(t *testing.T) {
	t.Parallel()

	reg := outputpipe.NewMaskRegistry()
	reg.Add("s3cret")

	ctx := WithRunOptions(context.Background(), RunOptions{Masks: reg})
	cmd := noopFn("use s3cret")
	cmd.LabelPath = []string{"root", "use s3cret"}

	assert.Equal(t, "root > use ***", maskedFullLabel(ctx, cmd))
}
