// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskEnv_NameMatching(t *testing.T) {
	o := newRunOptions(RunOptions{MaskEnv: []string{"TOKEN"}})
	masked := o.maskEnv(map[string]string{"token": "lower-case-secret", "TOKEN": "upper-case-secret"})

	assert.Equal(t, "***", masked["TOKEN"])

	if runtime.GOOS == goosWindows {
		assert.Equal(t, "***", masked["token"], "names are case-insensitive on Windows")
	} else {
		assert.Equal(t, "lower-case-secret", masked["token"], "names are case-sensitive elsewhere")
	}
}
