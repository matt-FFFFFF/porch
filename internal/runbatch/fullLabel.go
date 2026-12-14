// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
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

// maskedFullLabel returns FullLabel(r) with the run's masked values replaced, for log messages.
func maskedFullLabel(ctx context.Context, r Runnable) string {
	return runOptionsFrom(ctx).Masks.Mask(FullLabel(r))
}
