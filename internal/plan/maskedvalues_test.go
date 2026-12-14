// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNode_MaskedValues(t *testing.T) {
	t.Parallel()

	n := Node{Env: map[string]string{
		"TOKEN":  "${{ 's3cr3t-value' }}",
		"PLAIN":  "abc",
		"OTHER":  "not masked",
		"FROMRT": "${{ commands.x.outputs.y }}",
	}}

	got := n.MaskedValues([]string{"TOKEN", "PLAIN", "FROMRT"})
	assert.ElementsMatch(t, []string{"s3cr3t-value", "abc"}, got)
}
