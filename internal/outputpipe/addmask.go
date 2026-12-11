// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package outputpipe

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

const (
	// AddMaskPrefix starts a line that registers a value to mask, as in GitHub Actions:
	//
	//	echo "::add-mask::$VALUE"
	//
	// The line is removed from the output.
	AddMaskPrefix = "::add-mask::"

	// maxDirectiveLength bounds how much of an ::add-mask:: line is held while waiting for its end.
	maxDirectiveLength = 64 * 1024
)

// ErrMaskValueTooLong is reported when an ::add-mask:: line is too long to register. The line is
// removed from the output, but the value is not masked.
var ErrMaskValueTooLong = fmt.Errorf(
	"%w: ::add-mask:: line longer than %d bytes", errors.ErrUnsupported, maxDirectiveLength,
)

type scanState int

const (
	// stateLineStart: at the start of a line, the bytes seen so far (in line) may be a directive.
	stateLineStart scanState = iota
	// statePassthrough: inside a line that is not a directive; bytes go straight through.
	statePassthrough
	// stateDiscard: inside a directive line that was too long; bytes are dropped up to the newline.
	stateDiscard
)

// AddMaskScanner is an io.WriteCloser that looks for lines starting with AddMaskPrefix.
// A registered value applies to the output that follows on every stream sharing the registry.
// Separate pipes don't keep their relative order, so output another stream of the same command
// wrote just after the directive may be processed before it.
// The rest of such a line is registered in the registry and the whole line is removed.
// Other output is passed on straight away; only the start of a line that may still turn out
// to be a directive is held back. It is safe for concurrent use.
type AddMaskScanner struct {
	mu    sync.Mutex
	reg   *MaskRegistry
	dst   io.Writer
	state scanState
	line  []byte
	err   error
}

// NewAddMaskScanner returns an AddMaskScanner writing to dst.
func NewAddMaskScanner(reg *MaskRegistry, dst io.Writer) *AddMaskScanner {
	return &AddMaskScanner{reg: reg, dst: dst}
}

// Write implements io.Writer. It always reports the full length written.
func (s *AddMaskScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := len(p)

	for len(p) > 0 {
		switch s.state {
		case statePassthrough:
			i := bytes.IndexByte(p, '\n')
			if i < 0 {
				_, _ = s.dst.Write(p)

				return n, nil
			}

			_, _ = s.dst.Write(p[:i+1])
			p = p[i+1:]
			s.state = stateLineStart

		case stateDiscard:
			i := bytes.IndexByte(p, '\n')
			if i < 0 {
				return n, nil
			}

			p = p[i+1:]
			s.state = stateLineStart

		case stateLineStart:
			p = s.scanLineStart(p)
		}
	}

	return n, nil
}

// scanLineStart consumes bytes at the start of a line and returns what is left of p.
func (s *AddMaskScanner) scanLineStart(p []byte) []byte {
	i := bytes.IndexByte(p, '\n')

	chunk := p
	if i >= 0 {
		chunk = p[:i]
	}

	s.line = append(s.line, chunk...)

	if i >= 0 && !bytes.HasPrefix(s.line, []byte(AddMaskPrefix)) {
		// A complete line that is not a directive, including an empty line or one that is only
		// the start of the prefix.
		_, _ = s.dst.Write(append(s.line, '\n'))
		s.line = s.line[:0]

		return p[i+1:]
	}

	if i < 0 && !mayBeDirective(s.line) {
		// Not a directive: release what was held and pass the rest of the line through.
		_, _ = s.dst.Write(s.line)
		s.line = s.line[:0]
		s.state = statePassthrough

		return nil
	}

	if len(s.line) > maxDirectiveLength {
		// Too long to register, whether or not the line ended in this write. Drop it rather
		// than let part of the value through, and record the failure: the value is not masked.
		s.line = s.line[:0]
		s.err = ErrMaskValueTooLong

		if i < 0 {
			s.state = stateDiscard

			return nil
		}

		return p[i+1:]
	}

	if i < 0 {
		return nil // may still be a directive; wait for the rest of the line
	}

	// A complete directive line.
	s.register()

	return p[i+1:]
}

// Err returns ErrMaskValueTooLong if a directive was too long to register.
func (s *AddMaskScanner) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.err
}

// register registers the value of the directive held in line and clears it.
func (s *AddMaskScanner) register() {
	line := strings.TrimRight(string(s.line), "\r")
	s.line = s.line[:0]

	if value, ok := strings.CutPrefix(line, AddMaskPrefix); ok {
		s.reg.Add(strings.TrimSpace(value))
	}
}

// mayBeDirective reports whether line is a prefix of AddMaskPrefix or starts with it.
func mayBeDirective(line []byte) bool {
	if len(line) <= len(AddMaskPrefix) {
		return bytes.HasPrefix([]byte(AddMaskPrefix), line)
	}

	return bytes.HasPrefix(line, []byte(AddMaskPrefix))
}

// Close handles a directive or partial line left at the end of the output, then closes
// the writer underneath if it is an io.Closer.
func (s *AddMaskScanner) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state == stateLineStart && len(s.line) > 0 {
		if bytes.HasPrefix(s.line, []byte(AddMaskPrefix)) {
			s.register()
		} else {
			_, _ = s.dst.Write(s.line)
			s.line = s.line[:0]
		}
	}

	if c, ok := s.dst.(io.Closer); ok {
		return c.Close() //nolint:wrapcheck
	}

	return nil
}
