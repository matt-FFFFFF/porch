// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package run

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
)

// givenFiles keeps the files made from descriptors given with --events reachable, so that their
// finalizers never close a descriptor that belongs to whoever started porch.
var (
	givenFilesMu sync.Mutex
	givenFiles   []*os.File
)

// ErrEventsTarget is returned when the --events file or file descriptor cannot be used.
var ErrEventsTarget = errors.New("cannot write progress events")

// eventsToStdout reports whether the --events target is stdout: "-", or file descriptor 1
// written in any form openEvents accepts, such as "01".
func eventsToStdout(target string) bool {
	if fd, err := strconv.ParseUint(target, 10, 0); err == nil {
		return fd == 1
	}

	return target == "-"
}

// openEvents opens the target of the --events flag. A value made only of digits is an open file
// descriptor, which is not closed afterwards; anything else is a file path, which is created or
// truncated. The returned function closes what openEvents opened. The caller handles stdout.
func openEvents(target string) (io.Writer, func(), error) {
	if fd, err := strconv.ParseUint(target, 10, 0); err == nil {
		f := os.NewFile(uintptr(fd), "fd "+target)
		if f == nil {
			return nil, nil, fmt.Errorf("%w: invalid file descriptor %s", ErrEventsTarget, target)
		}

		if _, err := f.Stat(); err != nil {
			return nil, nil, fmt.Errorf("%w: file descriptor %s: %w", ErrEventsTarget, target, err)
		}

		// Don't close the descriptor: it belongs to whoever started porch, and may be stdout.
		givenFilesMu.Lock()

		givenFiles = append(givenFiles, f)

		givenFilesMu.Unlock()

		return f, func() {}, nil
	}

	f, err := os.Create(target)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrEventsTarget, err)
	}

	return f, func() { f.Close() }, nil //nolint:errcheck
}
