// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"time"
)

// Event represents a real-time update from command execution.
// Events are emitted throughout the command lifecycle to provide
// real-time feedback for TUI and other monitoring systems.
type Event struct {
	CommandPath  []string  // Hierarchical path to command (e.g., ["Build", "Quality Checks", "Unit Tests"])
	Type         EventType // Event type indicating what happened
	Message      string    // Human-readable status message
	Timestamp    time.Time // When the event occurred
	RunnableType string    // Type of the runnable the event is about, e.g. "SerialBatch"
	// NodeIDs tells apart siblings with the same label: NodeIDs[i] identifies the run of
	// CommandPath[i+1]. It is set by the reporters that add to the path, and may be shorter than
	// CommandPath when the event did not pass through them.
	NodeIDs []uint64
	// NodeID is the plan node ID (see plan.Node.ID) of the command or batch the event is about,
	// or empty when it was not built from a plan. Unlike CommandPath it is unique in a run.
	NodeID string
	Data   EventData // Type-specific data
}

// EventType represents the type of progress event.
type EventType int

const (
	// EventStarted indicates a command has begun execution.
	EventStarted EventType = iota
	// EventProgress indicates general progress information.
	EventProgress
	// EventCompleted indicates successful completion.
	EventCompleted
	// EventFailed indicates the command failed.
	EventFailed
	// EventSkipped indicates the command was skipped due to conditions.
	EventSkipped
	// EventCancelled indicates the command was stopped, or never started, because porch cancelled it.
	EventCancelled
)

// String implements the Stringer interface for EventType.
func (et EventType) String() string {
	switch et {
	case EventStarted:
		return "started"
	case EventProgress:
		return "progress"
	case EventCompleted:
		return "completed"
	case EventFailed:
		return "failed"
	case EventSkipped:
		return "skipped"
	case EventCancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// EventData contains type-specific information for progress events.
type EventData struct {
	// For EventOutput
	OutputLine string // The actual output line
	IsStderr   bool   // True if this is stderr output

	// For EventCompleted/EventFailed/EventCancelled/EventSkipped
	ExitCode int           // Command exit code
	Error    error         // Error if the command failed
	Status   string        // Status of the result, using the same strings as the results, e.g. "timed-out"
	Duration time.Duration // How long the command or batch ran, zero if unknown
	Cwd      string        // Working directory of the command or batch, if known

	// For EventProgress
	ProgressMessage string // Additional progress information
}

// Reporter is the interface for sending progress events.
// Commands implement this to emit real-time updates during execution.
type Reporter interface {
	// Report sends a progress event. Implementations should be non-blocking
	// and handle the case where the receiver might not be listening.
	Report(event Event)
	// Close signals that no more events will be sent and cleans up resources.
	Close()
}

// NullReporter is a no-op implementation of Reporter.
// Used when progress reporting is not needed.
type NullReporter struct{}

// Report implements Reporter.Report by doing nothing.
func (nr *NullReporter) Report(_ Event) {
	// No-op
}

// Close implements Reporter.Close by doing nothing.
func (nr *NullReporter) Close() {
	// No-op
}

// NewNullReporter creates a new NullReporter.
func NewNullReporter() Reporter {
	return &NullReporter{}
}
