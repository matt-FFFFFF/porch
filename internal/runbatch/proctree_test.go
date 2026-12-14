// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProcTreeRegistry_AddAfterReleaseAll(t *testing.T) {
	r := &procTreeRegistry{}
	r.add(&procTree{})
	assert.Len(t, r.trees, 1)

	r.releaseAll()
	assert.Empty(t, r.trees)

	// A command that ends after the run's cleanup is released straight away, not kept.
	r.add(&procTree{})
	assert.Empty(t, r.trees)
}
