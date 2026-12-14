// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"strings"
)

// FullLabel returns the full label of a Runnable: the labels from the root of the run down to it,
// joined by " > ".
func FullLabel(r Runnable) string {
	if r == nil {
		return "Unknown"
	}

	return strings.Join(labelPathOf(r), " > ")
}
