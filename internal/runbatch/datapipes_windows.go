// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build windows

package runbatch

// newDataPipes returns nil: passing outputs, environment variables and PATH entries between
// commands needs /dev/fd, so it is not supported on Windows.
func newDataPipes() (*dataPipes, error) {
	return nil, nil //nolint:nilnil // a nil *dataPipes does nothing
}
