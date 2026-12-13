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
	JSONEventFinished    = "finished"
	JSONEventSkipped     = "skipped"
	JSONEventRunFinished = "run_finished"
)

// Status strings used when an event carries no status of its own.
// They are the same strings as the result statuses.
const (
	statusSuccess   = "success"
	statusError     = "error"
	statusSkipped   = "skipped"
	statusCancelled = "cancelled"
)

// LabelSeparator joins the parts of a command path into the label of a JSON event.
const LabelSeparator = "/"

// JSONEvent is one line of the JSON Lines progress events.
// The field names are the same as in the JSON results.
type JSONEvent struct {
	Event      string    `json:"event"`
	Label      string    `json:"label,omitempty"`
	Path       []string  `json:"path,omitempty"`
	Type       string    `json:"type,omitempty"`
	Time       time.Time `json:"time"`
	Status     string    `json:"status,omitempty"`
	ExitCode   *int      `json:"exitCode,omitempty"`
	DurationMs *int64    `json:"durationMs,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// JSONLReporter is a Reporter that writes events as JSON Lines, one object per line.
// Each line is written with a single call to the writer, so a process following a file
// never sees part of a line once the write returns.
// Writes are synchronous, so no event is lost; a slow writer slows the run down.
type JSONLReporter struct {
	mu      sync.Mutex
	enc     *json.Encoder
	started map[string]time.Time
	closed  bool
	err     error
}

// NewJSONLReporter returns a reporter that writes JSON Lines events to w.
func NewJSONLReporter(w io.Writer) *JSONLReporter {
	return &JSONLReporter{
		enc:     json.NewEncoder(w),
		started: make(map[string]time.Time),
	}
}

// Report implements Reporter.Report. Progress events are not written.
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

	switch je.Event {
	case JSONEventStarted:
		r.started[je.Label] = event.Timestamp
	case JSONEventFinished:
		if je.DurationMs == nil {
			ms := int64(0)
			if start, ok := r.started[je.Label]; ok {
				ms = event.Timestamp.Sub(start).Milliseconds()
			}

			je.DurationMs = &ms
		}

		delete(r.started, je.Label)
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
		Label:  strings.Join(event.CommandPath, LabelSeparator),
		Path:   event.CommandPath,
		Type:   event.RunnableType,
		Time:   event.Timestamp.UTC(),
		Status: event.Data.Status,
	}

	if event.Data.Error != nil {
		je.Error = event.Data.Error.Error()
	}

	switch event.Type {
	case EventStarted:
		je.Event = JSONEventStarted
		je.Status = ""
		je.Error = ""

		return je, true
	case EventSkipped:
		je.Event = JSONEventSkipped
		if je.Status == "" {
			je.Status = statusSkipped
		}

		return je, true
	case EventCompleted, EventFailed, EventCancelled:
		je.Event = JSONEventFinished
	default:
		return je, false
	}

	if je.Status == "" {
		switch event.Type {
		case EventCompleted:
			je.Status = statusSuccess
		case EventCancelled:
			je.Status = statusCancelled
		default:
			je.Status = statusError
		}
	}

	exitCode := event.Data.ExitCode
	je.ExitCode = &exitCode

	if event.Data.Duration > 0 {
		ms := event.Data.Duration.Milliseconds()
		je.DurationMs = &ms
	}

	return je, true
}
