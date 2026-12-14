// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !linux && !darwin

package runbatch

// processExited reports whether pid has exited, even if it has not been reaped yet.
// Without a way to tell a zombie apart, it reports false.
func processExited(_ int) bool {
	return false
}
