// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"time"
)

// Event is a typed update about one node of a run: a command or a batch.
// Every event names its node by NodeID, which is unique in the run, and carries the label path
// for display. Which payload fields are set depends on Kind.
type Event struct {
	// Kind says what happened.
	Kind Kind
	// NodeID identifies the command or batch (see plan.Node.ID). It is unique in a run: commands
	// that were not built from a plan get a generated ID.
	NodeID string
	// LabelPath is the label of every node from the root of the run down to this one.
	LabelPath []string
	// Label is the node's own label as its result records it, which is empty for a command with no
	// name, where LabelPath shows plan.DefaultLabel. The results use it (see eventstore.Results).
	// Set for every kind but KindOutput; for KindSkipped and KindFinished it is the result's label.
	Label string
	// RunnableType is the type of the runnable, e.g. "SerialBatch".
	RunnableType string
	// Time is when it happened.
	Time time.Time

	// Status is the result status, using the same strings as the results, e.g. "timed-out".
	// Set for KindSkipped and KindFinished.
	Status string
	// ExitCode is the exit code. Set for KindSkipped and KindFinished.
	ExitCode int
	// Err is the error the command or batch finished with, or was skipped with, if any.
	// Set for KindSkipped and KindFinished.
	Err error
	// Diagnostic is the first line of a failed command's stderr, masked, if it wrote any.
	// Set for KindFinished.
	Diagnostic string
	// Reason says why the node was skipped. Set for KindSkipped.
	Reason string
	// Duration is how long the node ran, zero if it never started. Set for KindSkipped and KindFinished.
	Duration time.Duration
	// Cwd is the working directory, if known. Set for KindSkipped, KindReady and KindFinished.
	Cwd string

	// The fields below hold the rest of the node's own result, so the results of a run can be built
	// from its events alone (see eventstore.Results). Set for KindSkipped and KindFinished.

	// Stdout is the output the result kept of what the command wrote to standard output: all of
	// it, or its start and end when it was long (see Truncated).
	Stdout string
	// Stderr is the output the result kept of what the command wrote to standard error.
	Stderr string
	// Truncated is true when Stdout or Stderr holds only part of the output.
	Truncated bool
	// LogFile is the file the command's full output was written to, if any.
	LogFile string
	// NewCwd is the working directory the node sets for the commands after it in its batch,
	// e.g. the temporary directory of a copycwdtotemp.
	NewCwd string
	// Outputs are the outputs the command set through PORCH_OUTPUT, by name.
	Outputs map[string]string
	// StartedAt is when the node started, zero if it never started.
	StartedAt time.Time
	// FinishedAt is when the node finished, zero if it never started.
	FinishedAt time.Time

	// Stream is the stream a chunk of output was written to. Set for KindOutput.
	Stream Stream
	// Chunk is a piece of output, as written (ANSI sequences included). Set for KindOutput.
	Chunk string

	// Items are the nodes made at run time for the node, one per item of a foreach.
	// Set for KindExpanded.
	Items []Item
}

// Kind is the kind of an event.
type Kind int

const (
	// KindStarted means the node started.
	KindStarted Kind = iota
	// KindReady means a service is ready. Its node finishes later, when the service stops.
	KindReady
	// KindOutput carries a chunk of a command's output.
	KindOutput
	// KindSkipped means the node was skipped and did not run.
	KindSkipped
	// KindFinished means the node finished: it succeeded, failed, timed out or was cancelled,
	// as Status says. A node cancelled before it started finishes without starting.
	KindFinished
	// KindExpanded lists the nodes a foreach made at run time, one per item.
	KindExpanded
)

// String implements the Stringer interface for Kind.
func (k Kind) String() string {
	switch k {
	case KindStarted:
		return "started"
	case KindReady:
		return "ready"
	case KindOutput:
		return "output"
	case KindSkipped:
		return "skipped"
	case KindFinished:
		return "finished"
	case KindExpanded:
		return "expanded"
	default:
		return "unknown"
	}
}

// Stream is the output stream of a chunk.
type Stream int

const (
	// Stdout is standard output.
	Stdout Stream = iota
	// Stderr is standard error.
	Stderr
)

// String implements the Stringer interface for Stream.
func (s Stream) String() string {
	if s == Stderr {
		return "stderr"
	}

	return "stdout"
}

// Item is a node made at run time for one item of a foreach.
type Item struct {
	// NodeID is the ID of the item's node: the foreach's ID and the item's index, joined by "/".
	NodeID string
	// Label is the label of the item's node, e.g. "[dir1]".
	Label string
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
