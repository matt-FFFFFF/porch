// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Values of the event field of the JSON Lines events.
const (
	JSONEventStarted     = "started"
	JSONEventReady       = "ready"
	JSONEventFinished    = "finished"
	JSONEventSkipped     = "skipped"
	JSONEventRunFinished = "run_finished"
	// JSONEventOutput is a chunk of a command's output. It is only written with WithOutput.
	JSONEventOutput = "output"
)

// Status strings used when an event carries no status of its own.
// They are the same strings as the result statuses.
const (
	statusSuccess = "success"
	statusError   = "error"
	statusSkipped = "skipped"
)

// LabelSeparator joins the parts of a command path into the label of a JSON event.
const LabelSeparator = "/"

// JSONEvent is one line of the JSON Lines progress events.
// The field names are the same as in the JSON results.
type JSONEvent struct {
	Event string   `json:"event"`
	Label string   `json:"label,omitempty"`
	Path  []string `json:"path,omitempty"`
	// NodeID is the plan node ID of the command (see porch plan), when it has one.
	NodeID     string    `json:"nodeId,omitempty"`
	Type       string    `json:"type,omitempty"`
	Time       time.Time `json:"time"`
	Status     string    `json:"status,omitempty"`
	ExitCode   *int      `json:"exitCode,omitempty"`
	DurationMs *int64    `json:"durationMs,omitempty"`
	Error      string    `json:"error,omitempty"`
	// Stream is "stdout" or "stderr". Set for output events.
	Stream string `json:"stream,omitempty"`
	// Data is a chunk of output, masked, as the command wrote it (ANSI sequences included).
	// Set for output events.
	Data string `json:"data,omitempty"`
}

// JSONLReporter is a Reporter that writes events as JSON Lines, one object per line.
// Each line is written with a single call to the writer, so a process following a file
// never sees part of a line once the write returns.
// Writes are synchronous, so no event is lost; a slow writer slows the run down.
type JSONLReporter struct {
	mu     sync.Mutex
	enc    *json.Encoder
	output bool
	closed bool
	err    error
}

// JSONLOption configures a JSONLReporter.
type JSONLOption func(*JSONLReporter)

// WithOutput makes the reporter write output events too, one per chunk of a command's output.
// They are left out by default, since output can be large and the results hold it already.
func WithOutput() JSONLOption {
	return func(r *JSONLReporter) {
		r.output = true
	}
}

// NewJSONLReporter returns a reporter that writes JSON Lines events to w.
func NewJSONLReporter(w io.Writer, opts ...JSONLOption) *JSONLReporter {
	r := &JSONLReporter{
		enc: json.NewEncoder(w),
	}

	for _, opt := range opts {
		opt(r)
	}

	return r
}

// Report implements Reporter.Report. Output events are written only with WithOutput, and
// expanded events are not written.
func (r *JSONLReporter) Report(event Event) {
	je, ok := r.toJSON(event)
	if !ok {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	r.write(je)
}

// RunFinished writes the final run_finished event with the overall status of the run
// and how long it took.
func (r *JSONLReporter) RunFinished(status string, duration time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	ms := duration.Milliseconds()

	r.write(JSONEvent{
		Event:      JSONEventRunFinished,
		Time:       time.Now().UTC(),
		Status:     status,
		DurationMs: &ms,
	})
}

// Close implements Reporter.Close. Events reported afterwards are dropped.
// It does not close the underlying writer.
func (r *JSONLReporter) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closed = true
}

// Err returns the first error from writing an event, if any.
func (r *JSONLReporter) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.err
}

// write encodes one event. The caller holds the lock.
func (r *JSONLReporter) write(je JSONEvent) {
	if r.err != nil {
		return
	}

	if err := r.enc.Encode(je); err != nil {
		r.err = fmt.Errorf("failed to write progress event: %w", err)
	}
}

// toJSON converts a progress event to its JSON form. It returns false for events that are not written.
func (r *JSONLReporter) toJSON(event Event) (JSONEvent, bool) {
	je := JSONEvent{
		Label:  strings.Join(event.LabelPath, LabelSeparator),
		Path:   event.LabelPath,
		NodeID: event.NodeID,
		Type:   event.RunnableType,
		Time:   event.Time.UTC(),
	}

	switch event.Kind {
	case KindStarted:
		je.Event = JSONEventStarted

		return je, true
	case KindReady:
		je.Event = JSONEventReady

		return je, true
	case KindSkipped:
		je.Event = JSONEventSkipped
		je.Status = event.Status
		je.Error = event.Reason

		if je.Status == "" {
			je.Status = statusSkipped
		}

		return je, true
	case KindFinished:
		je.Event = JSONEventFinished
		je.Status = event.Status
	case KindOutput:
		je.Event = JSONEventOutput
		je.Stream = event.Stream.String()
		je.Data = event.Chunk

		return je, r.output
	case KindExpanded:
		return je, false
	default:
		return je, false
	}

	if event.Err != nil {
		je.Error = event.Err.Error()
	}

	if je.Status == "" {
		je.Status = statusError
		if event.Err == nil {
			je.Status = statusSuccess
		}
	}

	// The duration is the result's own: zero for a command that never started.
	exitCode := event.ExitCode
	ms := event.Duration.Milliseconds()
	je.ExitCode = &exitCode
	je.DurationMs = &ms

	return je, true
}
