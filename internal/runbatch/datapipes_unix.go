// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"fmt"
	"os"
)

// newDataPipes creates the pipes a command writes its outputs, environment and PATH entries to.
func newDataPipes() (*dataPipes, error) {
	d := &dataPipes{done: make(chan struct{})}

	for i := range dataStreams {
		r, w, err := os.Pipe()
		if err != nil {
			d.closeAll()

			return nil, fmt.Errorf("%w: %w", ErrFailedToCreatePipe, err)
		}

		d.readers[i], d.writers[i] = r, w
		d.bufs[i] = &boundedBuffer{limit: maxDataBytes}
	}

	return d, nil
}
