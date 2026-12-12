// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"io"
	"sync"
)

// New returns the pipeline for one output stream: ::add-mask:: lines are registered and removed,
// registered values are masked, and the result is written to every sink. Nil sinks are skipped.
// Sinks should not fail; wrap a sink that can in a SyncWriter. Close the pipeline once the
// stream has ended to flush the bytes held back for masking, then check Err.
func New(reg *MaskRegistry, sinks ...io.Writer) *AddMaskScanner {
	ws := make([]io.Writer, 0, len(sinks))

	for _, s := range sinks {
		if s != nil {
			ws = append(ws, s)
		}
	}

	return NewAddMaskScanner(reg, NewMasker(reg, io.MultiWriter(ws...)))
}

// SyncWriter serialises writes to w, so that stdout and stderr can share one file,
// and records the first error instead of returning it, so the other sinks keep working.
type SyncWriter struct {
	mu  sync.Mutex
	w   io.Writer
	err error
}

// NewSyncWriter returns a SyncWriter for w.
func NewSyncWriter(w io.Writer) *SyncWriter {
	return &SyncWriter{w: w}
}

// Write implements io.Writer. It always reports success; see Err.
func (s *SyncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err == nil {
		if _, err := s.w.Write(p); err != nil {
			s.err = err
		}
	}

	return len(p), nil
}

// Err returns the first error from the writer underneath, if any.
func (s *SyncWriter) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.err
}
