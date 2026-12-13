// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// The data streams a command can write to: PORCH_OUTPUT, PORCH_ENV and PORCH_PATH, in that order.
const (
	dataOutput = iota
	dataEnv
	dataPath
	dataStreams
)

var dataEnvNames = [dataStreams]string{EnvPorchOutput, EnvPorchEnv, EnvPorchPath}

// boundedBuffer keeps up to limit bytes and discards the rest, noting that it did.
// Its writes never fail, so the pipe it reads from is always drained.
type boundedBuffer struct {
	mu       sync.Mutex
	buf      []byte
	limit    int
	overflow bool
}

// Write implements io.Writer.
func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	room := b.limit - len(b.buf)
	if len(p) > room {
		b.overflow = true
		b.buf = append(b.buf, p[:max(room, 0)]...)

		return len(p), nil
	}

	b.buf = append(b.buf, p...)

	return len(p), nil
}

func (b *boundedBuffer) bytes() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf, b.overflow
}

// dataPipes are the pipes a command writes its outputs, exported environment variables and
// PATH entries to. The child gets the write ends as file descriptors 3, 4 and 5, named by
// PORCH_OUTPUT, PORCH_ENV and PORCH_PATH as /dev/fd/N. A pipe can only be appended to, porch
// keeps what is written in memory, and nothing is written to disk.
// A nil *dataPipes (on Windows, which has no /dev/fd) does nothing.
type dataPipes struct {
	readers [dataStreams]*os.File
	writers [dataStreams]*os.File
	bufs    [dataStreams]*boundedBuffer
	done    chan struct{}
}

// envVars returns the environment variables that name the pipes in the child.
func (d *dataPipes) envVars() map[string]string {
	if d == nil {
		return nil
	}

	const firstFd = 3

	m := make(map[string]string, dataStreams)
	for i, name := range dataEnvNames {
		m[name] = fmt.Sprintf("/dev/fd/%d", firstFd+i)
	}

	return m
}

// childFiles returns the write ends, to be passed to the child after stdin, stdout and stderr.
func (d *dataPipes) childFiles() []*os.File {
	if d == nil {
		return nil
	}

	return d.writers[:]
}

// readerFiles returns the read ends.
func (d *dataPipes) readerFiles() []*os.File {
	if d == nil {
		return nil
	}

	return d.readers[:]
}

// start closes porch's copies of the write ends, now that the child has its own, and starts
// reading. Done is closed once every write end, in the child and anything it started, is closed.
func (d *dataPipes) start() {
	if d == nil {
		return
	}

	for _, w := range d.writers {
		_ = w.Close()
	}

	var wg sync.WaitGroup

	for i := range dataStreams {
		wg.Add(1)

		go func(i int) {
			defer wg.Done()

			_, _ = io.Copy(d.bufs[i], d.readers[i])
		}(i)
	}

	go func() {
		wg.Wait()
		close(d.done)
	}()
}

// dataDrainGrace is how long porch keeps reading the data pipes after the command's own output
// has ended. What the command wrote before it exited is already in the pipe, so this only stops
// a background process that inherited the pipes from holding the command up.
const dataDrainGrace = 250 * time.Millisecond

// finish stops reading after grace. Values written after that, by a background process the
// command left running, are ignored.
func (d *dataPipes) finish(grace time.Duration) {
	if d == nil {
		return
	}

	deadline := time.Now().Add(grace)
	for _, r := range d.readers {
		_ = r.SetReadDeadline(deadline)
	}
}

// doneCh returns a channel closed when all the data has been read.
func (d *dataPipes) doneCh() <-chan struct{} {
	if d == nil {
		ch := make(chan struct{})
		close(ch)

		return ch
	}

	return d.done
}

// closeAll closes every pipe end. Closing an already closed *os.File is harmless.
func (d *dataPipes) closeAll() {
	if d == nil {
		return
	}

	for i := range dataStreams {
		if d.readers[i] != nil {
			_ = d.readers[i].Close()
		}

		if d.writers[i] != nil {
			_ = d.writers[i].Close()
		}
	}
}

// exports parses what the command wrote. Call it once doneCh is closed, or the read ends have
// been closed.
func (d *dataPipes) exports(id string) (*Exports, map[string]string, error) {
	if d == nil {
		return nil, nil, nil
	}

	var data [dataStreams][]byte

	for i := range dataStreams {
		b, overflow := d.bufs[i].bytes()
		if overflow {
			return nil, nil, fmt.Errorf("%s: %w", dataEnvNames[i], ErrDataTooLarge)
		}

		data[i] = b
	}

	return parseExports(id, data[dataOutput], data[dataEnv], data[dataPath])
}
